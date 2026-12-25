package server

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

// Online units (see library.ModeOnline): the chapters of a linked book not
// downloaded are read through the source from the bookshelf, and the
// reading progress of a remote series on the bookshelf is kept in its
// progress.json:
//   - putting it on the bookshelf moves the progress kept online in;
//   - while it is there, the online reader reads and writes that progress;
//   - unlinking or deleting it moves the progress back.
//
// Volumes of a novel that have no book yet stay online, as before.

// catalogOf is the chapter list of book rbook of d, or of every book when
// rbook is "".
func catalogOf(d *source.SeriesDetail, rbook string) []library.OriginChapter {
	out := []library.OriginChapter{}
	for _, b := range d.Books {
		if rbook != "" && b.ID != rbook {
			continue
		}
		for _, u := range b.Units {
			out = append(out, library.OriginChapter{ID: u.ID, Title: u.Title, Uploaded: u.Uploaded})
		}
	}
	return out
}

// saveCatalog records the chapter list of d in the bookshelf books linked
// to it.
func (s *Server) saveCatalog(rid, sid string, d *source.SeriesDetail) {
	for _, sum := range s.lib.List() {
		for _, o := range sum.Origins {
			if o.Source != rid || o.ID != sid {
				continue
			}
			if _, err := s.lib.SetCatalog(sum.ID, o.Book, catalogOf(d, o.RemoteBook)); err != nil {
				slog.Warn("chapter list", "series", sum.ID, "book", o.Book, "err", err)
			}
		}
	}
}

// keptDetail returns the series detail fetched last, if it is still kept.
func (s *Server) keptDetail(rid, sid string) *source.SeriesDetail {
	s.rem.mu.Lock()
	defer s.rem.mu.Unlock()
	if c, ok := s.rem.details[rid+"/"+sid]; ok {
		return c.d
	}
	return nil
}

// moveIn moves the progress kept online for the chapters of book bid of
// series sid into the bookshelf, after the book was linked.
func (s *Server) moveIn(sid, bid string) {
	ls, err := s.lib.Series(sid)
	if err != nil {
		return
	}
	b := ls.FindBook(bid)
	if b == nil || b.Origin == nil {
		return
	}
	o := b.Origin
	st := s.readState(o.Source, o.ID)
	mine := func(rbook string) bool { return o.Book == "" || rbook == o.Book }
	var finished []string
	for rbook, list := range st.Finished {
		if mine(rbook) {
			finished = append(finished, list...)
		}
	}
	var at *library.OnlinePosition
	if st.Unit != "" && mine(st.Book) {
		at = &library.OnlinePosition{Chapter: st.Unit, Page: st.Page, Position: st.Position, UpdatedAt: st.UpdatedAt}
	}
	if len(finished) > 0 || at != nil {
		if _, err := s.lib.ImportOnlineProgress(sid, bid, finished, at); err != nil {
			slog.Warn("move progress in", "series", sid, "err", err)
			return
		}
		if _, err := s.updateState(o.Source, o.ID, func(st *remoteState) {
			for rbook := range st.Finished {
				if mine(rbook) {
					delete(st.Finished, rbook)
				}
			}
			if at != nil {
				st.Book, st.Unit, st.UnitTitle, st.Page, st.Position = "", "", "", 0, 0
			}
		}); err != nil {
			slog.Warn("move progress in", "series", sid, "err", err)
		}
	}
	s.hist.toLocal(s, o.Source, o.ID, sid)
}

