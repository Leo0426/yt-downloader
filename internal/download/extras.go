package download

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/language"
)

// Extras are output preferences, never raw extractor or encoder flags.
type Extras struct {
	AudioLanguage     string `json:"audioLanguage,omitempty"`
	SubtitleLanguages string `json:"subtitleLanguages,omitempty"`
	AutoSubtitles     bool   `json:"autoSubtitles,omitempty"`
	Metadata          bool   `json:"metadata,omitempty"`
	AudioBitrate      int    `json:"audioBitrate,omitempty"`
}

var languageCode = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,3}$`)

func validLanguage(code string) bool {
	return languageCode.MatchString(code) && !strings.EqualFold(code, "all")
}

func (o Extras) validate() error {
	if o.AudioLanguage != "" && !validAudioLanguage(o.AudioLanguage) {
		return errors.New("请指定一种音轨语言，例如 zh 或 en-US")
	}
	switch o.AudioBitrate {
	case 0, 96, 128, 192, 256, 320:
	default:
		return errors.New("请选择有效的音频码率")
	}
	if o.SubtitleLanguages == "" {
		return nil
	}
	codes := strings.Split(o.SubtitleLanguages, ",")
	if len(codes) > 3 {
		return errors.New("一次最多指定 3 种字幕语言")
	}
	seen := map[string]bool{}
	for _, code := range codes {
		if !validLanguage(code) || seen[strings.ToLower(code)] {
			return errors.New("请填写不重复的字幕语言代码，例如 zh-Hans,en")
		}
		seen[strings.ToLower(code)] = true
	}
	return nil
}

type subtitleSources struct {
	Subtitles map[string]json.RawMessage `json:"subtitles"`
	Automatic map[string]json.RawMessage `json:"automatic_captions"`
}

func languageList(sources map[string]json.RawMessage) []string {
	var languages []string
	for code, tracks := range sources {
		if validLanguage(code) && len(tracks) > 2 && string(tracks) != "null" {
			languages = append(languages, code)
		}
	}
	slices.Sort(languages)
	return languages
}

func matchLanguage(want string, available []string) string {
	for _, code := range available {
		if strings.EqualFold(want, code) {
			return code
		}
	}
	// A regional choice must not silently switch to another region.
	if !strings.Contains(want, "-") {
		for _, code := range available {
			if strings.HasPrefix(strings.ToLower(code), strings.ToLower(want)+"-") {
				return code
			}
		}
	}
	return ""
}

func (o Options) selectSubtitles(s subtitleSources) ([]string, error) {
	if o.AudioOnly() || o.SubtitleLanguages == "" {
		return nil, nil
	}
	manual, automatic := languageList(s.Subtitles), languageList(s.Automatic)
	var selected []string
	for _, want := range strings.Split(o.SubtitleLanguages, ",") {
		code := matchLanguage(want, manual)
		if code == "" && o.AutoSubtitles {
			code = matchLanguage(want, automatic)
		}
		if code == "" {
			return nil, fmt.Errorf("来源没有所选字幕语言 %s", want)
		}
		if !slices.Contains(selected, code) {
			selected = append(selected, code)
		}
	}
	return selected, nil
}

type chapter struct {
	Title string  `json:"title"`
	Start float64 `json:"start_time"`
	End   float64 `json:"end_time"`
}

type sourceDetails struct {
	Formats []sourceFormat `json:"formats"`
	subtitleSources
	Format   string    `json:"format_id"`
	Artist   string    `json:"artist"`
	Uploader string    `json:"uploader"`
	Channel  string    `json:"channel"`
	Chapters []chapter `json:"chapters"`
}

type subtitleTrack struct{ path, language string }
type attachments struct {
	sourceAudio string
	tracks      []subtitleTrack
	metadata    string
}

// Only publish the title, author and chapter markers. In particular, don't
// attach the extractor JSON or copy temporary access URLs into the tags.
func writeMetadata(dir string, m media, details sourceDetails, clip ClipRange) (string, error) {
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	escape := strings.NewReplacer("\\", "\\\\", "=", "\\=", ";", "\\;", "#", "\\#", "\n", " ", "\r", " ", "\x00", "")
	tag := func(key, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s=%s\n", key, escape.Replace(value))
		}
	}
	tag("title", m.Title)
	for _, artist := range []string{details.Artist, details.Uploader, details.Channel} {
		if artist != "" {
			tag("artist", artist)
			break
		}
	}
	for _, ch := range details.Chapters {
		start, end := int64(math.Round(ch.Start*1000)), int64(math.Round(ch.End*1000))
		start, end = clip.intersect(start, end)
		if end <= start {
			continue
		}
		fmt.Fprintf(&b, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\n", start, end)
		tag("title", ch.Title)
	}
	path := filepath.Join(dir, "tags.ffmeta")
	return path, os.WriteFile(path, []byte(b.String()), 0600)
}

func (a attachments) inputs(args []string) []string {
	for _, track := range a.tracks {
		args = append(args, "-f", "srt", "-i", track.path)
	}
	if a.metadata != "" {
		args = append(args, "-f", "ffmetadata", "-i", a.metadata)
	}
	return args
}

func (a attachments) mapStreams(args []string, format string) []string {
	if a.metadata != "" {
		index := strconv.Itoa(len(a.tracks) + 1)
		args = append(args, "-map_metadata", index, "-map_chapters", index)
	}
	if len(a.tracks) > 0 {
		encoder := "mov_text"
		if format == "mkv" {
			encoder = "srt"
		}
		args = append(args, "-c:s", encoder)
	}
	for i, track := range a.tracks {
		key := "-metadata:s:s:" + strconv.Itoa(i)
		lang, _, _ := strings.Cut(strings.ToLower(track.language), "-")
		base, err := language.ParseBase(lang)
		lang = "und"
		if err == nil {
			lang = base.ISO3()
		}
		args = append(args, "-map", strconv.Itoa(i+1)+":s:0", key, "language="+lang, key, "title="+track.language, key, "handler_name="+track.language)
	}
	return args
}
