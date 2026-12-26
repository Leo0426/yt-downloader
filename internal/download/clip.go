package download

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// ClipRange is relative to the original media. An omitted end means through
// the last frame. Integers ensure the queue, cache and FFmpeg use the same cut.
type ClipRange struct {
	StartMS int64 `json:"startMs,omitempty"`
	EndMS   int64 `json:"endMs,omitempty"`
}

func (r ClipRange) Active() bool { return r.StartMS != 0 || r.EndMS != 0 }

func (r ClipRange) Validate() error {
	const limit = 1000 * 3600 * 1000
	if r.StartMS < 0 || r.EndMS < 0 || r.StartMS >= limit || r.EndMS > limit {
		return errors.New("截取时间需在 0 到 1000 小时之间")
	}
	if r.EndMS != 0 && r.EndMS <= r.StartMS {
		return errors.New("截取终点必须晚于起点")
	}
	return nil
}

func (r ClipRange) duration(source float64) (float64, error) {
	end := source
	if r.EndMS != 0 {
		end = min(end, float64(r.EndMS)/1000)
	}
	length := end - float64(r.StartMS)/1000
	if length <= 0 || math.IsNaN(length) || math.IsInf(length, 0) {
		return 0, errors.New("截取起点超出媒体时长")
	}
	return length, nil
}

func seconds(ms int64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%03d", ms/1000, ms%1000), "0"), ".")
}

func (r ClipRange) label() string {
	end := "end"
	if r.EndMS > 0 {
		end = seconds(r.EndMS)
	}
	return seconds(r.StartMS) + "-" + end
}

// Intersect each chapter or caption with the requested interval and rebase the result.
func (r ClipRange) intersect(start, end int64) (int64, int64) {
	if r.EndMS > 0 {
		end = min(end, r.EndMS)
	}
	return max(start, r.StartMS) - r.StartMS, end - r.StartMS
}

var errEmptyCaptions = errors.New("所选时段没有字幕内容")

var cueTime = regexp.MustCompile(`^([0-9]{1,5}):([0-5][0-9]):([0-5][0-9])[,\.]([0-9]{3})$`)

func parseCueTime(raw string) (int64, bool) {
	m := cueTime.FindStringSubmatch(raw)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.ParseInt(m[1], 10, 64)
	mins, _ := strconv.ParseInt(m[2], 10, 64)
	s, _ := strconv.ParseInt(m[3], 10, 64)
	ms, _ := strconv.ParseInt(m[4], 10, 64)
	return ((h*60+mins)*60+s)*1000 + ms, true
}

func srtTime(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// Normalize yt-dlp's converted SRT one cue at a time. FFmpeg seeking alone can
// lose a cue spanning the cut or extend the new file past the chosen end.
func (r ClipRange) writeSRT(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	scanner := bufio.NewScanner(cancelReader{ctx, in})
	scanner.Buffer(nil, 1<<20)
	writer := bufio.NewWriter(out)
	count := 0
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" {
			continue
		}
		if _, err := strconv.Atoi(line); err == nil && scanner.Scan() {
			line = scanner.Text()
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "-->" {
			return errors.New("字幕时间码无效")
		}
		start, ok1 := parseCueTime(fields[0])
		end, ok2 := parseCueTime(fields[2])
		if !ok1 || !ok2 {
			return errors.New("字幕时间码无效")
		}
		start, end = r.intersect(start, end)
		written := false
		for scanner.Scan() {
			text := scanner.Text()
			if strings.TrimSpace(text) == "" {
				break
			}
			if end <= start {
				continue
			}
			if !written {
				count++
				fmt.Fprintf(writer, "%d\n%s --> %s\n", count, srtTime(start), srtTime(end))
				written = true
			}
			fmt.Fprintln(writer, text)
		}
		if written {
			fmt.Fprintln(writer)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if count == 0 {
		return errEmptyCaptions
	}
	return writer.Flush()
}
