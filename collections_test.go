package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yt-downloader/internal/download"
)

func TestCollectionUpdatesArePrivateExplicitAndDurable(t *testing.T) {
	a := bareApp(t)
	a.Paused = true
	owner := identityPrincipal{ID: "owner", Permissions: []string{"jobs.create", "jobs.view"}}
	source := "https://www.youtube.com/watch?v=5OiyIV85E2w&list=examples"
	items := []download.PreviewItem{{URL: "https://youtu.be/5OiyIV85E2w?t=42", Index: 4}, {URL: "https://test.example/two", Index: 5}}
	preview := download.Preview{Collection: true, Items: []download.PreviewItem{{URL: "https://test.example/new", Index: 1}, {URL: "https://www.youtube.com/watch?v=5OiyIV85E2w", Index: 2}, {URL: items[1].URL, Index: 3}}}
	before := a.collectionPreview(owner, source, preview)
	if before.CollectionID != "" || len(before.SeenIndices) != 0 {
		t.Fatal(before)
	}
	info, err := a.saveCollection(owner, "", source, "My list", items)
	if err != nil || info.ID == "" || info.URL != source || info.SeenCount != 2 || len(a.Jobs) != 0 {
		t.Fatal(info, err)
	}
	if len(a.collectionsFor(adminActor)) != 0 || a.collectionPreview(adminActor, source, preview).CollectionID != "" {
		t.Fatal("leak to viewAll")
	}
	if err := a.removeCollection(adminActor, info.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := a.saveCollection(adminActor, info.ID, source, "other", items); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := a.saveCollection(owner, "", source, "duplicate", items); err == nil {
		t.Fatal("overwrote baseline")
	}
	current := a.collectionPreview(owner, source, preview)
	if !slices.Equal(current.SeenIndices, []int{2, 3}) || current.CollectionID != info.ID {
		t.Fatal(current)
	}
	selected := jobBatch{CollectionID: info.ID, Items: preview.Items[:1]}
	if _, _, err := a.addBatch(adminActor, selected); !errors.Is(err, os.ErrNotExist) || len(a.Jobs) != 0 {
		t.Fatal(err)
	}
	if added, _, err := a.addBatch(owner, selected); err != nil || added != 1 {
		t.Fatal(err)
	}
	// Queue history can be cleared without forgetting what was already seen.
	if err := a.action(adminActor, a.Jobs[0].ID, "delete"); err != nil {
		t.Fatal(err)
	}
	reopened, err := newApplication(context.Background(), a.root, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	p := reopened.collectionPreview(owner, source, preview)
	if !slices.Equal(p.SeenIndices, []int{1, 2, 3}) {
		t.Fatal(p)
	}
	b, _ := json.Marshal(reopened.collectionsFor(owner))
	if strings.Contains(string(b), "owner") || strings.Contains(string(b), "test.example") || strings.Contains(string(b), reopened.Collections[0].Seen[0]) {
		t.Fatal(string(b))
	}
	if err := reopened.removeCollection(owner, info.ID); err != nil || len(reopened.collectionsFor(owner)) != 0 {
		t.Fatal(err)
	}
}

func TestCollectionValidationRollbackAndBound(t *testing.T) {
	a := bareApp(t)
	owner := adminActor
	const source = "https://example.test/list"
	old := []download.PreviewItem{{URL: "https://example.test/seen"}}
	for _, u := range []string{"file:///a", "http://user:password@site/", ""} {
		if _, err := a.saveCollection(owner, "", u, "a", old); err == nil {
			t.Fatal(u)
		}
	}
	if _, err := a.saveCollection(identityPrincipal{ID: "viewer"}, "", source, "a", old); !errors.Is(err, errAccessDenied) {
		t.Fatal(err)
	}
	if _, err := a.saveCollection(owner, "", source, "a", []download.PreviewItem{{URL: "file:///tmp/a"}}); err == nil {
		t.Fatal("non-media URL")
	}
	info, err := a.saveCollection(owner, "", source, "list", old)
	if err != nil {
		t.Fatal(err)
	}
	upload := jobBatch{CollectionID: info.ID, Items: []download.PreviewItem{{URL: "https://example.test/new"}}}
	if err := os.Remove(filepath.Join(a.root, "queue.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(a.root, "queue.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.addBatch(owner, upload); err == nil || len(a.Jobs) != 0 || len(a.Collections[0].Seen) != 1 {
		t.Fatal("queue rollback", err)
	}
	if _, err := a.saveCollection(owner, info.ID, source, "a", upload.Items); err == nil || len(a.Collections[0].Seen) != 1 {
		t.Fatal("mark rollback", err)
	}
	if err := a.removeCollection(owner, info.ID); err == nil || len(a.Collections) != 1 {
		t.Fatal("remove rollback", err)
	}
	entry := a.Collections[0]
	for i := 0; i < seenLimit; i++ {
		entry.Seen = append(entry.Seen, fmt.Sprint(i))
	}
	if err := entry.mark(upload.Items); err != nil || !entry.Truncated || len(entry.Seen) != seenLimit {
		t.Fatal(err, len(entry.Seen))
	}
}
