package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

// Automatic update (spec §8.5): every series downloaded from an online
// source is checked every AutoUpdateHours, unless its update mode is off.
// That brings the chapter list up to date; in mode download, the chapters
// that appeared since the last check are downloaded too. The chapters known
// at the first download, or at the first check, are the starting point.

// updateTick is how often the updater looks for series that are due.
const updateTick = 10 * time.Minute

// updatePause spaces out checks so the sources are not hammered.
var updatePause = 2 * time.Second

type updater struct {
	mu   sync.Mutex // one check at a time
	wake chan struct{}
}

func (s *Server) startUpdater(ctx context.Context) {
	s.upd.wake = make(chan struct{}, 1)
	s.dl.wg.Add(1)
	go func() {
		defer s.dl.wg.Done()
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		for {
			force := false
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-s.upd.wake:
				force = true
			}
			s.checkDue(ctx, force)
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			t.Reset(updateTick)
		}
	}()
}

// checkDue checks the series whose last check is older than the interval,
// or all of them when force is set.
func (s *Server) checkDue(ctx context.Context, force bool) {
	hours := s.config().AutoUpdateHours
	if hours == 0 && !force {
		return
	}
	every := time.Duration(hours) * time.Hour
	for _, sum := range s.lib.List() {
		// A series and its books linked to one remote series are checked
		// together.
		type key struct{ source, id string }
		var linked []key
		for _, f := range sum.Follows {
			linked = append(linked, key{f.Source, f.ID})
		}
		for _, ref := range sum.Origins {
			if k := (key{ref.Source, ref.ID}); !slices.Contains(linked, k) {
				linked = append(linked, k)
			}
		}
		for _, k := range linked {
			if ctx.Err() != nil {
				return
			}
			ls, err := s.lib.Series(sum.ID)
			if err != nil {
				continue
			}
			auto := func(b *library.Book) bool { return b.Origin.UpdateMode() != library.UpdateOff }
			f := ls.FollowOf(k.source, k.id)
			volumes := f != nil && f.UpdateMode() != library.UpdateOff
			if !volumes && !slices.ContainsFunc(linkedBooks(ls, k.source, k.id), auto) {
				continue
			}
			rm, ok := s.remote(k.source)
			if !ok {
				continue
			}
			st := s.readState(rm.cfg.ID, k.id)
			if !force && time.Since(st.lastTry()) < every {
				continue
			}
			// Automatic checks are background work, a click on "check now"
			// is not.
			if _, err := s.checkOrigin(source.WithBackground(ctx), rm, ls, k.id, auto, volumes); err != nil {
				slog.Warn("auto update", "series", ls.Name, "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(updatePause):
			}
		}
	}
}

// follows reports whether series ls follows remote series id.
func follows(ls *library.Series, source, id string) bool {
	return ls.FollowOf(source, id) != nil
}

// linkedBooks lists the books of ls linked to remote series id.
func linkedBooks(ls *library.Series, source, id string) []*library.Book {
	var out []*library.Book
	for i := range ls.Books {
		if o := ls.Books[i].Origin; o != nil && o.Source == source && o.ID == id {
			out = append(out, &ls.Books[i])
		}
	}
	return out
}

type checkResult struct {
	New  int   `json:"new"`
	Job  *Job  `json:"job,omitempty"`
	Jobs []Job `json:"jobs,omitempty"`
}

// checkOrigin asks the source for remote series id again, which updates the
// chapter lists of the books linked there, and looks for:
//   - in each book of ls linked there that want reports true, the chapters
//     added since the last check;
//   - when volumes is set, the volumes added since the last check, with all
//     their chapters.
//
// In update mode download the chapters are queued, a new volume getting its
// book when its first chapter is in. Otherwise they stay online, and a new
// volume gets its book right away.
//
// Volumes known before but not on the bookshelf are left alone.
func (s *Server) checkOrigin(ctx context.Context, rm *remote, ls *library.Series, id string, want func(*library.Book) bool, volumes bool) (checkResult, error) {
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	rid := rm.cfg.ID
	d, err := s.fetchChapters(ctx, rm, id)
	if err != nil {
		s.updateState(rid, id, func(st *remoteState) {
			st.Tried = time.Now().UTC()
			st.CheckError = err.Error()
		})
		return checkResult{}, err
	}
	st := s.readState(rid, id)
	res := checkResult{}
	failed := func(err error) (checkResult, error) {
		// Known stays as it was, so the next check tries again.
		s.updateState(rid, id, func(st *remoteState) {
			st.Tried = time.Now().UTC()
			st.CheckError = err.Error()
		})
		return res, err
	}
	// considered tells the books this check looks at.
	considered := func(b source.Book) bool {
		if lb := ls.OriginBook(rid, id, b.ID); lb != nil {
			return want(lb)
		}
		return volumes
	}
	if st.Checked.IsZero() {
		considered = nil // the first check: everything there is the start
	} else {
		for _, b := range d.Books {
			if !considered(b) {
				continue
			}
			var fresh []source.Unit
			var mode library.UpdateMode
			lb := ls.OriginBook(rid, id, b.ID)
			switch {
			case lb != nil:
				mode = lb.Origin.UpdateMode()
				for _, u := range b.Units {
					if _, done := ls.OriginUnit(lb.ID, u.ID); !done && !slices.Contains(st.Known, u.ID) && !lb.Origin.IsHidden(u.ID) {
						fresh = append(fresh, u)
					}
				}
			case volumes:
				// A volume is new when none of its chapters was known.
				if slices.ContainsFunc(b.Units, func(u source.Unit) bool { return slices.Contains(st.Known, u.ID) }) {
					continue
				}
				fresh = b.Units
				mode = ls.FollowOf(rid, id).UpdateMode()
			}
			if len(fresh) == 0 {
				continue
			}
			res.New += len(fresh)
			if mode != library.UpdateDownload {
				if lb == nil {
					kind := library.KindComic
					if d.Kind == source.KindNovel {
						kind = library.KindNovel
					}
					next, _, err := s.addVolume(ls, kind, rid, id, b.ID, b.Title)
					if err != nil {
						return failed(err)
					}
					ls = next
				}
				continue
			}
			j, err := s.queueJob(rm, d, ls, b, fresh, true)
			if err != nil {
				return failed(err)
			}
			res.Jobs = append(res.Jobs, j)
		}
	}
	if len(res.Jobs) > 0 {
		res.Job = &res.Jobs[0]
	}
	s.markBooksChecked(rid, id, d, considered)
	return res, nil
}

// fetchChapters has the source fetch the series again from its site, and
// returns the new detail.
func (s *Server) fetchChapters(ctx context.Context, rm *remote, id string) (*source.SeriesDetail, error) {
	if err := rm.src.Refresh(ctx, id); err != nil {
		return nil, err
	}
	d, err := rm.src.Series(ctx, id)
	if err != nil {
		return nil, err
	}
	s.rem.mu.Lock()
	s.rem.details[rm.cfg.ID+"/"+id] = cachedDetail{d, time.Now()}
	s.rem.mu.Unlock()
	s.saveCatalog(rm.cfg.ID, id, d)
	return d, nil
}

// markChecked records the chapters of d as known.
func (s *Server) markChecked(rid, sid string, d *source.SeriesDetail) {
	s.markBooksChecked(rid, sid, d, nil)
}

// markBooksChecked records the chapters of the books of d that checked
// reports true for as known, or of all books when checked is nil. The
// chapters of other books stay as known as they were, so a later check
// still finds what is new in them.
func (s *Server) markBooksChecked(rid, sid string, d *source.SeriesDetail, checked func(source.Book) bool) {
	now := time.Now().UTC()
	if _, err := s.updateState(rid, sid, func(st *remoteState) {
		if d.Name != "" {
			st.Name = d.Name
		}
		st.Books = nil
		if len(d.Books) > 1 {
			st.Books = map[string]string{}
			for _, b := range d.Books {
				if b.Title != "" {
					st.Books[b.ID] = b.Title
				}
			}
		}
		known := []string{}
		for _, b := range d.Books {
			all := checked == nil || checked(b)
			for _, u := range b.Units {
				if all || slices.Contains(st.Known, u.ID) {
					known = append(known, u.ID)
				}
			}
		}
		st.Known = known
		st.Checked, st.Tried = now, now
		st.CheckError = ""
	}); err != nil {
		slog.Warn("online state", "series", d.Name, "err", err)
	}
}

func (st remoteState) lastTry() time.Time {
	if st.Tried.After(st.Checked) {
		return st.Tried
	}
	return st.Checked
}

// ---- HTTP ----

// updateInfo is the update state of a linked book, or with Book "" of a
// series following a remote series for new volumes.
type updateInfo struct {
	Book       string `json:"book"`
	Source     string `json:"source"`
	ID         string `json:"id"`
	SourceName string `json:"sourceName"`     // "" when the source is no longer configured
	Name       string `json:"name,omitempty"` // of the online series, as last seen
	// BookName is the title there of the linked book, when the online series
	// has several.
	BookName string             `json:"bookName,omitempty"`
	Update   library.UpdateMode `json:"update"`
	Hours    int                `json:"hours"`
	Checked  time.Time          `json:"checked,omitzero"`
	Tried    time.Time          `json:"tried,omitzero"`
	Error    string             `json:"error,omitempty"`
	// Next is when the next automatic check is due, if one will happen.
	Next time.Time `json:"next,omitzero"`
}

func (s *Server) updateInfo(b *library.Book) updateInfo {
	o := b.Origin
	return s.linkInfo(b.ID, o.Source, o.ID, o.Book, o.UpdateMode())
}

func (s *Server) followInfo(f *library.Follow) updateInfo {
	return s.linkInfo("", f.Source, f.ID, "", f.UpdateMode())
}

func (s *Server) linkInfo(book, source, id, rbook string, mode library.UpdateMode) updateInfo {
	st := s.readState(source, id)
	info := updateInfo{
		Book: book, Source: source, ID: id, Name: st.Name, BookName: st.Books[rbook], Update: mode, Hours: s.config().AutoUpdateHours,
		Checked: st.Checked, Tried: st.Tried, Error: st.CheckError,
	}
	if rm, ok := s.remote(source); ok {
		info.SourceName = rm.cfg.Name
		if mode != library.UpdateOff && info.Hours > 0 {
			info.Next = st.lastTry().Add(time.Duration(info.Hours) * time.Hour)
			if now := time.Now().UTC(); info.Next.Before(now) {
				info.Next = now // due; the updater gets to it within updateTick
			}
		}
	}
	return info
}

// getUpdates lists the update state of the linked books of a series.
func (s *Server) getUpdates(w http.ResponseWriter, r *http.Request) {
	ls, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	out := []updateInfo{}
	for i := range ls.Follows {
		out = append(out, s.followInfo(&ls.Follows[i]))
	}
	for i := range ls.Books {
		if ls.Books[i].Origin != nil {
			out = append(out, s.updateInfo(&ls.Books[i]))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// originBook resolves {sid} and {bid} to a book linked to a source.
func (s *Server) originBook(w http.ResponseWriter, r *http.Request) (*library.Series, *library.Book, bool) {
	ls, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return nil, nil, false
	}
	b := ls.FindBook(r.PathValue("bid"))
	if b == nil {
		writeError(w, http.StatusNotFound, "not found")
		return nil, nil, false
	}
	if b.Origin == nil {
		writeError(w, http.StatusNotFound, "這一本沒有連結線上來源")
		return nil, nil, false
	}
	return ls, b, true
}

func (s *Server) putUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Update library.UpdateMode `json:"update"`
	}
	if !decode(w, r, &req) {
		return
	}
	ls, b, ok := s.originBook(w, r)
	if !ok {
		return
	}
	ls, err := s.lib.SetUpdateMode(ls.ID, b.ID, req.Update)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.updateInfo(ls.FindBook(b.ID)))
}

