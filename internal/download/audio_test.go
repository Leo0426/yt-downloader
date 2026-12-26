package download

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAudioLanguageSelection(t *testing.T) {
	o := DefaultOptions()
	for _, bad := range []string{"all", "und", "zxx", "en,zh", "ja.*", "de]/ba", "--exec", "en ", "zh--CN"} {
		o.AudioLanguage = bad
		if o.Validate() == nil {
			t.Fatal("invalid", bad)
		}
	}
	o.AudioLanguage = "fr"
	if err := o.Validate(); err != nil || o.Profile() == DefaultOptions().Profile() || !strings.Contains((&job{options: o}).filename(media{ID: "id"}), "fr") {
		t.Fatal(o, err)
	}
	for _, test := range []struct {
		want  string
		have  []string
		match string
	}{
		{"fr", []string{"fr-CA", "fra"}, "fra"},
		{"fr-CA", []string{"fr", "fr-FR"}, ""},
		{"ja", []string{"eng", "jpn"}, "jpn"},
		{"en", []string{"fr", "en-US"}, "en-US"},
		{"zh", []string{"zho", "en"}, "zho"},
	} {
		if got := matchAudioLanguage(test.want, test.have); got != test.match {
			t.Errorf("%q %v got %q", test.want, test.have, got)
		}
	}
	p, err := parsePreview([]byte(`{"title":"movie","formats":[{"language":"en","acodec":"none"},{"language":"fr","acodec":"aac"},{"language":"de","acodec":"opus"},{"language":"fr","acodec":"opus"},{"language":"all"},{"language":"und"}]}`), "https://test.local/", 1)
	if err != nil || !slices.Equal(p.AudioLanguages, []string{"de", "fr"}) {
		t.Fatal(p, err)
	}
	if f := Diagnose("来源没有所选音轨语言 fr"); !strings.Contains(f.Summary, "音轨") {
		t.Fatal(f)
	}
}

func TestAudioLanguageSelectsActualSecondTrackAndSeparateFormats(t *testing.T) {
	tools := binaries(t)
	dir := t.TempDir()
	encode := func(name string, args ...string) {
		t.Helper()
		args = append([]string{"-v", "error", "-nostdin"}, args...)
		if out, err := exec.Command(tools.FFmpeg, append(args, filepath.Join(dir, name))...).CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	encode("picture.mp4", "-f", "lavfi", "-i", "color=blue:s=64x64:r=25", "-t", "3", "-c:v", "libx264")
	encode("en.m4a", "-f", "lavfi", "-i", "anullsrc=r=32000:cl=mono", "-t", "3", "-c:a", "aac")
	encode("fr.m4a", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=mono", "-t", "3", "-c:a", "aac")
	encode("movie.mp4", "-i", filepath.Join(dir, "picture.mp4"), "-i", filepath.Join(dir, "en.m4a"), "-i", filepath.Join(dir, "fr.m4a"), "-map", "0:v", "-map", "1:a", "-map", "2:a", "-c", "copy", "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=fra")
	var wrongLanguage atomic.Bool
	files := http.FileServer(http.Dir(dir))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/en.m4a" {
			wrongLanguage.Store(true)
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()
	for _, mode := range []string{"combined", "split"} {
		for _, format := range []string{"mp4", "m4a", "mp3", "mkv"} {
			t.Run(mode+"/"+format, func(t *testing.T) {
				o := DefaultOptions()
				o.AudioLanguage = "fr"
				o.OutputFormat = format
				var log bytes.Buffer
				j, err := New(t.TempDir()).newJob(context.Background(), srv.URL+"/movie.mp4", t.TempDir(), &log, nil, []Options{o})
				if err != nil {
					t.Fatal(err)
				}
				j.tools = tools
				m, info, err := j.resolve()
				if err != nil {
					t.Fatal(err, log.String())
				}
				if mode == "split" {
					var data map[string]any
					if err := json.Unmarshal(info, &data); err != nil {
						t.Fatal(err)
					}
					data["formats"] = []map[string]string{
						{"format_id": "pic", "ext": "mp4", "acodec": "none", "vcodec": "avc1", "url": srv.URL + "/picture.mp4"},
						{"format_id": "fr", "ext": "m4a", "acodec": "mp4a", "vcodec": "none", "language": "fr", "url": srv.URL + "/fr.m4a"},
						{"format_id": "en", "ext": "m4a", "acodec": "mp4a", "vcodec": "none", "language": "en", "url": srv.URL + "/en.m4a"},
					}
					info, err = json.Marshal(data)
					if err != nil {
						t.Fatal(err)
					}
				}
				out, err := j.fetch(m, info, t.TempDir())
				if err != nil {
					t.Fatal(err, log.String())
				}
				b, err := exec.Command(tools.FFprobe, "-v", "error", "-select_streams", "a", "-show_entries", "stream=sample_rate:stream_tags=language", "-of", "compact", out).Output()
				if err != nil || bytes.Count(b, []byte("sample_rate=")) != 1 || !bytes.Contains(b, []byte("48000")) || (format != "mp3" && !bytes.Contains(b, []byte("language=fra"))) || wrongLanguage.Load() {
					t.Fatalf("%v %s\n%s", err, b, log.String())
				}
			})
		}
	}
	options := DefaultOptions()
	options.AudioLanguage = "ja"
	if _, err := New(t.TempDir()).Run(context.Background(), srv.URL+"/movie.mp4", t.TempDir(), tools, nil, nil, options); err == nil || !strings.Contains(err.Error(), "音轨语言") {
		t.Fatal(err)
	}
}
