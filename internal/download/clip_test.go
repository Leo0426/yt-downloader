package download

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClipIdentityAndBounds(t *testing.T) {
	o := DefaultOptions()
	for _, clip := range []ClipRange{{StartMS: -1}, {EndMS: -1}, {StartMS: 123, EndMS: 123}, {StartMS: 2500, EndMS: 1500}, {EndMS: 1 << 50}} {
		o.ClipRange = clip
		if o.Validate() == nil {
			t.Fatalf("accepted %+v", clip)
		}
	}
	o.ClipRange = ClipRange{StartMS: 1234, EndMS: 7777}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	if o.Profile() == "" {
		t.Fatal("clip shares the full output key")
	}
	other := o
	other.EndMS++
	if other.Profile() == o.Profile() {
		t.Fatal("overlapping clips share key")
	}
	other.StartMS = 10000
	other.EndMS = 0
	if _, err := other.duration(9); err == nil {
		t.Fatal("accepted a start beyond the media")
	}
	name := (&job{options: o}).filename(media{Title: strings.Repeat("文", 100), ID: strings.Repeat("x", 100)})
	if len(name) > 236 || !strings.Contains(name, "1.234-7.777") {
		t.Fatal(name)
	}
}
func TestRebaseTimestamps(t *testing.T) {
	clip := ClipRange{StartMS: 1750, EndMS: 5250}
	dir := t.TempDir()
	src := filepath.Join(dir, "orig.srt")
	dst := filepath.Join(dir, "clip.srt")
	raw := "\ufeff1\r\n00:00:00,100 --> 00:00:01,750\r\nDrop\r\n\r\n2\r\n00:00:01,500 --> 00:00:02,500\r\n你好\r\nworld\r\n\r\n3\r\n00:00:05,000 --> 00:00:08,000\r\nEnd\r\n\r\n4\r\n00:00:05,250 --> 00:00:10,000\r\nDrop"
	if err := os.WriteFile(src, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := clip.writeSRT(context.Background(), src, dst); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != "1\n00:00:00,000 --> 00:00:00,750\n你好\nworld\n\n2\n00:00:03,250 --> 00:00:03,500\nEnd\n\n" {
		t.Fatalf("unexpected SRT %q %v", b, err)
	}
	if err := (ClipRange{StartMS: 10000}).writeSRT(context.Background(), src, dst); err == nil {
		t.Fatal("accepted empty interval")
	}
}
func TestSubtitleOnlySkipsMediaAndRestoresFromCache(t *testing.T) {
	tools := binaries(t)
	var requests, mediaRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><title>Lesson</title><video src="sample.mp4"><track kind="subtitles" srclang="zh-Hans" src="zh.vtt"></video></html>`)
		case "/zh.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00:01.500 --> 00:00:04.500\n测试字幕\n")
		default:
			mediaRequests.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	o := DefaultOptions()
	o.OutputFormat = "srt"
	if o.Validate() == nil {
		t.Fatal("SRT without language")
	}
	o.SubtitleLanguages = "zh"
	o.StartMS = 2000
	o.EndMS = 4150
	engine := New(t.TempDir())
	var log bytes.Buffer
	raw := srv.URL + "/page"
	r, err := engine.Run(context.Background(), raw, t.TempDir(), tools, &log, nil, o)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	b, err := os.ReadFile(r.Path)
	if err != nil || !strings.HasSuffix(r.Path, ".zh.srt") || !strings.Contains(string(b), "00:00:00,000 --> 00:00:02,150\n测试字幕") || mediaRequests.Load() != 0 {
		t.Fatal(r, string(b), err, mediaRequests.Load())
	}
	before := requests.Load()
	if _, hit, err := engine.TryCached(context.Background(), raw, t.TempDir(), nil, nil, o); err != nil || !hit || requests.Load() != before {
		t.Fatal(hit, err)
	}
	o.SubtitleLanguages = "fr"
	if _, hit, err := engine.TryCached(context.Background(), raw, t.TempDir(), nil, nil, o); err != nil || hit {
		t.Fatal("wrong SRT cache variant")
	}
}

func TestClipAcrossFormatsWithChaptersAndSubtitles(t *testing.T) {
	tools := binaries(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "input.mp4")
	if out, err := exec.Command(tools.FFmpeg, "-v", "error", "-f", "lavfi", "-i", "color=red:s=64x64:r=25", "-f", "lavfi", "-i", "anullsrc", "-t", "8", "-c:v", "libx264", "-g", "250", "-c:a", "aac", input).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, input)
	}))
	defer srv.Close()
	for _, format := range []string{"mp4", "mkv", "m4a", "mp3"} {
		t.Run(format, func(t *testing.T) {
			o := DefaultOptions()
			o.OutputFormat = format
			o.StartMS = 1700
			o.EndMS = 5250
			o.Metadata = true
			if !o.AudioOnly() {
				o.SubtitleLanguages = "en"
			}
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
			var doc map[string]any
			if err := json.Unmarshal(info, &doc); err != nil {
				t.Fatal(err)
			}
			doc["chapters"] = []chapter{{"A", 0, 3}, {"B", 3, 6}, {"C", 6, 8}}
			doc["subtitles"] = map[string]any{"en": []any{map[string]string{"ext": "srt", "data": "1\n00:00:01,000 --> 00:00:02,500\nFirst\n\n2\n00:00:04,500 --> 00:00:07,000\nLast\n\n"}}}
			info, err = json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			out, err := j.fetch(m, info, t.TempDir())
			if err != nil {
				t.Fatal(err, log.String())
			}
			data, err := exec.Command(tools.FFprobe, "-v", "error", "-show_chapters", "-show_entries", "format=duration", "-of", "json", out).Output()
			var result struct {
				Format struct {
					Duration float64 `json:"duration,string"`
				}
				Chapters []struct {
					Start float64 `json:"start_time,string"`
					End   float64 `json:"end_time,string"`
				}
			}
			if err != nil || json.Unmarshal(data, &result) != nil || result.Format.Duration < 3.45 || result.Format.Duration > 3.7 || len(result.Chapters) != 2 || result.Chapters[0].Start != 0 || result.Chapters[1].Start != 1.3 || result.Chapters[1].End != 3.55 {
				t.Fatal(string(data), err)
			}
			if !o.AudioOnly() {
				data, err = exec.Command(tools.FFmpeg, "-v", "error", "-i", out, "-map", "0:s:0", "-f", "srt", "-").Output()
				if err != nil || !bytes.Contains(data, []byte("First")) || !bytes.Contains(data, []byte("Last")) || !bytes.Contains(data, []byte("00:00:00,000")) {
					t.Fatal(string(data), err)
				}
			}
		})
	}
}

func TestClipFromVerifiedFullCacheOffline(t *testing.T) {
	tools := binaries(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "full.mp4")
	if out, err := exec.Command(tools.FFmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=64x64:r=25", "-t", "4", "-c:v", "libx264", "-g", "200", input).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	engine := New(t.TempDir())
	ctx := context.Background()
	m := media{ID: "offline", Title: "Test", Extractor: "Generic", Duration: 4}
	original, err := engine.newJob(ctx, "https://offline.invalid/full", t.TempDir(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.Scope = digest(original.url)
	if err := os.MkdirAll(filepath.Dir(original.aliasPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(original.aliasPath(), m); err != nil {
		t.Fatal(err)
	}
	if _, err := original.store(m, input, original.filename(m)); err != nil {
		t.Fatal(err)
	}
	tools.YTDLP = ""
	cut := original.options
	cut.StartMS = 1230
	if _, hit, err := engine.TryCached(ctx, original.url, dir, nil, nil, cut); hit || err != nil {
		t.Fatal("TryCached must never run tools", hit, err)
	}
	result, err := engine.Run(ctx, original.url, dir, tools, nil, nil, cut)
	if err != nil || !result.Cached || !strings.Contains(result.Path, "1.23-end") {
		t.Fatal(result, err)
	}
	original.tools = tools
	parsed, err := original.inspect(result.Path, true)
	if err != nil || !strings.HasPrefix(parsed.Format.Duration, "2.7") {
		t.Fatal(parsed, err)
	}
	if _, hit, err := engine.TryCached(ctx, original.url, t.TempDir(), nil, nil, cut); !hit || err != nil {
		t.Fatal("cut not cached", hit, err)
	}
	cut.Metadata = true
	if _, err := engine.Run(ctx, original.url, dir, tools, nil, nil, cut); err == nil {
		t.Fatal("reused cache without chapter metadata")
	}
}