// checkNow checks one book right away, also when its update mode is off;
// new chapters are downloaded only in mode download.
func (s *Server) checkNow(w http.ResponseWriter, r *http.Request) {
	ls, b, ok := s.originBook(w, r)
	if !ok {
		return
	}
	rm, ok := s.remote(b.Origin.Source)
	if !ok {
		writeError(w, http.StatusConflict, "線上來源「"+b.Origin.Source+"」已不在設定中")
		return
	}
	only := func(lb *library.Book) bool { return lb.ID == b.ID }
	res, err := s.checkOrigin(r.Context(), rm, ls, b.Origin.ID, only, false)
	if err != nil && !errors.Is(err, errQueueFull) && !errors.Is(err, errNoBook) {
		remoteFail(w, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		checkResult
		Info updateInfo `json:"info"`
	}{res, s.updateInfo(b)})
}

// putFollow sets what is done about new volumes of one remote series a
// series follows.
func (s *Server) putFollow(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Update library.UpdateMode `json:"update"`
	}
	if !decode(w, r, &req) {
		return
	}
	src, id := r.PathValue("source"), r.PathValue("id")
	ls, err := s.lib.SetFollowUpdate(r.PathValue("sid"), src, id, req.Update)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.followInfo(ls.FollowOf(src, id)))
}

