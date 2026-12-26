package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/kinabcd/lorek/internal/fsutil"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

// The reading history: what was read last, on the bookshelf or online, one
// entry for each series, newest first. It is kept in <data>/history.json,
// apart from the progress, and clearing it changes no progress.

// historyMax is how many series the history keeps.
const historyMax = 200

type historyEntry struct {
	// Series is the bookshelf series; Source and Remote the online series
	// otherwise.
	Series    string      `json:"series,omitempty"`
	Source    string      `json:"source,omitempty"`
	Remote    string      `json:"remote,omitempty"`
	Type      source.Kind `json:"type"`
	Name      string      `json:"name"`
	Book      string      `json:"book"`
	BookTitle string      `json:"bookTitle,omitempty"`
	Unit      string      `json:"unit"`
	UnitTitle string      `json:"unitTitle"`
	Page      int         `json:"page"`
	Position  float64     `json:"position"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

func (e historyEntry) key() string {
	if e.Series != "" {
		return "s/" + e.Series
	}
	return "r/" + e.Source + "/" + e.Remote
}

type historyFile struct {
	Version int            `json:"version"`
	Entries []historyEntry `json:"entries"`
}

type history struct {
	mu sync.Mutex
}

func (s *Server) historyPath() string {
	return filepath.Join(s.dataDir, "history.json")
}

// change changes the history under its lock.
func (h *history) change(s *Server, fn func(list []historyEntry) []historyEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := s.readHistory()
	list = fn(list)
	if len(list) > historyMax {
		list = list[:historyMax]
	}
	if err := fsutil.WriteJSON(s.historyPath(), historyFile{1, list}); err != nil {
		slog.Warn("history", "err", err)
	}
}

// readHistory reads the history; it starts empty.
func (s *Server) readHistory() []historyEntry {
	data, err := os.ReadFile(s.historyPath())
	if errors.Is(err, fs.ErrNotExist) {
		return []historyEntry{}
	}
	var f historyFile
	if err == nil {
		err = json.Unmarshal(data, &f)
	}
	if err != nil {
		slog.Warn("history", "err", err)
	}
	return f.Entries
}

// localEntry is the history entry of unit uid of book bid of ls.
func localEntry(ls *library.Series, bid, uid string, page int, position float64, at time.Time) historyEntry {
	e := historyEntry{Series: ls.ID, Type: source.Kind(ls.BookType(bid)), Name: ls.Name, Book: bid, Unit: uid, Page: page, Position: position, UpdatedAt: at}
	if b, u := ls.FindUnit(bid, uid); u != nil {
		e.UnitTitle = u.Title
		if len(ls.Books) > 1 || b.ID != "-" {
			e.BookTitle = b.Title
		}
	} else {
		e.UnitTitle = library.UnitTitle(uid)
	}
	return e
}

// record puts e first in the history.
func (h *history) record(s *Server, e historyEntry) {
	h.change(s, func(list []historyEntry) []historyEntry {
		k := e.key()
		list = slices.DeleteFunc(list, func(x historyEntry) bool { return x.key() == k })
		return slices.Insert(list, 0, e)
	})
}

// recordLocal records reading unit uid of book bid of bookshelf series sid.
func (h *history) recordLocal(s *Server, ls *library.Series, u library.ProgressUpdate) {
	h.record(s, localEntry(ls, u.Book, u.Unit, max(u.Page, 0), min(max(u.Position, 0), 1), stamp()))
}

// toLocal makes the entry of remote series rsid that of bookshelf series
// sid, once it is on the bookshelf.
func (h *history) toLocal(s *Server, rid, rsid, sid string) {
	ls, err := s.lib.Series(sid)
	if err != nil {
		return
	}
	h.change(s, func(list []historyEntry) []historyEntry {
		i := slices.IndexFunc(list, func(x historyEntry) bool { return x.Series == "" && x.Source == rid && x.Remote == rsid })
		if i < 0 {
			return list
		}
		e := list[i]
		list = slices.Delete(list, i, i+1)
		if slices.ContainsFunc(list, func(x historyEntry) bool { return x.Series == sid }) {
			return list // the bookshelf series has its own, kept
		}
		bid := ""
		if lb := ls.OriginBook(rid, rsid, e.Book); lb != nil {
			bid = lb.ID
		}
		if bid == "" {
			return slices.Insert(list, i, e) // a novel volume not on the bookshelf
		}
		book, uid := ls.ChapterUnit(bid, e.Unit)
		n := localEntry(ls, book, uid, e.Page, e.Position, e.UpdatedAt)
		return slices.Insert(list, i, n)
	})
}

// toRemote makes the entry of bookshelf series ls that of its online series
// when it was in book bid, which is being unlinked or deleted.
func (h *history) toRemote(s *Server, ls *library.Series, bid string) {
	b := ls.FindBook(bid)
	if b == nil || b.Origin == nil {
		return
	}
	o := b.Origin
	h.change(s, func(list []historyEntry) []historyEntry {
		i := slices.IndexFunc(list, func(x historyEntry) bool { return x.Series == ls.ID })
		if i < 0 {
			return list
		}
		e := list[i]
		ch, ok := library.OnlineChapter(e.Unit)
		// An online unit may be in another book than that of its chapter.
		if from, _ := ls.OnlineSource(e.Book, e.Unit); from != nil && from.ID != bid || from == nil && e.Book != bid {
			return list
		}
		if !ok {
			for c, u := range o.Units {
				if u == e.Unit {
					ch, ok = c, true
				}
			}
		}
		list = slices.Delete(list, i, i+1)
		if !ok || slices.ContainsFunc(list, func(x historyEntry) bool { return x.Source == o.Source && x.Remote == o.ID }) {
			return list
		}
		rbook := o.Book
		if rbook == "" {
			rbook = source.OnlineBook
		}
		n := historyEntry{Source: o.Source, Remote: o.ID, Type: e.Type, Name: e.Name, Book: rbook, Unit: ch, UnitTitle: e.UnitTitle,
			Page: e.Page, Position: e.Position, UpdatedAt: e.UpdatedAt}
		return slices.Insert(list, i, n)
	})
}

// forget drops the entry of a deleted bookshelf series.
func (h *history) forget(s *Server, sid string) {
	h.change(s, func(list []historyEntry) []historyEntry {
		return slices.DeleteFunc(list, func(x historyEntry) bool { return x.Series == sid })
	})
}

// historyItem is an entry as listed, with what the page shows of it.
type historyItem struct {
	historyEntry
	SourceName   string `json:"sourceName,omitempty"`
	HasCover     bool   `json:"hasCover,omitempty"`
	CoverVersion string `json:"coverVersion,omitempty"`
}

func (s *Server) getHistory(w http.ResponseWriter, r *http.Request) {
	s.hist.mu.Lock()
	list := s.readHistory()
	s.hist.mu.Unlock()
	out := []historyItem{}
	for _, e := range list {
		it := historyItem{historyEntry: e}
		if e.Series != "" {
			ls, err := s.lib.Series(e.Series)
			if err != nil {
				continue
			}
			it.Name, it.HasCover, it.CoverVersion = ls.Name, ls.HasCover, ls.CoverVersion
			// An online unit downloaded or moved since is read as it is now.
			if book, uid := ls.UnitNow(e.Book, e.Unit); uid != e.Unit || book != e.Book {
				if b := ls.FindBook(book); b != nil && book != e.Book {
					it.BookTitle = b.Title
				}
				it.Book, it.Unit = book, uid
			}
		} else if rm, ok := s.remote(e.Source); ok {
			it.SourceName = rm.cfg.Name
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) clearHistory(w http.ResponseWriter, r *http.Request) {
	s.hist.change(s, func([]historyEntry) []historyEntry { return []historyEntry{} })
	w.WriteHeader(http.StatusNoContent)
}
