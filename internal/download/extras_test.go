package download

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestSubtitleSelectionAndOutputIdentity(t *testing.T) {
	o := DefaultOptions()
	if o.Profile() != "" {
		t.Fatal("changed legacy profile")
	}
	for _, bad := range []string{"all", "zh.*", "live_chat", "en,en", "en,EN", "../en", "zh,ja,fr,de", "-en", "zh,", "en\n", "en, en"} {
		o.SubtitleLanguages = bad
		if o.Validate() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	o.SubtitleLanguages = "zh,en"
	var sources subtitleSources
	json.Unmarshal([]byte(`{"subtitles":{"zh-Hans":[{}]},"automatic_captions":{"zh":[{}],"en":[{}]}}`), &sources)
	if _, err := o.selectSubtitles(sources); err == nil {
		t.Fatal("used automatic captions without permission")
	}
	profile := o.Profile()
	o.AutoSubtitles = true
	got, err := o.selectSubtitles(sources)
	if err != nil || !slices.Equal(got, []string{"zh-Hans", "en"}) || o.Profile() == profile {
		t.Fatal(got, err, o.Profile())
	}
	o.OutputFormat = "mp3"
	if o.Profile() != "mp3" {
		t.Fatal(o.Profile())
	}
	o.AudioBitrate = 128
	if o.Profile() == "mp3" || o.Validate() != nil {
		t.Fatal(o.Profile())
	}
	o.AudioBitrate = 129
	if o.Validate() == nil {
		t.Fatal("invalid bitrate accepted")
	}
}

func TestOfflineSubtitlesAndMetadata(t *testing.T) {
	tools := binaries(t)
	file := fixture(t, tools)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/one":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><title>Sample</title><video src="sample.mp4"><track kind="subtitles" srclang="en" src="en.vtt"/><track kind="subtitles" srclang="zh-Hans" src="zh.vtt"/></video></html>`)
		case "/sample.mp4":
			http.ServeFile(w, r, file)
		case "/en.vtt", "/zh.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00:00.100 --> 00:00:00.800\nTest 字幕\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	engine := New(t.TempDir())
	for _, format := range []string{"mp4", "mkv"} {
		o := DefaultOptions()
		o.OutputFormat = format
		o.SubtitleLanguages = "en,zh"
		o.Metadata = true
		var log bytes.Buffer
		r, err := engine.Run(ctx, server.URL+"/one", t.TempDir(), tools, &log, nil, o)
		if err != nil {
			t.Fatalf("%v\n%s", err, log.String())
		}
		cmd := exec.Command(tools.FFprobe, "-v", "error", "-show_entries", "stream=codec_type:stream_tags=language:format_tags=title", "-of", "json", r.Path)
		out, err := cmd.Output()
		if err != nil || bytes.Count(out, []byte(`"subtitle"`)) != 2 || !bytes.Contains(out, []byte("eng")) || !bytes.Contains(out, []byte("zho")) || !bytes.Contains(out, []byte("Sample")) {
			t.Fatal(err, string(out))
		}
		if _, hit, err := engine.TryCached(ctx, server.URL+"/one", t.TempDir(), nil, nil, o); err != nil || !hit {
			t.Fatal("could not reuse subtitled media", err)
		}
		o.SubtitleLanguages = ""
		if _, hit, _ := engine.TryCached(ctx, server.URL+"/one", t.TempDir(), nil, nil, o); hit {
			t.Fatal("wrong cache variant")
		}
	}
}

func TestMetadataChapterAndAudioBitrate(t *testing.T) {
	tools := binaries(t)
	file := fixture(t, tools)
	j := job{ctx: context.Background(), tools: tools, log: io.Discard, progress: func(string) {}, options: DefaultOptions()}
	info, err := j.inspect(file, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tags, err := writeMetadata(dir, media{Title: "A=B;#\n[CHAPTER]"}, sourceDetails{Uploader: "Tester", Chapters: []chapter{{"Part 1", 0, 0.5}, {"Part 2", 0.5, 1}}}, ClipRange{})
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"mp4", "mkv", "m4a", "mp3"} {
		j.options.OutputFormat = format
		j.options.AudioBitrate = 128
		out, err := j.convert(file, dir, info, attachments{metadata: tags})
		if err != nil {
			t.Fatal(format, err)
		}
		data, err := exec.Command(tools.FFprobe, "-v", "error", "-show_chapters", "-show_entries", "format_tags=title,artist", "-of", "json", out).Output()
		if err != nil || !strings.Contains(string(data), "A=B;# [CHAPTER]") || !strings.Contains(string(data), "Tester") || !strings.Contains(string(data), "Part 2") {
			t.Fatal(format, err, string(data))
		}
		if j.options.AudioOnly() && !slices.Contains(j.audioEncoding("aac", false), "128k") {
			t.Fatal(format)
		}
	}
}

func TestAutomaticSubtitlesRequireExplicitOptIn(t *testing.T) {
	tools := binaries(t)
	file := fixture(t, tools)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }))
	defer srv.Close()
	engine := New(t.TempDir())
	var log bytes.Buffer
	j, err := engine.newJob(context.Background(), srv.URL+"/sample.mp4", t.TempDir(), &log, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	j.tools = tools
	m, source, err := j.resolve()
	if err != nil {
		t.Fatal(err, log.String())
	}
	var info map[string]any
	if err = json.Unmarshal(source, &info); err != nil {
		t.Fatal(err)
	}
	info["automatic_captions"] = map[string]any{"en": []any{map[string]string{"ext": "vtt", "data": "WEBVTT\n\n00:00:00.100 --> 00:00:00.800\nAutomatic text\n"}}}
	source, err = json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	j.options.SubtitleLanguages = "en"
	if _, err = j.fetch(m, source, t.TempDir()); err == nil || Diagnose(err.Error()).Summary != "未能获取所选字幕" {
		t.Fatal("missing subtitle not diagnosed", err)
	}
	j.options.AutoSubtitles = true
	dst, err := j.fetch(m, source, t.TempDir())
	if err != nil {
		t.Fatal(err, log.String())
	}
	out, err := exec.Command(tools.FFmpeg, "-loglevel", "error", "-i", dst, "-map", "0:s:0", "-f", "srt", "-").Output()
	if err != nil || !bytes.Contains(out, []byte("Automatic text")) {
		t.Fatal(err, string(out))
	}
}

