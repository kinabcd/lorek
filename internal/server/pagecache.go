package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Pages of comics and illustrations of novels read online are kept in the
// partial directory of their chapter, as a download names them, so that
// downloading the chapter later finds them there instead of fetching them
// again. Their directories, with those of downloads, are removed oldest
// first when they take more than the onlineCacheMB setting.

// cacheState guards the partial directories.
type cacheState struct {
	mu       sync.Mutex
	locks    map[string]*dirLock
	lastTrim time.Time
	cleanMu  sync.Mutex // serializes cleanCache
}

type dirLock struct {
	mu sync.Mutex
	n  int // holders and waiters
}

// trimEvery is how often reading online may start cleanCache.
const trimEvery = time.Minute

// lockDir locks partial directory dir against being started over or
// removed while a page is written to it, and returns the unlock.
func (s *Server) lockDir(dir string) func() {
	t := &s.cache
	t.mu.Lock()
	if t.locks == nil {
		t.locks = map[string]*dirLock{}
	}
	l := t.locks[dir]
	if l == nil {
		l = &dirLock{}
		t.locks[dir] = l
	}
	l.n++
	t.mu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		t.mu.Lock()
		if l.n--; l.n == 0 {
			delete(t.locks, dir)
		}
		t.mu.Unlock()
	}
}

// removeDir removes partial directory dir.
func (s *Server) removeDir(dir string) {
	defer s.lockDir(dir)()
	os.RemoveAll(dir)
}

// cacheLimit is the most the partial directories may take, in bytes; 0
// when what is read online is not kept.
func (s *Server) cacheLimit() int64 {
	return int64(s.config().OnlineCacheMB) << 20
}

// readCacheDir is the partial directory where what is read online of chapter
// uid of series sid is kept, or "" when it is not kept.
func (s *Server) readCacheDir(rid, sid, uid string) string {
	if s.cacheLimit() <= 0 {
		return ""
	}
	return s.chapterDir(rid, sid, uid)
}

// fileExts are the extensions of the files of a partial directory.
var fileExts = []string{"jpg", "png", "webp", "gif", "avif", goneExt}

// findFile returns the name and extension of the file base.<ext> in dir,
// or "".
func findFile(dir, base string) (name, ext string) {
	for _, ext := range fileExts {
		name := base + "." + ext
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() && (info.Size() > 0 || ext == goneExt) {
			return name, ext
		}
	}
	return "", ""
}

// partialPages is the page count dir was prepared for by openPartial, or 0.
func partialPages(dir string) int {
	data, err := os.ReadFile(filepath.Join(dir, "pages.json"))
	if err != nil {
		return 0
	}
	var m partialManifest
	if json.Unmarshal(data, &m) != nil {
		return 0
	}
	return m.Pages
}

// preparePages readies dir for the n pages of a chapter being read.
func (s *Server) preparePages(dir string, n int) {
	if dir == "" || n <= 0 {
		return
	}
	defer s.lockDir(dir)()
	if partialPages(dir) == n {
		return
	}
	if _, err := openPartial(dir, n); err != nil {
		slog.Warn("online cache", "dir", dir, "err", err)
	}
}

