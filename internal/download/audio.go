package download

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/language"
)

type sourceFormat struct {
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	AudioCodec string `json:"acodec"`
	Language   string `json:"language"`
}

func validAudioLanguage(code string) bool {
	if !validLanguage(code) {
		return false
	}
	base, _, _ := strings.Cut(strings.ToLower(code), "-")
	return base != "und" && base != "zxx" && base != "mul"
}

// Compare ISO-639-1 labels from extractors with the three-letter equivalents
// used by containers. An explicit region must not silently pick another region.
func audioCode(code string) string {
	base, rest, _ := strings.Cut(strings.ToLower(code), "-")
	if lang, err := language.ParseBase(base); err == nil {
		base = lang.ISO3()
	}
	if rest == "" {
		return base
	}
	return base + "-" + rest
}

func matchAudioLanguage(want string, available []string) string {
	code := audioCode(want)
	var regional string
	for _, raw := range available {
		if !validAudioLanguage(raw) {
			continue
		}
		other := audioCode(raw)
		if other == code {
			return raw
		}
		if regional == "" && !strings.Contains(code, "-") && strings.HasPrefix(other, code+"-") {
			regional = raw
		}
	}
	return regional
}

func audioLanguages(formats []sourceFormat) []string {
	var codes []string
	for _, f := range formats {
		if f.AudioCodec != "none" && validAudioLanguage(f.Language) {
			codes = append(codes, f.Language)
		}
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// No advertised languages can also mean a single multi-track container.
// Inspect its actual stream tags in that case, rather than guessing.
func (o Options) sourceAudio(formats []sourceFormat) (string, error) {
	if o.AudioLanguage == "" || o.SubtitlesOnly() {
		return "", nil
	}
	codes := audioLanguages(formats)
	if len(codes) == 0 {
		return "", nil
	}
	if code := matchAudioLanguage(o.AudioLanguage, codes); code != "" {
		return code, nil
	}
	return "", fmt.Errorf("来源没有所选音轨语言 %s", o.AudioLanguage)
}

// Include a filter in every alternative, including a combined-format retry.
func (o Options) languageSelector(code string) string {
	filter := "[language=" + code + "]"
	combined := "b[protocol=https]" + filter + "/b" + filter
	selector := "bv[protocol=https]+ba[protocol=https]" + filter + "/bv+ba" + filter + "/" + combined
	if o.AudioOnly() {
		selector = "ba" + filter + "/" + combined + "/ba*" + filter
	}
	if o.RecoveryStrategy == "combined" {
		selector = combined + "/" + selector
	}
	return selector
}

func (o Options) audioTrack(input mediaInfo, sourceCode string) (string, stream, error) {
	if o.AudioLanguage == "" {
		spec := "0:a:0"
		if !o.AudioOnly() {
			spec += "?"
		}
		return spec, input.track("audio"), nil
	}
	var tracks []stream
	var tags []string
	for _, s := range input.Streams {
		if s.Type == "audio" {
			tracks = append(tracks, s)
			tags = append(tags, s.Tags.Language)
		}
	}
	match := matchAudioLanguage(o.AudioLanguage, tags)
	if match != "" {
		idx := slices.Index(tags, match)
		return "0:a:" + strconv.Itoa(idx), tracks[idx], nil
	}
	// A filtered web format can lose its language tag or region when muxed.
	// Trust that filter only for an unambiguous, non-conflicting single track.
	if len(tracks) == 1 && sourceCode != "" {
		base, _, _ := strings.Cut(audioCode(sourceCode), "-")
		if tags[0] == "" || strings.EqualFold(tags[0], "und") || audioCode(tags[0]) == base {
			return "0:a:0", tracks[0], nil
		}
	}
	return "", stream{}, fmt.Errorf("来源没有所选音轨语言 %s，或文件中没有可匹配的语言标签", o.AudioLanguage)
}
