package download

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"yt-downloader/internal/deps"
)

const BatchLimit = 500
const MaxPlaylistIndex = 100000

// Preview never forwards the extractor's full metadata (headers, cookies, etc.).
type PreviewChapter struct {
	Title string `json:"title"`
	ClipRange
}

type Preview struct {
	AudioLanguages []string         `json:"audioLanguages,omitempty"`
	Chapters       []PreviewChapter `json:"chapters,omitempty"`
	Collection     bool             `json:"collection"`
	Title          string           `json:"title"`
	Items          []PreviewItem    `json:"items"`
	Skipped        int              `json:"skipped"`
	More           bool             `json:"more"`
	Subtitles      []string         `json:"subtitles,omitempty"`
	Automatic      []string         `json:"automatic,omitempty"`
	Resolutions    []int            `json:"resolutions,omitempty"`
}

type PreviewItem struct {
	Index    int     `json:"index"`
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	Duration float64 `json:"duration,omitempty"`
}

type previewBuffer struct {
	data     bytes.Buffer
	overflow bool
}

func (b *previewBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 16<<20 {
		b.overflow = true
		return 0, errors.New("预览数据过大")
	}
	return b.data.Write(p)
}

func PreviewURL(ctx context.Context, tools deps.Paths, raw string, start, timeout int) (Preview, error) {
	u, err := ParseURL(raw)
	if err != nil {
		return Preview{}, err
	}
	if start < 1 || start > MaxPlaylistIndex {
		return Preview{}, errors.New("起始序号需在 1 至 100000 之间")
	}
	args := []string{"--ignore-config", "--no-cache-dir", "--flat-playlist", "--yes-playlist",
		"--playlist-items", fmt.Sprintf("%d:%d", start, start+BatchLimit), "--skip-download", "--dump-single-json",
		"--socket-timeout", strconv.Itoa(timeout), "--retries", "1", "--extractor-retries", "1"}
	if tools.Deno != "" {
		args = append(args, "--js-runtimes", "deno:"+tools.Deno)
	}
	j := job{ctx: ctx, log: io.Discard}
	var output previewBuffer
	var diagnostics stderrTail
	err = j.command(tools.YTDLP, append(args, "--", u.String()), nil, &output, &diagnostics)
	if output.overflow {
		return Preview{}, errors.New("预览数据过大，请缩小列表范围或直接提交单条链接")
	}
	if ctx.Err() != nil {
		return Preview{}, ctx.Err()
	}
	if err != nil {
		f := Diagnose(string(diagnostics))
		if len(f.Signals) == 0 {
			return Preview{}, errors.New("无法解析链接，请检查来源是否公开可用或更新组件")
		}
		return Preview{}, errors.New(f.Summary + "。" + f.Advice)
	}
	return parsePreview(output.data.Bytes(), u.String(), start)
}

type previewEntry struct {
	Title        string  `json:"title"`
	URL          string  `json:"url"`
	Webpage      string  `json:"webpage_url"`
	Type         string  `json:"_type"`
	Duration     float64 `json:"duration"`
	Availability string  `json:"availability"`
	LiveStatus   string  `json:"live_status"`
	IsLive       bool    `json:"is_live"`
}

func previewTitle(title string) string {
	title = strings.TrimSpace(title)
	if len(title) > 1024 {
		return string([]rune(title)[:256])
	}
	return title
}

func parsePreview(data []byte, source string, start int) (Preview, error) {
	var doc struct {
		previewEntry
		Entries []*previewEntry `json:"entries"`
		subtitleSources
		Chapters []chapter      `json:"chapters"`
		Formats  []sourceFormat `json:"formats"`
	}
	if json.Unmarshal(data, &doc) != nil || (doc.Entries == nil && doc.Title == "" && doc.URL == "" && doc.Webpage == "") {
		return Preview{}, errors.New("无法读取预览结果")
	}
	p := Preview{Collection: doc.Entries != nil, Title: previewTitle(doc.Title), Items: []PreviewItem{}}
	if doc.Entries == nil {
		if doc.Type == "playlist" || doc.Type == "multi_video" {
			return Preview{}, errors.New("没有找到列表条目")
		}
		doc.Webpage, doc.URL = source, ""
		doc.Entries = []*previewEntry{&doc.previewEntry}
		p.AudioLanguages = audioLanguages(doc.Formats)
		p.Subtitles = languageList(doc.Subtitles)
		p.Automatic = languageList(doc.Automatic)
		for _, ch := range doc.Chapters {
			if doc.Duration > 0 {
				ch.End = min(ch.End, doc.Duration)
			}
			clip := ClipRange{int64(math.Round(ch.Start * 1000)), int64(math.Round(ch.End * 1000))}
			if clip.EndMS > 0 && clip.Validate() == nil {
				p.Chapters = append(p.Chapters, PreviewChapter{previewTitle(ch.Title), clip})
			}
			if len(p.Chapters) == BatchLimit {
				break
			}
		}
		for _, f := range doc.Formats {
			if size := min(f.Width, f.Height); size > 0 {
				p.Resolutions = append(p.Resolutions, size)
			}
		}
		slices.Sort(p.Resolutions)
		p.Resolutions = slices.Compact(p.Resolutions)
		slices.Reverse(p.Resolutions)
	}
	p.More = len(doc.Entries) > BatchLimit && start+BatchLimit <= MaxPlaylistIndex
	seen := map[string]bool{}
	for i, entry := range doc.Entries[:min(len(doc.Entries), BatchLimit)] {
		if start+i > MaxPlaylistIndex || entry == nil || entry.Type == "playlist" || entry.Type == "multi_video" || entry.IsLive ||
			entry.LiveStatus == "is_live" || entry.LiveStatus == "is_upcoming" ||
			entry.Availability == "private" || entry.Availability == "needs_auth" ||
			entry.Title == "[Deleted video]" || entry.Title == "[Private video]" {
			continue
		}
		raw := entry.Webpage
		if raw == "" || (raw == source && entry.URL != "") {
			raw = entry.URL
		}
		link, err := NormalizeURL(raw)
		if err != nil || seen[link] || len(link) > 8192 {
			continue
		}
		seen[link] = true
		p.Items = append(p.Items, PreviewItem{Index: start + i, Title: previewTitle(entry.Title), URL: link, Duration: entry.Duration})
	}
	p.Skipped = min(len(doc.Entries), BatchLimit) - len(p.Items)
	if len(p.Items) == 0 && !p.More {
		return Preview{}, errors.New("未找到可独立下载的公开条目，请检查链接或起始序号")
	}
	return p, nil
}