// cachedPage returns the file of page i kept in dir, or "".
func (s *Server) cachedPage(dir string, i int) string {
	defer s.lockDir(dir)()
	n := partialPages(dir)
	if i < 0 || i >= n {
		return ""
	}
	name, _ := findFile(dir, pageBase(i, n))
	if name == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

// keepPage keeps page i in dir, when dir is prepared for it.
func (s *Server) keepPage(dir string, i int, ct string, data []byte) {
	ext := imageExt(ct, data)
	if ext == "" {
		return
	}
	unlock := s.lockDir(dir)
	n := partialPages(dir)
	if i >= 0 && i < n {
		if name, _ := findFile(dir, pageBase(i, n)); name == "" {
			if err := writeBytes(filepath.Join(dir, pageBase(i, n)+"."+ext), data); err != nil {
				slog.Warn("online cache", "dir", dir, "err", err)
			}
		}
	}
	unlock()
	s.trimSoon()
}

// cachedAsset returns the file of the illustration at path kept in dir and
// its extension, or "".
func (s *Server) cachedAsset(dir, path string) (string, string) {
	defer s.lockDir(dir)()
	name, ext := findFile(dir, assetKey(path))
	if name == "" {
		return "", ""
	}
	return filepath.Join(dir, name), ext
}

// keepAsset keeps the illustration at path in dir.
func (s *Server) keepAsset(dir, path, ct string, data []byte) {
	ext := imageExt(ct, data)
	if ext == "" {
		return
	}
	unlock := s.lockDir(dir)
	_, err := openAssets(dir)
	if err == nil {
		err = saveAsset(dir, assetKey(path), ext, data)
	}
	unlock()
	if err != nil {
		slog.Warn("online cache", "dir", dir, "err", err)
	}
	s.trimSoon()
}

// serveKept serves a file kept in a partial directory, marking the
// directory as used.
func serveKept(w http.ResponseWriter, r *http.Request, path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	now := time.Now()
	os.Chtimes(filepath.Dir(path), now, now)
	ext := filepath.Ext(path)[1:]
	h := w.Header()
	for ct, e := range pageExts {
		if e == ext {
			h.Set("Content-Type", ct)
		}
	}
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
	return true
}

// readKept reads an image of at most limit bytes from rc to keep it. When
// it is larger, ok is false and body is the whole image still to send.
func readKept(rc io.Reader, limit int) (data []byte, body io.Reader, ok bool, err error) {
	data, err = io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return nil, nil, false, err
	}
	if len(data) > limit {
		return nil, io.MultiReader(bytes.NewReader(data), rc), false, nil
	}
	return data, bytes.NewReader(data), true, nil
}

// trimSoon starts cleanCache, at most once every trimEvery.
func (s *Server) trimSoon() {
	s.cache.mu.Lock()
	if time.Since(s.cache.lastTrim) < trimEvery {
		s.cache.mu.Unlock()
		return
	}
	s.cache.lastTrim = time.Now()
	s.cache.mu.Unlock()
	go s.cleanCache()
}

// cleanCache removes temporary cbz files left behind, and partial
// directories untouched for longer than partialTTL or, oldest first, when
// they take more than cacheLimit; never those of jobs still in the queue.
func (s *Server) cleanCache() {
	s.cache.cleanMu.Lock()
	defer s.cache.cleanMu.Unlock()
	keep := map[string]bool{}
	s.dl.mu.Lock()
	for _, j := range s.dl.jobs {
		if j.State == "queued" || j.State == "running" || j.State == "waiting" {
			for _, u := range j.chapters {
				keep[s.chapterDir(j.Source, j.Series, u.ID)] = true
			}
		}
	}
	s.dl.mu.Unlock()
	type chapterDir struct {
		path string
		size int64
		at   time.Time
	}
	var dirs []chapterDir
	var total int64
	files, _ := os.ReadDir(s.cacheRoot())
	for _, f := range files {
		if info, err := f.Info(); err == nil && !f.IsDir() && time.Since(info.ModTime()) > time.Hour {
			os.Remove(filepath.Join(s.cacheRoot(), f.Name()))
		}
	}
	root := s.onlineCache()
	sources, _ := os.ReadDir(root)
	for _, src := range sources {
		p := filepath.Join(root, src.Name())
		if !src.IsDir() {
			continue
		}
		series, _ := os.ReadDir(p)
		for _, se := range series {
			sp := filepath.Join(p, se.Name())
			if !se.IsDir() {
				continue
			}
			chapters, _ := os.ReadDir(sp)
			for _, c := range chapters {
				if !c.IsDir() {
					continue
				}
				cp := filepath.Join(sp, c.Name())
				info, err := c.Info()
				if err != nil {
					continue
				}
				size := dirSize(cp)
				switch {
				case keep[cp]:
					total += size
				case time.Since(info.ModTime()) > partialTTL:
					s.removeDir(cp)
				default:
					total += size
					dirs = append(dirs, chapterDir{cp, size, info.ModTime()})
				}
			}
			os.Remove(sp) // only when empty
		}
		os.Remove(p)
	}
	limit := s.cacheLimit()
	if limit <= 0 || total <= limit {
		return
	}
	slices.SortFunc(dirs, func(a, b chapterDir) int { return a.at.Compare(b.at) })
	for _, d := range dirs {
		if total <= limit {
			break
		}
		s.removeDir(d.path)
		total -= d.size
		os.Remove(filepath.Dir(d.path))
		os.Remove(filepath.Dir(filepath.Dir(d.path)))
	}
}

// dirSize is the size of the files in dir.
func dirSize(dir string) int64 {
	var n int64
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			n += info.Size()
		}
	}
	return n
}
