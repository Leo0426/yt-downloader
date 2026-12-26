package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"yt-downloader/internal/download"
)

const (
	collectionLimit = 32
	seenLimit       = 5000
)

type savedCollection struct {
	ID        string   `json:"id"`
	OwnerID   string   `json:"ownerId"`
	URL       string   `json:"url"`
	Title     string   `json:"title"`
	Updated   string   `json:"updated"`
	Seen      []string `json:"seen"`
	Truncated bool     `json:"truncated,omitempty"`
}

// List summaries never send the per-source item history to a browser.
type collectionInfo struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Updated   string `json:"updated"`
	SeenCount int    `json:"seenCount"`
	Truncated bool   `json:"truncated,omitempty"`
}

func (c savedCollection) info() collectionInfo {
	return collectionInfo{c.ID, c.URL, c.Title, c.Updated, len(c.Seen), c.Truncated}
}

func (a *application) collectionsFor(actor identityPrincipal) []collectionInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []collectionInfo{}
	if actor.ID != "" && actor.Can("jobs.create") {
		for _, c := range a.Collections {
			if c.OwnerID == actor.ID {
				out = append(out, c.info())
			}
		}
	}
	return out
}

// Only the collection address is retained verbatim. Hash normalized item URLs
// so neither title changes nor playlist reordering affect "new" status.
func seenKey(raw string) (string, error) {
	url, err := download.NormalizeURL(raw)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(url))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func (c *savedCollection) mark(items []download.PreviewItem) error {
	if len(items) == 0 || len(items) > download.BatchLimit {
		return errors.New("每次请标记 1 至 500 项")
	}
	keys := make([]string, 0, len(items))
	fresh := make(map[string]bool, len(items))
	for _, item := range items {
		key, err := seenKey(item.URL)
		if err != nil {
			return err
		}
		if !fresh[key] {
			fresh[key] = true
			keys = append(keys, key)
		}
	}
	// Use new backing storage so a failed atomic write can roll back a mark.
	seen := make([]string, 0, len(c.Seen)+len(keys))
	for _, key := range c.Seen {
		if !fresh[key] {
			seen = append(seen, key)
		}
	}
	seen = append(seen, keys...)
	if len(seen) > seenLimit {
		c.Truncated = true
		seen = seen[len(seen)-seenLimit:]
	}
	c.Seen = seen
	c.Updated = time.Now().UTC().Format(time.RFC3339)
	return nil
}

type previewWithHistory struct {
	download.Preview
	CollectionID string `json:"collectionId,omitempty"`
	SeenIndices  []int  `json:"seenIndices,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
}

func (a *application) collectionPreview(actor identityPrincipal, source string, p download.Preview) previewWithHistory {
	result := previewWithHistory{Preview: p}
	if !p.Collection || actor.ID == "" || !actor.Can("jobs.create") {
		return result
	}
	u, err := download.ParseURL(source)
	if err != nil {
		return result
	}
	a.mu.Lock()
	var current savedCollection
	for _, c := range a.Collections {
		if c.OwnerID == actor.ID && c.URL == u.String() {
			current = c
			break
		}
	}
	a.mu.Unlock()
	if current.ID == "" {
		return result
	}
	result.CollectionID, result.Truncated = current.ID, current.Truncated
	seen := make(map[string]bool, len(current.Seen))
	for _, key := range current.Seen {
		seen[key] = true
	}
	for _, item := range p.Items {
		if key, err := seenKey(item.URL); err == nil && seen[key] {
			result.SeenIndices = append(result.SeenIndices, item.Index)
		}
	}
	return result
}

func (a *application) collectionIndex(actor identityPrincipal, id string) int {
	return slices.IndexFunc(a.Collections, func(c savedCollection) bool { return c.OwnerID == actor.ID && c.ID == id })
}

func (a *application) saveCollection(actor identityPrincipal, id, source, title string, items []download.PreviewItem) (collectionInfo, error) {
	if actor.ID == "" || !actor.Can("jobs.create") {
		return collectionInfo{}, errAccessDenied
	}
	u, err := download.ParseURL(source)
	if err != nil || len(u.String()) > 8192 || len(title) > 1024 {
		return collectionInfo{}, errors.New("请检查收藏地址和列表标题")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	next := slices.Clone(a.Collections)
	var index int
	if id == "" {
		count := 0
		for _, c := range next {
			if c.OwnerID != actor.ID {
				continue
			}
			if c.URL == u.String() {
				return collectionInfo{}, errors.New("已经收藏过此列表，请重新打开预览")
			}
			count++
		}
		if count >= collectionLimit {
			return collectionInfo{}, errors.New("每个账户最多可收藏 32 个列表")
		}
		index = len(next)
		next = append(next, savedCollection{ID: rand.Text(), OwnerID: actor.ID, URL: u.String(), Title: strings.TrimSpace(title)})
	} else {
		index = a.collectionIndex(actor, id)
		if index < 0 || next[index].URL != u.String() {
			return collectionInfo{}, os.ErrNotExist
		}
	}
	if err := next[index].mark(items); err != nil {
		return collectionInfo{}, err
	}
	if err := a.commitCollections(next); err != nil {
		return collectionInfo{}, err
	}
	return next[index].info(), nil
}

func (a *application) removeCollection(actor identityPrincipal, id string) error {
	if actor.ID == "" || !actor.Can("jobs.create") {
		return errAccessDenied
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	index := a.collectionIndex(actor, id)
	if index < 0 {
		return os.ErrNotExist
	}
	return a.commitCollections(slices.Delete(slices.Clone(a.Collections), index, index+1))
}

func (a *application) commitCollections(next []savedCollection) error {
	previous := a.Collections
	a.Collections = next
	if err := a.save(); err != nil {
		a.Collections = previous
		a.logger.Printf("保存收藏失败: %v", err)
		return errors.New("无法保存收藏，请检查数据目录后重试")
	}
	return nil
}
