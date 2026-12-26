package download

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishConfinedToCurrentOutputRoot(t *testing.T) {
	ctx := context.Background()
	cache, mediaDir, outside := t.TempDir(), t.TempDir(), t.TempDir()
	mediaRoot, err := os.OpenRoot(mediaDir)
	if err != nil {
		t.Fatal(err)
	}
	defer mediaRoot.Close()
	e := NewWithOutputRoot(cache, mediaRoot)
	subfolder := filepath.Join(mediaDir, "library")
	j, err := e.newJob(ctx, "https://example.test/clip", subfolder, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := media{ID: "test", Extractor: "generic", Title: "clip"}
	src := filepath.Join(cache, "input")
	if err := os.WriteFile(src, []byte("cached media"), 0600); err != nil {
		t.Fatal(err)
	}
	rec, err := j.store(m, src, "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	result, err := j.publish(m, rec)
	if err != nil || result != filepath.Join(subfolder, "clip.mp4") {
		t.Fatalf("publish: %q %v", result, err)
	}
	if repeated, err := j.publish(m, rec); err != nil || result != repeated {
		t.Fatalf("reuse: %q %v", repeated, err)
	}
	if err := os.Rename(subfolder, filepath.Join(mediaDir, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, subfolder); err != nil {
		t.Skip("directory symlinks unavailable")
	}
	if _, err := j.publish(m, rec); err == nil {
		t.Fatal("used removed output folder")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside content changed: %v, %v", entries, err)
	}
}

func TestNumberedPublicationKeepsCacheName(t *testing.T) {
	ctx := context.Background()
	root, out := t.TempDir(), t.TempDir()
	engine := New(root)
	mediaID := media{ID: "5OiyIV85E2w", Extractor: "Youtube"}
	raw := "https://youtu.be/" + mediaID.ID
	j, err := engine.newJob(ctx, raw, out, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "source")
	if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := j.store(mediaID, file, "sample.mp4"); err != nil {
		t.Fatal(err)
	}
	for index, want := range map[int]string{0: "sample.mp4", 42: "0042 - sample.mp4", 507: "0507 - sample.mp4"} {
		options := DefaultOptions()
		options.ExportIndex = index
		got, hit, err := engine.TryCached(ctx, raw, out, nil, nil, options)
		if err != nil || !hit || filepath.Base(got.Path) != want {
			t.Fatal(got, hit, err)
		}
	}
}