func TestEmbeddedSubtitlesCanBeSavedWithoutFetchingTwice(t *testing.T) {
	tools := binaries(t)
	file := fixture(t, tools)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><title>Saved</title><video src="sample.mp4"><track kind="subtitles" srclang="zh-Hans" src="zh.vtt"/></video></html>`)
		case "/sample.mp4":
			http.ServeFile(w, r, file)
		case "/zh.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00:00.100 --> 00:00:00.800\nTest 字幕\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	engine := New(t.TempDir())
	raw := server.URL + "/page"
	opts := DefaultOptions()
	opts.ClipRange = ClipRange{StartMS: 200, EndMS: 700}
	opts.SubtitleLanguages = "zh,zh-Hans"
	if _, err := engine.Run(ctx, raw, t.TempDir(), tools, nil, nil, opts); err != nil {
		t.Fatal(err)
	}
	server.Close()
	outputs, err := opts.Outputs(true)
	if err != nil || len(outputs) != 3 {
		t.Fatal(outputs, err)
	}
	for _, o := range outputs[1:] {
		result, hit, err := engine.TryCached(ctx, raw, t.TempDir(), nil, nil, o)
		if err != nil || !hit {
			t.Fatal("wanted offline SRT", o, err)
		}
		b, err := os.ReadFile(result.Path)
		if err != nil || !strings.Contains(string(b), "00:00:00,000 --> 00:00:00,500\nTest 字幕") {
			t.Fatal(result, err, string(b))
		}
		o.ClipRange = ClipRange{}
		if _, hit, err := engine.TryCached(ctx, raw, t.TempDir(), nil, nil, o); err != nil || hit {
			t.Fatal("clip must not poison full-length SRT", err)
		}
	}
}
