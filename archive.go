package main

import (
	"archive/zip"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"yt-downloader/internal/download"
)

// Hand a native browser download a short-lived reference to a checked selection.
// Neither file paths nor the (potentially large) list of IDs enter the URL.
type archiveGrant struct {
	owner   string
	expires time.Time
	ids     []string
	files   []os.FileInfo
}

func (a *application) archiveJobs(actor identityPrincipal, ids []string) ([]job, error) {
	if actor.ID == "" || !actor.Can("jobs.files") {
		return nil, errAccessDenied
	}
	if len(ids) == 0 || len(ids) > download.BatchLimit {
		return nil, errors.New("每次请选取 1 至 500 份成品")
	}
	index := make(map[string]int, len(ids))
	for i, id := range ids {
		if _, dup := index[id]; id == "" || dup {
			return nil, errors.New("任务编号无效或重复")
		}
		index[id] = i
	}
	// Copy in the requested order and release the lock before touching storage.
	a.mu.Lock()
	defer a.mu.Unlock()
	jobs := make([]job, len(ids))
	for _, j := range a.Jobs {
		if i, want := index[j.ID]; want && j.visibleTo(actor) {
			jobs[i] = j
			delete(index, j.ID)
		}
	}
	if len(index) != 0 {
		return nil, os.ErrNotExist
	}
	return jobs, nil
}

func (a *application) archiveStat(j job) (os.FileInfo, error) {
	f, err := a.openJobFile(j)
	if err != nil {
		return nil, os.ErrNotExist
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil, os.ErrNotExist
	}
	return info, nil
}

func (a *application) prepareArchive(actor identityPrincipal, ids []string) (string, error) {
	jobs, err := a.archiveJobs(actor, ids)
	if err != nil {
		return "", err
	}
	files := make([]os.FileInfo, len(jobs))
	for i, j := range jobs {
		files[i], err = a.archiveStat(j)
		if err != nil {
			return "", err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.archives == nil {
		a.archives = make(map[string]archiveGrant)
	}
	now := time.Now()
	perOwner := 0
	for token, g := range a.archives {
		if !now.Before(g.expires) {
			delete(a.archives, token)
		} else if g.owner == actor.ID {
			perOwner++
		}
	}
	if perOwner >= 4 || len(a.archives) >= 64 {
		return "", errors.New("待取回的压缩包过多，请两分钟后再试")
	}
	token := rand.Text()
	a.archives[token] = archiveGrant{actor.ID, now.Add(2 * time.Minute), slices.Clone(ids), files}
	return token, nil
}

func (a *application) takeArchive(actor identityPrincipal, token string) (archiveGrant, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g, ok := a.archives[token]
	if !ok || actor.ID != g.owner {
		return archiveGrant{}, false
	}
	delete(a.archives, token)
	return g, time.Now().Before(g.expires)
}

func sameArchiveFile(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func archiveName(base string, used map[string]bool) string {
	base = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, filepath.Base(base))
	base = strings.TrimLeft(base, ". ")
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; ; i++ {
		suffix := ext
		if i > 1 {
			suffix = fmt.Sprintf(" (%d)%s", i, ext)
		}
		for len(stem)+len(suffix) > 255 && len(stem) > 0 {
			_, n := utf8.DecodeLastRuneInString(stem)
			stem = stem[:len(stem)-n]
		}
		name := stem + suffix
		key := strings.ToLower(norm.NFC.String(name))
		if !used[key] {
			used[key] = true
			return name
		}
	}
}

func (a *application) addToArchive(z *zip.Writer, j job, name string, expected os.FileInfo) error {
	f, err := a.openJobFile(j)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !sameArchiveFile(expected, info) {
		return os.ErrNotExist
	}
	w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: info.ModTime()})
	if err != nil {
		return err
	}
	if _, err = io.CopyN(w, f, info.Size()); err != nil {
		return err
	}
	after, err := f.Stat()
	if err != nil || !sameArchiveFile(expected, after) {
		return os.ErrNotExist
	}
	return nil
}

func (a *application) serveArchive(w http.ResponseWriter, r *http.Request, actor identityPrincipal) {
	missing := func() {
		identityError(w, http.StatusNotFound, "取回链接已失效，或部分成品不可用，请重新选择")
	}
	g, ok := a.takeArchive(actor, r.URL.Query().Get("ticket"))
	if !ok {
		missing()
		return
	}
	jobs, err := a.archiveJobs(actor, g.ids)
	if err != nil {
		missing()
		return
	}
	// Recheck access and every file before sending the first byte. Only one
	// file stays open at a time, even for a selection of 500 large videos.
	for i, j := range jobs {
		info, err := a.archiveStat(j)
		if err != nil || !sameArchiveFile(g.files[i], info) {
			missing()
			return
		}
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="YT-Downloads.zip"`)
	z := zip.NewWriter(w)
	used := make(map[string]bool)
	for i, j := range jobs {
		if r.Context().Err() != nil || a.addToArchive(z, j, archiveName(j.Path, used), g.files[i]) != nil {
			// A failure after headers must abort the download, not finalize a partial ZIP.
			panic(http.ErrAbortHandler)
		}
	}
	if z.Close() != nil {
		panic(http.ErrAbortHandler)
	}
}
