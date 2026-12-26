package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilesOnlyArchiveIsScopedAndStreamed(t *testing.T) {
	a := bareApp(t)
	root := t.TempDir()
	media, err := openMediaRoot(a.root, root)
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	a.mediaRoot, a.downloadRoot, a.OutDir = media, root, root
	owner := identityPrincipal{ID: "reader", Permissions: []string{"jobs.view", "jobs.files"}}
	write := func(id, name, content string) job {
		t.Helper()
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		j := job{ID: id, OwnerID: owner.ID, OutDir: dir, Path: filepath.Join(dir, name), Status: "done"}
		if err := os.WriteFile(j.Path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return j
	}
	first, second, sub := write("a", "片段.mp4", "one"), write("b", "片段.MP4", "two"), write("c", "字幕.en.srt", "three")
	sub.Options.OutputFormat = "srt"
	sub.Status = "cached"
	missing := write("d", "removed.mp4", "four")
	if err := os.Remove(missing.Path); err != nil {
		t.Fatal(err)
	}
	other := write("e", "private.mp4", "five")
	other.OwnerID = "other"
	unfinished := write("f", "pending.mp4", "six")
	unfinished.Status = "running"
	a.Jobs = []job{first, second, sub, missing, other, unfinished}
	for _, ids := range [][]string{nil, {"a", "a"}, {"a", "unknown"}, {"a", "d"}, {"a", "e"}, {"a", "f"}, make([]string, 501)} {
		if _, err := a.prepareArchive(owner, ids); err == nil {
			t.Fatal(ids)
		}
	}
	if err := os.Symlink(first.Path, missing.Path); err == nil {
		if _, err = a.prepareArchive(owner, []string{"a", "d"}); err == nil {
			t.Fatal("accepted symlink")
		}
	}
	if _, err := a.prepareArchive(identityPrincipal{ID: owner.ID, Permissions: []string{"jobs.view", "jobs.control"}}, []string{"a"}); !errors.Is(err, errAccessDenied) {
		t.Fatal(err)
	}
	if err := a.action(owner, "a", "delete"); !errors.Is(err, errAccessDenied) {
		t.Fatal("files-only account controlled a job", err)
	}
	issue := func() string {
		t.Helper()
		ticket, err := a.prepareArchive(owner, []string{"a", "c", "b"})
		if err != nil || ticket == "" {
			t.Fatal(ticket, err)
		}
		return ticket
	}
	get := func(ticket string, actor identityPrincipal, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/archive?ticket="+ticket, nil)
		a.serveArchive(w, req, actor)
		if w.Code != code || (code != 200 && (strings.Contains(w.Body.String(), root) || strings.HasPrefix(w.Body.String(), "PK"))) {
			t.Fatal(w.Code, w.Body)
		}
		return w
	}
	ticket := issue()
	get(ticket, adminActor, 404)
	w := get(ticket, owner, 200)
	get(ticket, owner, 404)
	if w.Header().Get("Content-Type") != "application/zip" || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil || len(zr.File) != 3 {
		t.Fatal(err)
	}
	for i, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || f.Method != zip.Store || string(data) != []string{"one", "three", "two"}[i] || f.Name != []string{"片段.mp4", "字幕.en.srt", "片段 (2).MP4"}[i] {
			t.Fatal(i, err, f.Name, string(data))
		}
	}
	ticket = issue()
	grant := a.archives[ticket]
	grant.expires = time.Now().Add(-time.Second)
	a.archives[ticket] = grant
	get(ticket, owner, 404)
	ticket = issue()
	a.Jobs[1].OwnerID = "switched"
	get(ticket, owner, 404)
	a.Jobs[1] = second
	ticket = issue()
	if err := os.WriteFile(second.Path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	get(ticket, owner, 404)
	if len(a.archives) != 0 {
		t.Fatal("unused grants retained")
	}
}
func TestArchivePaths(t *testing.T) {
	used := map[string]bool{}
	for _, name := range []string{`..\folder\video.mp4`, `C:\tmp\bad.mp4`, "x\n.mp4", "相同.mp4", "相同.mp4"} {
		safe := archiveName(name, used)
		if !filepath.IsLocal(safe) || strings.ContainsAny(safe, "/\\:\n") || strings.HasPrefix(safe, "..") {
			t.Fatal(safe)
		}
	}
	if len(used) != 5 {
		t.Fatal(used)
	}
}
