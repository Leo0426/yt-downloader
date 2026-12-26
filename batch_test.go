package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yt-downloader/internal/download"
)

func TestBatchActionsAreAtomicAndAuthorized(t *testing.T) {
	a := bareApp(t)
	owner := identityPrincipal{ID: "owner", Permissions: builtinRoles()["operator"].Permissions}
	a.Jobs = []job{{ID: "one", OwnerID: "owner", Status: "running"}, {ID: "two", OwnerID: "owner", Status: "queued"}, {ID: "other", OwnerID: "other", Status: "queued"}, {ID: "done", OwnerID: "owner", Status: "done"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.active = map[string]context.CancelFunc{"one": cancel}
	for _, ids := range [][]string{nil, {"one", "one"}, {"one", "missing"}, {"one", "other"}, {"one", "done"}, make([]string, download.BatchLimit+1)} {
		if err := a.actions(owner, ids, "pause"); err == nil || ctx.Err() != nil || a.Jobs[0].Status != "running" {
			t.Fatalf("non-atomic pause %v: %v, %+v", ids, err, a.Jobs)
		}
	}
	if err := a.actions(owner, []string{"two", "other"}, "delete"); !errors.Is(err, os.ErrNotExist) || len(a.Jobs) != 4 {
		t.Fatal(err, a.Jobs)
	}
	file := filepath.Join(a.root, "queue.json")
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	ids := []string{"one", "two"}
	if err := a.actions(owner, ids, "pause"); err == nil || ctx.Err() != nil || a.Jobs[0].Status != "running" {
		t.Fatal("interrupted before commit", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ action, want string }{{"pause", "paused"}, {"resume", "queued"}, {"cancel", "canceled"}, {"retry", "queued"}} {
		if err := a.actions(owner, ids, step.action); err != nil {
			t.Fatal(step, err)
		}
		data, err := os.ReadFile(file)
		var stored state
		if err != nil || json.Unmarshal(data, &stored) != nil || len(stored.Jobs) != 4 || stored.Jobs[0].Status != step.want || stored.Jobs[1].Status != step.want || stored.Jobs[2].Status != "queued" || ctx.Err() == nil {
			t.Fatal(step, err, string(data))
		}
	}
	if err := a.actions(owner, ids, "delete"); err != nil || len(a.Jobs) != 2 || a.Jobs[0].ID != "other" || a.Jobs[1].ID != "done" {
		t.Fatal(err, a.Jobs)
	}
}

func TestSelectedItemsAndExtrasViaHTTP(t *testing.T) {
	a := bareApp(t)
	const origin = "http://127.0.0.1:47283"
	h := routes(a, origin, "test", http.Dir(a.root), func() {})
	launch := routeCall(h, "GET", origin, "/start?token=test", "").Result().Cookies()[0]
	admin := setupTestAccount(t, h, origin, launch)
	post := func(path, body string, want int) string {
		t.Helper()
		w := routeCall(h, "POST", origin, "/api/"+path, body, launch, admin)
		if w.Code != want {
			t.Fatalf("status %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	post("preview", `{"urls":["file:///private"]}`, 400)
	post("preview", `{"urls":["https://example.test/list"],"start":-1}`, 400)
	post("jobs", `{"urls":["https://example.test"],"extras":{"subtitleLanguages":"all"}}`, 400)
	post("jobs", `{"items":[{"url":"https://example.test","index":2},{"url":"https://example.test/3","index":-2}],"numbered":true}`, 400)
	if len(a.Jobs) != 0 {
		t.Fatal("invalid item partially submitted")
	}
	const body = `{"items":[{"title":"Clip","url":"https://youtu.be/5OiyIV85E2w?t=5","index":4},{"url":"https://example.test/two","index":7}],"numbered":true,"format":"mkv","extras":{"subtitleLanguages":"zh,en","autoSubtitles":true,"metadata":true}}`
	post("jobs", body, 200)
	if len(a.Jobs) != 2 || a.Jobs[0].Title != "Clip" || a.Jobs[0].PlaylistIndex != 4 || a.Jobs[0].Options.SubtitleLanguages != "zh,en" || !a.Jobs[0].Options.AutoSubtitles || !a.Jobs[0].Options.Metadata || a.Jobs[0].Options.Format() != "mkv" || a.Preferences.Download.Metadata {
		t.Fatal(a.Jobs)
	}
	ids := `{"ids":["` + a.Jobs[0].ID + `","` + a.Jobs[1].ID + `"]}`
	post("pause", ids, 200)
	if !strings.Contains(post("jobs", body, 200), `"skipped":2`) {
		t.Fatal("duplicate paused jobs")
	}
	if err := a.clearCache(); err == nil {
		t.Fatal("paused media could be cleared")
	}
	post("resume", ids, 200)
	post("cancel", ids, 200)
	post("retry", ids, 200)
	post("delete", ids, 200)
	if len(a.Jobs) != 0 {
		t.Fatal(a.Jobs)
	}
}

func TestPauseSurvivesRestartAndRapidResume(t *testing.T) {
	for _, name := range []string{"yt-dlp", "ffmpeg", "ffprobe", "deno"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("requires " + name)
		}
	}
	started := make(chan struct{}, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	root := t.TempDir()
	open := func() *application {
		a, err := newApplication(context.Background(), root, log.New(io.Discard, "", 0))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	defer func() {
		if a != nil {
			a.close()
		}
	}()
	if _, _, err := a.add(adminActor, []string{server.URL + "/video.mp4"}, t.TempDir(), nil, ""); err != nil {
		t.Fatal(err)
	}
	wait := func() {
		select {
		case <-started:
		case <-time.After(12 * time.Second):
			t.Fatal("no download started")
		}
	}
	wait()
	id := a.snapshot(adminActor)["jobs"].([]job)[0].ID
	action := func(name string) {
		t.Helper()
		if err := a.action(adminActor, id, name); err != nil {
			t.Fatal(err)
		}
	}
	action("pause")
	action("resume")
	wait()
	action("pause")
	a.close()
	a = nil
	a = open()
	if j := a.snapshot(adminActor)["jobs"].([]job)[0]; j.Status != "paused" {
		t.Fatal(j)
	}
	action("resume")
	wait()
	action("cancel")
}

func TestCancelPreviewReleasesSlotWithoutCreatingJobs(t *testing.T) {
	for _, name := range []string{"yt-dlp", "ffmpeg", "ffprobe", "deno"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("requires " + name)
		}
	}
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	a, err := newApplication(context.Background(), t.TempDir(), log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := a.preview(ctx, []string{server.URL + "/list"}, 1)
		result <- err
	}()
	select {
	case <-started:
	case err := <-result:
		t.Fatal(err)
	case <-time.After(12 * time.Second):
		t.Fatal("preview did not start")
	}
	if _, err := a.preview(ctx, []string{server.URL + "/list"}, 1); err == nil {
		t.Fatal("accepted concurrent preview")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("preview not stopped")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.Jobs) != 0 || a.previewing {
		t.Fatal("preview mutated queue or retained slot")
	}
}

func TestBatchClipAndSeparateSubtitleJobs(t *testing.T) {
	a := bareApp(t)
	batch := jobBatch{URLs: []string{"https://example.test/movie"}, Format: "mp4", Extras: &download.Extras{SubtitleLanguages: "en,zh", AutoSubtitles: true, Metadata: true}, SaveSubtitles: true, ClipRange: download.ClipRange{StartMS: 1234, EndMS: 5678}}
	submit := func(b jobBatch, want, dupe int) {
		t.Helper()
		added, skipped, err := a.addBatch(adminActor, b)
		if err != nil || added != want || skipped != dupe {
			t.Fatalf("added %d skipped %d err %v", added, skipped, err)
		}
	}
	submit(batch, 3, 0)
	if a.Jobs[0].SubtitleSourceID != "" || a.Jobs[1].SubtitleSourceID != a.Jobs[0].ID || a.Jobs[2].SubtitleSourceID != a.Jobs[0].ID {
		t.Fatal("unexpected subtitle grouping")
	}
	submit(batch, 0, 3)
	batch.Format = "srt"
	batch.SaveSubtitles = false
	submit(batch, 0, 2)
	batch.StartMS = 0
	submit(batch, 2, 0)
	if a.Jobs[0].Options.SubtitleLanguages != "en,zh" || !a.Jobs[0].Options.Metadata || a.Jobs[1].Options.Metadata ||
		a.Jobs[1].Options.Format() != "srt" || a.Jobs[1].Options.SubtitleLanguages != "en" || a.Jobs[2].Options.SubtitleLanguages != "zh" ||
		!a.Jobs[2].Options.AutoSubtitles || a.Jobs[2].Options.StartMS != 1234 || a.Preferences.Download.Active() {
		t.Fatal(a.Jobs)
	}
	if err := a.action(adminActor, a.Jobs[2].ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if err := a.action(adminActor, a.Jobs[2].ID, "retry"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(a.root, "queue.json"))
	var stored state
	if err != nil || json.Unmarshal(data, &stored) != nil || len(stored.Jobs) != 5 || stored.Jobs[2].Options != a.Jobs[2].Options {
		t.Fatal(err, string(data))
	}
	batch.URLs = make([]string, 251)
	for i := range batch.URLs {
		batch.URLs[i] = "https://example.test/another"
	}
	if _, _, err := a.addBatch(adminActor, batch); err == nil {
		t.Fatal("over 500 outputs")
	}
	batch.URLs = []string{"https://example.test/other"}
	for _, langs := range []string{"", "en,EN", "en,fr,es,zh", "a.*"} {
		batch.Extras.SubtitleLanguages = langs
		if _, _, err := a.addBatch(adminActor, batch); err == nil || len(a.Jobs) != 5 {
			t.Fatal(langs, err, a.Jobs)
		}
	}
	batch.Extras.SubtitleLanguages = "en"
	batch.EndMS = -1
	if _, _, err := a.addBatch(adminActor, batch); err == nil || len(a.Jobs) != 5 {
		t.Fatal("invalid times accepted")
	}
	p := defaultPreferences()
	p.Download.StartMS = 1
	if p.validate() == nil {
		t.Fatal("silently clipped every future job")
	}
	p.Download.StartMS = 0
	p.Download.OutputFormat, p.Download.SubtitleLanguages = "srt", "en"
	if p.validate() == nil {
		t.Fatal("per-batch subtitle format accepted as default")
	}
}
