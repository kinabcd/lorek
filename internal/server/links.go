package server

import (
	"net/http"
	"slices"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

// Links pasted on the series page: the address of an online novel adds it
// to the series a series follows, the address of one book of an online
// series makes a new book linked to it.

// remoteRef names an online series, or one of its books.
type remoteRef struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Book   string `json:"book,omitempty"` // remote book ID; "-" for the only one
	// Update is what is done about what it adds, by default as the source
	// says.
	Update library.UpdateMode `json:"update,omitempty"`
}

// linkedElsewhere returns the name of the bookshelf series other than ls
// linked to remote series id, or "".
func (s *Server) linkedElsewhere(ls *library.Series, rid, id string) string {
	other, _ := s.lib.FindOrigin(rid, id)
	if other == "" || other == ls.ID {
		return ""
	}
	if o, err := s.lib.Series(other); err == nil {
		return o.Name
	}
	return library.DecodeName(other)
}

// startFrom makes what remote series d has now the starting point of the
// automatic update of the books that checked reports true for. A remote
// series never checked starts from all it has.
func (s *Server) startFrom(rid string, d *source.SeriesDetail, checked func(source.Book) bool) {
	if s.readState(rid, d.ID).Checked.IsZero() {
		s.markChecked(rid, d.ID, d)
		return
	}
	s.markBooksChecked(rid, d.ID, d, checked)
}

// followRequest is the body of POST /api/series/{sid}/follows.
type followRequest struct {
	Source string             `json:"source"`
	ID     string             `json:"id"`
	Update library.UpdateMode `json:"update,omitempty"` // as in remoteRef
	// Books are the remote books to add to the series right away, their
	// chapters online.
	Books []string `json:"books,omitempty"`
}

// newBookTitle names the bookshelf book made for book b of d.
func newBookTitle(d *source.SeriesDetail, b source.Book) string {
	if len(d.Books) > 1 && b.Title != "" {
		return b.Title
	}
	return d.Name
}

func kindOf(d *source.SeriesDetail) library.Kind {
	if d.Kind == source.KindNovel {
		return library.KindNovel
	}
	return library.KindComic
}

// addFollow makes series {sid} follow an online series too: the volumes it
// adds from now on become books of the series, as do those asked for now.
func (s *Server) addFollow(w http.ResponseWriter, r *http.Request) {
	var req followRequest
	if !decode(w, r, &req) || !validUpdate(w, req.Update) {
		return
	}
	ls, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	rm, ok := s.remote(req.Source)
	if !ok {
		writeError(w, http.StatusBadRequest, "找不到線上來源「"+req.Source+"」，可能已從探索頁移除")
		return
	}
	if name := s.linkedElsewhere(ls, rm.cfg.ID, req.ID); name != "" {
		writeError(w, http.StatusConflict, "這部線上作品已連結到書架上的「"+name+"」")
		return
	}
	d, err := s.detail(r.Context(), rm, req.ID, true)
	if err != nil {
		remoteFail(w, err)
		return
	}
	if ls.FollowOf(rm.cfg.ID, d.ID) != nil {
		writeError(w, http.StatusConflict, "這個系列已經追蹤這部作品")
		return
	}
	var add []source.Book // in the order of the source
	if len(req.Books) > 0 {
		if err := downloadable(d); err != nil {
			remoteFail(w, err)
			return
		}
		for _, id := range req.Books {
			if !slices.ContainsFunc(d.Books, func(b source.Book) bool { return b.ID == id }) {
				writeError(w, http.StatusNotFound, "線上作品沒有這一本")
				return
			}
			if lb := ls.OriginBook(rm.cfg.ID, d.ID, id); lb != nil {
				writeError(w, http.StatusConflict, "這一本已經連結到「"+lb.Title+"」")
				return
			}
		}
		for _, b := range d.Books {
			if slices.Contains(req.Books, b.ID) {
				add = append(add, b)
			}
		}
	}
	before := ls
	f := library.Follow{Source: rm.cfg.ID, ID: d.ID}
	f.SetUpdateMode(updateMode(rm, req.Update))
	ls, err = s.lib.Follow(ls.ID, f)
	if err != nil {
		fail(w, err)
		return
	}
	// The volumes there now are not new; those on the bookshelf keep what
	// their own check found.
	s.startFrom(rm.cfg.ID, d, func(b source.Book) bool { return before.OriginBook(rm.cfg.ID, d.ID, b.ID) == nil })
	for _, b := range add {
		if ls, _, err = s.addVolume(ls, kindOf(d), rm.cfg.ID, d.ID, b.ID, newBookTitle(d, b)); err != nil {
			fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, ls)
}

// linkNewBook adds to series sid a book linked to one book of an online
// series, named title or else after that book. Its chapters there now are
// not downloaded; later ones are treated as ref.Update says.
func (s *Server) linkNewBook(w http.ResponseWriter, r *http.Request, sid, title string, ref remoteRef) {
	if !validUpdate(w, ref.Update) {
		return
	}
	ls, err := s.lib.Series(sid)
	if err != nil {
		fail(w, err)
		return
	}
	rm, ok := s.remote(ref.Source)
	if !ok {
		writeError(w, http.StatusBadRequest, "找不到線上來源「"+ref.Source+"」，可能已從探索頁移除")
		return
	}
	if name := s.linkedElsewhere(ls, rm.cfg.ID, ref.ID); name != "" {
		writeError(w, http.StatusConflict, "這部線上作品已連結到書架上的「"+name+"」")
		return
	}
	d, err := s.detail(r.Context(), rm, ref.ID, true)
	if err == nil {
		err = downloadable(d)
	}
	if err != nil {
		remoteFail(w, err)
		return
	}
	if ref.Book == "" {
		ref.Book = source.OnlineBook
	}
	i := slices.IndexFunc(d.Books, func(b source.Book) bool { return b.ID == ref.Book })
	if i < 0 {
		writeError(w, http.StatusNotFound, "線上作品沒有這一本")
		return
	}
	rb := d.Books[i]
	if lb := ls.OriginBook(rm.cfg.ID, d.ID, rb.ID); lb != nil {
		writeError(w, http.StatusConflict, "這一本已經連結到「"+lb.Title+"」")
		return
	}
	if title == "" {
		title = newBookTitle(d, rb)
	}
	ls, bid, err := s.addVolume(ls, kindOf(d), rm.cfg.ID, d.ID, rb.ID, title)
	if mode := updateMode(rm, ref.Update); err == nil && (ref.Update != "" || mode != library.UpdateDownload) {
		ls, err = s.lib.SetUpdateMode(ls.ID, bid, mode)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.startFrom(rm.cfg.ID, d, func(b source.Book) bool { return b.ID == rb.ID })
	writeJSON(w, http.StatusOK, ls)
}

func (s *Server) linkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/series/{sid}/follows", s.addFollow)
}
