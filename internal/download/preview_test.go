package download

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestPreviewPreservesListButNormalizesAndFiltersEntries(t *testing.T) {
	source := "https://www.youtube.com/watch?v=5OiyIV85E2w&list=example"
	u, err := ParseURL(source)
	if err != nil || u.String() != source {
		t.Fatal(u, err)
	}
	p, err := parsePreview([]byte(`{"title":"集合","entries":[
	null,{"url":"https://youtu.be/5OiyIV85E2w?t=10","title":"start","duration":64.5},
	{"url":"https://www.youtube.com/watch?v=5OiyIV85E2w"},
	{"url":"file:///tmp/private"},{"webpage_url":"https://user:secret@host/path"},
	{"url":"https://example.com/private","availability":"private"},
	{"url":"https://example.com/live","is_live":true},
	{"url":"https://example.com/expired","title":"[Deleted video]"},
	{"webpage_url":"https://example.com/good","url":"https://example.com/signed?secret=1","http_headers":{"Cookie":"secret"}}
	]}`), source, 501)
	if err != nil || p.Skipped != 7 || len(p.Items) != 2 || p.Items[0].Index != 502 || p.Items[1].Index != 509 || p.Items[0].Duration != 64.5 || p.Items[0].URL != "https://www.youtube.com/watch?v=5OiyIV85E2w" {
		t.Fatal(p, err)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "secret") {
		t.Fatalf("leaked metadata: %s", b)
	}
}

func TestPreviewLimitAndSingleVideo(t *testing.T) {
	var entries []string
	for i := range BatchLimit + 1 {
		entries = append(entries, fmt.Sprintf(`{"url":"https://example.test/%d"}`, i))
	}
	p, err := parsePreview([]byte(`{"entries":[`+strings.Join(entries, ",")+`]}`), "https://example.test/list", 1)
	if err != nil || !p.More || len(p.Items) != BatchLimit {
		t.Fatal(len(p.Items), p.More, err)
	}
	p, err = parsePreview([]byte(`{"title":"sample","url":"https://example.test/signed","formats":[{"width":1080,"height":1920},{"width":1920,"height":1080},{"width":1280,"height":720}],"subtitles":{"en":[{}],"live_chat":[{}]},"automatic_captions":{"zh-Hans":[{}]}}`), "https://example.test/watch", 1)
	if err != nil || len(p.Items) != 1 || p.Items[0].URL != "https://example.test/watch" || !slices.Equal(p.Subtitles, []string{"en"}) || !slices.Equal(p.Automatic, []string{"zh-Hans"}) || !slices.Equal(p.Resolutions, []int{1080, 720}) {
		t.Fatal(p, err)
	}
	for _, doc := range []string{"", "null", `{"entries":[]}`, `{"entries":[null]}`} {
		if _, err := parsePreview([]byte(doc), "https://example.test/watch", 1); err == nil {
			t.Errorf("accepted %s", doc)
		}
	}
}

func TestPreviewOfflineHTMLPlaylist(t *testing.T) {
	tools := binaries(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/list" {
			t.Errorf("preview requested media: %s", r.URL)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><title>List</title><video src="one.mp4"></video><video src="two.mp4"></video></html>`)
	}))
	defer server.Close()
	p, err := PreviewURL(context.Background(), tools, server.URL+"/list", 1, 5)
	if err != nil || len(p.Items) != 2 || p.Items[0].URL != server.URL+"/one.mp4" || p.Items[1].URL != server.URL+"/two.mp4" {
		t.Fatal(p, err)
	}
}

func TestPreviewChapterRanges(t *testing.T) {
	p, err := parsePreview([]byte(`{"title":"movie","duration":12.5,"chapters":[{"title":"one","start_time":0,"end_time":3.725},{"title":"bad","start_time":5,"end_time":4},{"title":"two","start_time":3.725,"end_time":13,"unrelated":"secret"},{"title":"beyond","start_time":14,"end_time":18}]}`), "https://example.test/movie", 1)
	if err != nil || len(p.Chapters) != 2 || p.Chapters[1].Title != "two" || p.Chapters[1].StartMS != 3725 || p.Chapters[1].EndMS != 12500 {
		t.Fatal(p, err)
	}
}
