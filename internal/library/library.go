// Package library reads and writes the bookshelf in the contents directory: a
// folder per series, in it a folder per book, in that the chapters. All access
// goes through an os.Root, so no path can leave the directory.
package library

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrExists    = errors.New("already exists")
	ErrInvalid   = errors.New("invalid request")
	ErrConflict  = errors.New("modified elsewhere") // If-Match mismatch
	ErrWrongKind = errors.New("wrong series type")
)

// Event tells subscribers that a series changed.
type Event struct {
	ID string `json:"id"`
	Op string `json:"op"` // create, update, delete
}

type Library struct {
	dir  string
	root *os.Root

	mu    sync.RWMutex
	index map[string]*Summary

	lockMu sync.Mutex
	locks  map[string]*sync.Mutex

	pages *chapterCache

	subMu sync.Mutex
	subs  map[chan Event]struct{}
}

// Open opens the contents directory dir, removes temporary files left by an
// earlier crash and scans every series.
func Open(dir string) (*Library, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	l := &Library{
		dir:   dir,
		root:  root,
		index: map[string]*Summary{},
		locks: map[string]*sync.Mutex{},
		pages: newChapterCache(256),
		subs:  map[chan Event]struct{}{},
	}
	l.cleanup()
	l.Rescan()
	return l, nil
}

func (l *Library) Close() error {
	return l.root.Close()
}

// Dir returns the absolute contents directory.
func (l *Library) Dir() string {
	return l.dir
}

// List returns the summaries of all series, sorted by name.
func (l *Library) List() []Summary {
	l.mu.RLock()
	out := make([]Summary, 0, len(l.index))
	for _, s := range l.index {
		out = append(out, *s)
	}
	l.mu.RUnlock()
	slices.SortFunc(out, func(a, b Summary) int { return NaturalCompare(a.Name, b.Name) })
	return out
}

// Rescan reads every series again and publishes the changes.
func (l *Library) Rescan() {
	entries, err := l.readDir(".")
	if err != nil {
		slog.Error("scan contents", "err", err)
		return
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if hidden(e.Name()) || !l.isDir(e.Name(), e) {
			continue
		}
		seen[e.Name()] = true
		l.Refresh(e.Name())
	}
	l.mu.RLock()
	var gone []string
	for id := range l.index {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	l.mu.RUnlock()
	for _, id := range gone {
		l.Refresh(id)
	}
}

// Refresh reads one series again, updates the index, and publishes an event
// when its summary changed.
func (l *Library) Refresh(id string) {
	s, err := l.readSeries(id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.Warn("read series", "id", id, "err", err)
	}
	l.update(id, s)
}

func (l *Library) update(id string, s *Series) {
	var sum *Summary
	if s != nil {
		v := s.summary()
		sum = &v
	}
	l.mu.Lock()
	old, had := l.index[id]
	switch {
	case sum == nil && had:
		delete(l.index, id)
	case sum != nil:
		l.index[id] = sum
	}
	l.mu.Unlock()
	switch {
	case sum == nil && had:
		l.publish(Event{ID: id, Op: "delete"})
	case sum != nil && !had:
		l.publish(Event{ID: id, Op: "create"})
	case sum != nil && !reflect.DeepEqual(old, sum):
		l.publish(Event{ID: id, Op: "update"})
	}
}

// Subscribe returns a channel of change events and a function that ends the
// subscription. Slow subscribers miss events rather than block the library.
func (l *Library) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	l.subMu.Lock()
	l.subs[ch] = struct{}{}
	l.subMu.Unlock()
	return ch, func() {
		l.subMu.Lock()
		if _, ok := l.subs[ch]; ok {
			delete(l.subs, ch)
			close(ch)
		}
		l.subMu.Unlock()
	}
}

func (l *Library) publish(ev Event) {
	l.subMu.Lock()
	defer l.subMu.Unlock()
	for ch := range l.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// lock serializes writes to one series. It returns the function to unlock it.
func (l *Library) lock(id string) func() {
	l.lockMu.Lock()
	m, ok := l.locks[id]
	if !ok {
		m = &sync.Mutex{}
		l.locks[id] = m
	}
	l.lockMu.Unlock()
	m.Lock()
	return m.Unlock
}

func (l *Library) readDir(name string) ([]fs.DirEntry, error) {
	f, err := l.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// isDir reports whether the entry name in its parent is a directory,
// following symbolic links that stay inside the contents directory.
func (l *Library) isDir(rel string, e fs.DirEntry) bool {
	if e.Type()&fs.ModeSymlink != 0 {
		fi, err := l.root.Stat(rel)
		return err == nil && fi.IsDir()
	}
	return e.IsDir()
}

func (l *Library) isFile(rel string, e fs.DirEntry) bool {
	if e.Type()&fs.ModeSymlink != 0 {
		fi, err := l.root.Stat(rel)
		return err == nil && fi.Mode().IsRegular()
	}
	return e.Type().IsRegular()
}

// cleanup removes ".*.tmp-*" and ".*.old-*" entries left by an interrupted
// write, down to the chapter level. An old directory whose replacement never
// took its place is the only copy, so it gets its name back instead.
func (l *Library) cleanup() {
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := l.readDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			rel := join(dir, name)
			if strings.HasPrefix(name, ".") && (strings.Contains(name, ".tmp-") || strings.Contains(name, ".old-")) {
				if l.restoreOld(dir, name) {
					continue
				}
				if err := l.root.RemoveAll(rel); err != nil {
					slog.Warn("remove leftover", "path", rel, "err", err)
				} else {
					slog.Info("removed leftover", "path", rel)
				}
				continue
			}
			if depth < 3 && !hidden(name) && e.IsDir() {
				walk(rel, depth+1)
			}
		}
	}
	walk(".", 0)
}

// restoreOld gives the directory name, moved aside by fsutil.OldName, its own
// name back when nothing has that name. It reports whether name must be kept:
// also when it could not be renamed.
func (l *Library) restoreOld(dir, name string) bool {
	i := strings.LastIndex(name, ".old-")
	if i <= 1 {
		return false
	}
	old, rel := join(dir, name), join(dir, name[1:i])
	if fi, err := l.root.Lstat(old); err != nil || !fi.IsDir() {
		return false
	}
	if _, err := l.root.Lstat(rel); err == nil {
		return false
	} else if !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("restore leftover", "path", old, "err", err)
		return true
	}
	if err := l.root.Rename(old, rel); err != nil {
		slog.Warn("restore leftover", "path", old, "err", err)
	} else {
		slog.Info("restored leftover", "path", rel)
	}
	return true
}

// join joins slash-separated path segments relative to the root.
func join(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('/')
		}
		b.WriteString(p)
	}
	if b.Len() == 0 {
		return "."
	}
	return b.String()
}

func now() time.Time {
	return time.Now().Truncate(time.Second)
}
