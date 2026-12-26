package download

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSplitChaptersMakesOneCheckedArchive(t *testing.T) {
	tools := binaries(t)
	var mediaRequests atomic.Int32
	source := filepath.Join(t.TempDir(), "input.mp4")
	if out, err := exec.Command(tools.FFmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=80x64:rate=25", "-f", "lavfi", "-i", "anullsrc", "-t", "5", "-c:v", "libx264", "-g", "200", "-c:a", "aac", source).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mediaRequests.Add(1)
		http.ServeFile(w, r, source)
	}))
	defer srv.Close()
	o := DefaultOptions()
	o.SplitChapters = true
	o.SubtitleLanguages = "en"
	o.Metadata = true
	outputs, err := o.Outputs(true)
	if err != nil || len(outputs) != 1 || !outputs[0].ChapterSubtitles || outputs[0].Profile() == o.Profile() {
		t.Fatal(outputs, err)
	}
	o = outputs[0]
	var log bytes.Buffer
	j, err := New(t.TempDir()).newJob(context.Background(), srv.URL+"/video.mp4", t.TempDir(), &log, nil, []Options{o})
	if err != nil {
		t.Fatal(err)
	}
	j.tools = tools
	m, info, err := j.resolve()
	if err != nil {
		t.Fatal(err, log.String())
	}
	n := mediaRequests.Load()
	if _, err := j.fetch(m, info, t.TempDir()); err == nil || !strings.Contains(err.Error(), "章节") || mediaRequests.Load() != n {
		t.Fatal("downloaded a source without chapters", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(info, &doc); err != nil {
		t.Fatal(err)
	}
	doc["chapters"] = []chapter{{"Intro", 0, 1.5}, {"../Intro", 1.5, 3.75}, {"End", 3.75, 5}}
	doc["subtitles"] = map[string]any{"en": []any{map[string]string{"ext": "srt", "data": "1\n00:00:01,250 --> 00:00:02,500\nAcross chapters\n\n"}}}
	info, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	built, err := j.fetch(m, info, stage)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if mediaRequests.Load() != n+1 {
		t.Fatal("downloaded media more than once", mediaRequests.Load(), n)
	}
	result, err := j.finish(m, stage, built)
	if err != nil || !strings.HasSuffix(result.Path, ".zip") {
		t.Fatal(result, err)
	}
	zr, err := zip.OpenReader(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 5 {
		t.Fatal("want 3 MP4s and 2 SRTs", len(zr.File))
	}
	var subtitles, videos int
	for _, entry := range zr.File {
		if entry.Name != filepath.Base(entry.Name) || strings.ContainsAny(entry.Name, "/\\") || !filepath.IsLocal(entry.Name) {
			t.Fatal(entry.Name)
		}
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(entry.Name, ".srt") {
			want := []string{"00:00:01,250 --> 00:00:01,500", "00:00:00,000 --> 00:00:01,000"}[subtitles]
			if !strings.Contains(string(b), want) {
				t.Fatal(entry.Name, string(b))
			}
			subtitles++
			continue
		}
		path := filepath.Join(t.TempDir(), entry.Name)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		probe, err := j.inspect(path, true)
		if err != nil || probe.codec("video") == "" || probe.codec("audio") == "" || (probe.codec("subtitle") != "") != (videos < 2) {
			t.Fatal(probe, err, entry.Name)
		}
		videos++
	}
	if videos != 3 || subtitles != 2 {
		t.Fatal(videos, subtitles)
	}
	if _, hit, err := j.reuse(m); !hit || err != nil {
		t.Fatal("archive cache miss", err)
	}
}

func TestSplitChapterOptionBoundaries(t *testing.T) {
	o := DefaultOptions()
	o.SplitChapters = true
	o.StartMS = 1
	if o.Validate() == nil {
		t.Fatal("split with clip")
	}
	o.StartMS = 0
	if _, err := o.Outputs(true); err == nil {
		t.Fatal("split plus SRT without language")
	}
	o.OutputFormat = "mp3"
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	o.OutputFormat = "srt"
	o.SubtitleLanguages = "en"
	if o.Validate() == nil {
		t.Fatal("unsupported SRT split")
	}
}
