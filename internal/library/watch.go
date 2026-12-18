package library

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// debounce is how long the watcher waits for more events of one series
// before reading it again (spec §4.5).
const debounce = 500 * time.Millisecond

// Watch watches the contents directory, the series directories and their
// book directories, and refreshes a series when anything in them changes.
// It returns when ctx is done. When the watcher cannot be created it logs a
// warning and returns, leaving manual rescans as the fallback.
func (l *Library) Watch(ctx context.Context) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		slog.Warn("file watching disabled", "err", err)
		return
	}
	defer w.Close()
	ws := &watchSet{w: w, dir: l.dir, paths: map[string]map[string]bool{}}
	if err := w.Add(l.dir); err != nil {
		slog.Warn("file watching disabled", "err", err)
		return
	}
	for _, s := range l.List() {
		ws.sync(l, s.ID)
	}

	var (
		mu      sync.Mutex
		running sync.WaitGroup
		closed  bool
	)
	timers := map[string]*time.Timer{}
	schedule := func(sid string) {
		mu.Lock()
		defer mu.Unlock()
		if t, ok := timers[sid]; ok {
			t.Reset(debounce)
			return
		}
		timers[sid] = time.AfterFunc(debounce, func() {
			mu.Lock()
			delete(timers, sid)
			if closed {
				mu.Unlock()
				return
			}
			running.Add(1)
			mu.Unlock()
			defer running.Done()
			// watch new directories first, so nothing written after the
			// refresh is missed
			ws.sync(l, sid)
			l.Refresh(sid)
		})
	}
	defer func() {
		mu.Lock()
		closed = true
		for _, t := range timers {
			t.Stop()
		}
		mu.Unlock()
		running.Wait()
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if sid := l.seriesOf(ev.Name); sid != "" {
				schedule(sid)
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			slog.Warn("file watcher", "err", err)
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				go func() {
					l.Rescan()
					for _, s := range l.List() {
						ws.sync(l, s.ID)
					}
				}()
			}
		}
	}
}

// seriesOf returns the series an event path belongs to, or "" when the
// event is irrelevant: outside the contents directory, or about a hidden
// name such as a temporary file.
func (l *Library) seriesOf(name string) string {
	rel, err := filepath.Rel(l.dir, name)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if hidden(parts[0]) || hidden(parts[len(parts)-1]) {
		return ""
	}
	return parts[0]
}

// watchSet tracks the watched directories of each series, so renamed or
// deleted ones can be dropped.
type watchSet struct {
	mu    sync.Mutex
	w     *fsnotify.Watcher
	dir   string
	paths map[string]map[string]bool // series ID -> watched paths
}

func (ws *watchSet) sync(l *Library, sid string) {
	want := map[string]bool{}
	if s, err := l.readSeries(sid); err == nil {
		want[filepath.Join(ws.dir, sid)] = true
		for _, b := range s.Books {
			want[filepath.Join(ws.dir, sid, b.ID)] = true
		}
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	for p := range ws.paths[sid] {
		if !want[p] {
			ws.w.Remove(p)
		}
	}
	for p := range want {
		if err := ws.w.Add(p); err != nil {
			slog.Warn("watch", "path", p, "err", err)
			delete(want, p)
		}
	}
	if len(want) == 0 {
		delete(ws.paths, sid)
	} else {
		ws.paths[sid] = want
	}
}
