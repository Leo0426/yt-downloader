package download

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var errInvalidChapters = errors.New("来源章节不完整或数量不符，按章拆分需要 2 至 500 个有效章节")

func chapterRanges(source []chapter, duration float64) ([]PreviewChapter, bool) {
	var valid []PreviewChapter
	for _, ch := range source {
		if duration > 0 {
			ch.End = min(ch.End, duration)
		}
		clip := ClipRange{int64(math.Round(ch.Start * 1000)), int64(math.Round(ch.End * 1000))}
		if clip.EndMS > 0 && clip.Validate() == nil {
			valid = append(valid, PreviewChapter{previewTitle(ch.Title), clip})
		}
		if len(valid) == BatchLimit {
			break
		}
	}
	// Single-chapter selection can still use each valid interval. Never publish
	// a whole-source split with missing, truncated or malformed chapter ranges.
	return valid, len(valid) >= 2 && len(valid) == len(source)
}

func (j *job) prepareAttachments(dir string, m media, details sourceDetails, src attachments, duration float64, chapterPart bool) (attachments, error) {
	out := src
	clip := j.options.ClipRange
	if clip.Active() {
		if _, err := clip.duration(duration); err != nil {
			return attachments{}, err
		}
		limit := int64(math.Round(duration * 1000))
		if clip.EndMS == 0 || clip.EndMS > limit {
			clip.EndMS = limit
		}
		out.tracks = nil
		for _, track := range src.tracks {
			dst := filepath.Join(dir, "trimmed."+track.language+".srt")
			err := clip.writeSRT(j.ctx, track.path, dst)
			if chapterPart && errors.Is(err, errEmptyCaptions) {
				fmt.Fprintf(j.log, "章节 %s 无 %s 字幕，保留本章媒体\n", clip.label(), track.language)
				continue
			}
			if err != nil {
				return attachments{}, err
			}
			out.tracks = append(out.tracks, subtitleTrack{dst, track.language})
		}
	}
	if j.options.Metadata {
		var err error
		out.metadata, err = writeMetadata(dir, m, details, clip)
		if err != nil {
			return attachments{}, err
		}
	}
	return out, nil
}

// One input per source. Reuse a single scratch filename for each verified
// segment, and publish the archive only after the last file has been written.
func (j *job) chapterArchive(dir, path string, m media, details sourceDetails, input mediaInfo, src attachments, duration float64) (string, error) {
	chapters, ok := chapterRanges(details.Chapters, duration)
	if !ok {
		return "", errInvalidChapters
	}
	dst := filepath.Join(dir, "prepared.zip")
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0600)
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			f.Close()
			os.Remove(dst)
		}
	}()
	archive := zip.NewWriter(f)
	for i, ch := range chapters {
		if err := j.ctx.Err(); err != nil {
			return "", err
		}
		part := *j
		part.options.SplitChapters, part.options.ChapterSubtitles = false, false
		part.options.ClipRange = ch.ClipRange
		part.progress = func(msg string) { j.progress(fmt.Sprintf("第 %d/%d 章 · %s", i+1, len(chapters), msg)) }
		title := strings.TrimSpace(ch.Title)
		if title == "" {
			title = fmt.Sprintf("第 %d 章", i+1)
		}
		m.Title = title
		base := fmt.Sprintf("%04d - %s", i+1, sanitize(title, 175))
		fmt.Fprintln(j.log, "按章导出", base, ch.label())
		extra, err := part.prepareAttachments(dir, m, details, src, duration, true)
		if err != nil {
			return "", err
		}
		segment, err := part.convert(path, dir, input, extra)
		if err != nil {
			return "", fmt.Errorf("导出第 %d 章: %w", i+1, err)
		}
		if err = j.appendChapter(archive, segment, base+part.extension()); err != nil {
			return "", err
		}
		if j.options.ChapterSubtitles {
			for _, track := range extra.tracks {
				if err = j.appendChapter(archive, track.path, base+"."+track.language+".srt"); err != nil {
					return "", err
				}
			}
		}
	}
	if err = archive.Close(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	complete = true
	return dst, nil
}

func (j *job) appendChapter(archive *zip.Writer, path, name string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, cancelReader{j.ctx, file})
	return err
}