// moveOut moves the progress of the chapters of book bid of ls back online,
// before the book is unlinked or the series deleted. Units downloaded stay
// read on the bookshelf as well.
func (s *Server) moveOut(ls *library.Series, bid string) {
	b := ls.FindBook(bid)
	if b == nil || b.Origin == nil {
		return
	}
	o := b.Origin
	finished, at := ls.OnlineProgress(bid)
	if len(finished) > 0 || at != nil {
		d := s.keptDetail(o.Source, o.ID)
		bookOf := func(ch string) (rbook, title string) {
			rbook = o.Book
			if d != nil {
				if p, ok := neighbors(d, ch); ok {
					return p.book, p.title
				}
			}
			for _, c := range o.Chapters {
				if c.ID == ch {
					title = c.Title
				}
			}
			if rbook == "" {
				rbook = source.OnlineBook
			}
			return rbook, title
		}
		if _, err := s.updateState(o.Source, o.ID, func(st *remoteState) {
			for _, ch := range finished {
				rbook, _ := bookOf(ch)
				setFinished(st, rbook, ch, true)
			}
			if at != nil && (st.Unit == "" || at.UpdatedAt.After(st.UpdatedAt)) {
				st.Book, st.UnitTitle = bookOf(at.Chapter)
				st.Unit, st.Page, st.Position, st.UpdatedAt = at.Chapter, at.Page, at.Position, at.UpdatedAt
			}
			if st.Name == "" {
				st.Name = ls.Name
			}
			if st.Kind == "" {
				st.Kind = source.Kind(ls.BookType(bid))
			}
		}); err != nil {
			slog.Warn("move progress out", "series", ls.ID, "err", err)
		}
	}
	s.hist.toRemote(s, ls, bid)
}

// linkedUnit returns the bookshelf unit standing for chapter ch of book
// rbook of remote series rsid, when that book is on the bookshelf.
func (s *Server) linkedUnit(rid, rsid, rbook, ch string) (*library.Series, string, string, bool) {
	lid, _ := s.lib.FindOrigin(rid, rsid)
	if lid == "" {
		return nil, "", "", false
	}
	ls, err := s.lib.Series(lid)
	if err != nil {
		return nil, "", "", false
	}
	lb := ls.OriginBook(rid, rsid, rbook)
	if lb == nil {
		return nil, "", "", false
	}
	return ls, lb.ID, ls.ChapterUnit(lb.ID, ch), true
}

// progressOf is the reading progress of remote series d as the online
// reader sees it: from the bookshelf for its books there, from the state
// kept online for the others.
func (s *Server) progressOf(rid string, d *source.SeriesDetail, st remoteState) *progressView {
	pv := st.progress()
	lid, _ := s.lib.FindOrigin(rid, d.ID)
	if lid == "" {
		return pv
	}
	ls, err := s.lib.Series(lid)
	if err != nil {
		return pv
	}
	if pv == nil {
		pv = &progressView{Finished: map[string][]string{}}
	}
	for _, b := range d.Books {
		lb := ls.OriginBook(rid, d.ID, b.ID)
		if lb == nil {
			continue
		}
		delete(pv.Finished, b.ID)
		p := ls.Progress
		for _, u := range b.Units {
			uid := ls.ChapterUnit(lb.ID, u.ID)
			if p != nil && slices.Contains(p.Finished[lb.ID], uid) {
				pv.Finished[b.ID] = append(pv.Finished[b.ID], u.ID)
			}
			if p != nil && p.Book == lb.ID && p.Unit == uid && (pv.Unit == "" || !p.UpdatedAt.Before(pv.UpdatedAt)) {
				pv.Book, pv.Unit, pv.Page, pv.Position, pv.UpdatedAt = b.ID, u.ID, p.Page, p.Position, p.UpdatedAt
			}
		}
	}
	if pv.Unit == "" && len(pv.Finished) == 0 {
		return nil
	}
	return pv
}

// onlineTarget is where an online unit of the bookshelf is read.
type onlineTarget struct {
	rm      *remote
	series  string // remote series
	chapter string
}

var errSourceGone = errors.New("這一本連結的線上來源已不在設定中")