// checkFollow checks a remote series a series follows right away: new
// volumes, and new chapters of every book linked to it.
func (s *Server) checkFollow(w http.ResponseWriter, r *http.Request) {
	ls, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	f := ls.FollowOf(r.PathValue("source"), r.PathValue("id"))
	if f == nil {
		writeError(w, http.StatusNotFound, "這個系列沒有追蹤這部線上作品")
		return
	}
	rm, ok := s.remote(f.Source)
	if !ok {
		writeError(w, http.StatusConflict, "線上來源「"+f.Source+"」已不在設定中")
		return
	}
	all := func(*library.Book) bool { return true }
	res, err := s.checkOrigin(r.Context(), rm, ls, f.ID, all, true)
	if err != nil && !errors.Is(err, errQueueFull) && !errors.Is(err, errNoBook) {
		remoteFail(w, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		checkResult
		Info updateInfo `json:"info"`
	}{res, s.followInfo(f)})
}

// unfollow stops a series from following a remote series; its books keep
// their own links.
func (s *Server) unfollow(w http.ResponseWriter, r *http.Request) {
	ls, err := s.lib.Unfollow(r.PathValue("sid"), r.PathValue("source"), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ls)
}

// checkAll starts checking every book whose update mode is not off.
func (s *Server) checkAll(w http.ResponseWriter, r *http.Request) {
	select {
	case s.upd.wake <- struct{}{}:
	default:
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/series/{sid}/updates", s.getUpdates)
	mux.HandleFunc("PUT /api/series/{sid}/books/{bid}/update", s.putUpdate)
	mux.HandleFunc("POST /api/series/{sid}/books/{bid}/update", s.checkNow)
	mux.HandleFunc("POST /api/series/{sid}/books/{bid}/origin", s.relink)
	mux.HandleFunc("DELETE /api/series/{sid}/books/{bid}/origin", s.unlink)
	mux.HandleFunc("POST /api/updates", s.checkAll)
	mux.HandleFunc("PUT /api/series/{sid}/follows/{source}/{id}", s.putFollow)
	mux.HandleFunc("POST /api/series/{sid}/follows/{source}/{id}", s.checkFollow)
	mux.HandleFunc("DELETE /api/series/{sid}/follows/{source}/{id}", s.unfollow)
}
