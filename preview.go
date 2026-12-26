package main

import (
	"context"
	"errors"
	"time"

	"yt-downloader/internal/download"
)

// Previews don't mutate the queue. Bound extractor processes separately so a
// paused queue can still be populated without unbounded concurrent probes.
func (a *application) preview(request context.Context, urls []string, start int) (download.Preview, error) {
	if len(urls) != 1 {
		return download.Preview{}, errors.New("请一次预览一个链接")
	}
	if _, err := download.ParseURL(urls[0]); err != nil {
		return download.Preview{}, err
	}
	if start == 0 {
		start = 1
	}
	if start < 1 || start > download.MaxPlaylistIndex {
		return download.Preview{}, errors.New("起始序号需在 1 至 100000 之间")
	}
	a.mu.Lock()
	if a.previewing || a.updating || a.maintenanceQueued {
		a.mu.Unlock()
		return download.Preview{}, errors.New("正在解析其他链接或更新组件，请稍后重试")
	}
	a.previewing = true
	timeout := a.Preferences.Download.TimeoutSeconds
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.previewing = false
		a.mu.Unlock()
		a.notify()
	}()
	ctx, cancel := context.WithTimeout(request, 90*time.Second)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	paths, err := a.manager.Ensure(ctx, nil)
	if err != nil {
		return download.Preview{}, errors.New("下载组件尚未就绪，请在设置中检查更新")
	}
	p, err := download.PreviewURL(ctx, paths, urls[0], start, timeout)
	if errors.Is(err, context.DeadlineExceeded) {
		return p, errors.New("预览超时，请稍后重试")
	}
	return p, err
}