// onlineUnit resolves unit uid of book bid when it is an online unit.
func (s *Server) onlineUnit(ls *library.Series, bid, uid string) (onlineTarget, bool, error) {
	ch, ok := library.OnlineChapter(uid)
	if !ok {
		return onlineTarget{}, false, nil
	}
	b := ls.FindBook(bid)
	if b == nil || b.Origin == nil || !slices.ContainsFunc(b.Origin.Chapters, func(c library.OriginChapter) bool { return c.ID == ch }) {
		return onlineTarget{}, true, library.ErrNotFound
	}
	rm, ok := s.remote(b.Origin.Source)
	if !ok {
		return onlineTarget{}, true, errSourceGone
	}
	return onlineTarget{rm, b.Origin.ID, ch}, true, nil
}

// onlineFail reports an error reading an online unit.
func onlineFail(w http.ResponseWriter, err error) {
	if errors.Is(err, errSourceGone) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	remoteFail(w, err)
}

// onlineChapter serves the pages of online comic unit uid, with its
// neighbors on the bookshelf.
func (s *Server) onlineChapter(w http.ResponseWriter, r *http.Request, ls *library.Series, bid, uid string, t onlineTarget) error {
	_, p, err := s.locate(r.Context(), t.rm, t.series, t.chapter)
	if err != nil {
		return err
	}
	pages, err := t.rm.src.Pages(r.Context(), t.series, p.book, t.chapter)
	if err != nil {
		return err
	}
	s.preparePages(s.readCacheDir(t.rm.cfg.ID, t.series, t.chapter), len(pages))
	prev, next := ls.Neighbors(bid, uid)
	_, u := ls.FindUnit(bid, uid)
	title := p.title
	if u != nil {
		title = u.Title
	}
	writeJSON(w, http.StatusOK, chapterResponse{title, library.ModeOnline, toPages(pages), prev, next})
	return nil
}

// onlineArticle serves online novel unit uid, with its neighbors on the
// bookshelf; its images come from the source.
func (s *Server) onlineArticle(w http.ResponseWriter, r *http.Request, ls *library.Series, bid, uid string, t onlineTarget) error {
	_, p, err := s.locate(r.Context(), t.rm, t.series, t.chapter)
	if err != nil {
		return err
	}
	md, err := t.rm.src.Article(r.Context(), t.series, p.book, t.chapter)
	if err != nil {
		return err
	}
	prev, next := ls.Neighbors(bid, uid)
	_, u := ls.FindUnit(bid, uid)
	title := p.title
	if u != nil {
		title = u.Title
	}
	base := "/api/remote/" + url.PathEscape(t.rm.cfg.ID) + "/series/" + url.PathEscape(t.series) + "/asset/" +
		url.PathEscape(p.book) + "/" + url.PathEscape(t.chapter) + "/"
	writeJSON(w, http.StatusOK, articleResponse{title, md, prev, next, base})
	return nil
}

// putHidden hides remote chapters from a linked book, or shows them again.
func (s *Server) putHidden(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Chapters []string `json:"chapters"`
		Hidden   bool     `json:"hidden"`
	}
	if !decode(w, r, &req) {
		return
	}
	ls, b, ok := s.originBook(w, r)
	if !ok {
		return
	}
	s.respondSeries(w)(s.lib.SetHidden(ls.ID, b.ID, req.Chapters, req.Hidden))
}

// putMapping makes a unit of a linked book stand for a remote chapter, as
// if downloaded from there, or with chapter "" for none.
func (s *Server) putMapping(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Unit    string `json:"unit"`
		Chapter string `json:"chapter"`
	}
	if !decode(w, r, &req) {
		return
	}
	ls, b, ok := s.originBook(w, r)
	if !ok {
		return
	}
	s.respondSeries(w)(s.lib.MapChapter(ls.ID, b.ID, req.Unit, req.Chapter))
}

func (s *Server) onlineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/series/{sid}/books/{bid}/hidden", s.putHidden)
	mux.HandleFunc("PUT /api/series/{sid}/books/{bid}/mapping", s.putMapping)
	mux.HandleFunc("GET /api/history", s.getHistory)
	mux.HandleFunc("DELETE /api/history", s.clearHistory)
}

// stamp is the time a progress update is recorded at.
func stamp() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}
