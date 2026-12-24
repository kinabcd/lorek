package server

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

// Linking a book to an upstream (spec §8.6): a book of a bookshelf comic,
// not linked or unlinked from its old source, is linked to a remote series,
// possibly on another source, and its chapters are matched to the chapters
// there, so they are neither downloaded again nor taken as new.

type relinkRequest struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	// Book is the book of a remote comic of several to link to.
	Book string `json:"book,omitempty"`
	// Update is what is done about new chapters: by default they are
	// downloaded.
	Update library.UpdateMode `json:"update,omitempty"`
}

type relinkResult struct {
	Matched   int      `json:"matched"`   // local units matched to a remote chapter
	Local     int      `json:"local"`     // local units
	Chapters  int      `json:"chapters"`  // remote chapters
	Unmatched []string `json:"unmatched"` // titles of local units with no match
	// Missing are remote chapters not on the bookshelf; they are not taken
	// as new, but can be downloaded from the online series page.
	Missing int             `json:"missing"`
	Series  *library.Series `json:"series,omitempty"`
	Info    *updateInfo     `json:"info,omitempty"`
}

var titleNumber = regexp.MustCompile(`\d+(?:\.\d+)?`)

// normTitle folds case and drops spaces and punctuation.
func normTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// numberOf is the first number in a title, like 5 in "第05话", or -1.
func numberOf(s string) float64 {
	m := titleNumber.FindString(s)
	if m == "" {
		return -1
	}
	n, err := strconv.ParseFloat(m, 64)
	if err != nil {
		return -1
	}
	return n
}

type localUnit struct {
	ref, title string // ref is the unit ID
}

// matchChapters maps remote chapter IDs to local units: first by title, then
// by chapter number where that number is used once on both sides, so that
// "第1卷" and "第1話" are not mistaken for each other.
func matchChapters(local []localUnit, remote []source.Unit) map[string]string {
	out := map[string]string{}
	used := map[string]bool{}
	byTitle := map[string]string{}
	for _, u := range remote {
		if k := normTitle(u.Title); k != "" {
			if _, dup := byTitle[k]; dup {
				byTitle[k] = "" // ambiguous
			} else {
				byTitle[k] = u.ID
			}
		}
	}
	for _, l := range local {
		if id := byTitle[normTitle(l.title)]; id != "" && out[id] == "" {
			out[id] = l.ref
			used[l.ref] = true
		}
	}
	remoteNum := map[float64][]string{}
	for _, u := range remote {
		n := u.Number
		if n <= 0 {
			n = numberOf(u.Title)
		}
		if n >= 0 {
			remoteNum[n] = append(remoteNum[n], u.ID)
		}
	}
	localNum := map[float64][]localUnit{}
	for _, l := range local {
		if n := numberOf(l.title); n >= 0 {
			localNum[n] = append(localNum[n], l)
		}
	}
	for n, ls := range localNum {
		rs := remoteNum[n]
		if len(ls) != 1 || len(rs) != 1 || used[ls[0].ref] || out[rs[0]] != "" {
			continue
		}
		out[rs[0]] = ls[0].ref
		used[ls[0].ref] = true
	}
	return out
}

// relink links a book of a bookshelf comic, not linked yet, to a remote
// series, or to one book of a remote comic of several; with ?dry=1
// it only reports how the chapters would match.
func (s *Server) relink(w http.ResponseWriter, r *http.Request) {
	var req relinkRequest
	if !decode(w, r, &req) {
		return
	}
	if !validUpdate(w, req.Update) {
		return
	}
	ls, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	book := ls.FindBook(r.PathValue("bid"))
	if book == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if book.Type != library.KindComic {
		writeError(w, http.StatusBadRequest, "只有漫畫的本可以連結線上來源")
		return
	}
	rm, ok := s.remote(req.Source)
	if !ok {
		writeError(w, http.StatusBadRequest, "沒有這個線上來源")
		return
	}
	// To switch sources the book is unlinked first.
	if book.Origin != nil {
		writeError(w, http.StatusConflict, "這一本已連結線上來源，請先解除")
		return
	}
	if other, obid := s.lib.FindOrigin(req.Source, req.ID); other != "" && other != ls.ID {
		name := other
		if o, err := s.lib.Series(other); err == nil {
			name = o.Name
		}
		writeError(w, http.StatusConflict, "這部線上漫畫已連結到書架上的「"+name+"」的「"+library.DecodeName(obid)+"」")
		return
	}
	d, err := s.fetchChapters(r.Context(), rm, req.ID)
	if err == nil {
		err = downloadable(d)
	}
	if err == nil && d.Kind != source.KindComic {
		err = fmt.Errorf("%w: 漫畫的本只能連結線上漫畫", source.ErrWrongKind)
	}
	if err != nil {
		remoteFail(w, err)
		return
	}
	// A book is linked to one book there: the only one, or the one asked.
	rbook := req.Book
	if rbook == "" {
		if len(d.Books) != 1 {
			writeError(w, http.StatusBadRequest, "這部線上漫畫有多本，請選擇要連結哪一本")
			return
		}
		rbook = d.Books[0].ID
	}
	if !slices.ContainsFunc(d.Books, func(b source.Book) bool { return b.ID == rbook }) {
		writeError(w, http.StatusNotFound, "線上漫畫沒有這一本")
		return
	}
	if lb := ls.OriginBook(req.Source, d.ID, rbook); lb != nil && lb.ID != book.ID {
		writeError(w, http.StatusConflict, "這部線上漫畫已連結到這個系列的「"+lb.Title+"」")
		return
	}
	var local []localUnit
	for _, u := range book.Units {
		if u.Mode != library.ModeOnline {
			local = append(local, localUnit{u.ID, u.Title})
		}
	}
	var remote []source.Unit
	for _, b := range d.Books {
		if b.ID == rbook {
			remote = append(remote, b.Units...)
		}
	}
	units := matchChapters(local, remote)
	res := relinkResult{Matched: len(units), Local: len(local), Chapters: len(remote), Unmatched: []string{}}
	matched := map[string]bool{}
	for _, ref := range units {
		matched[ref] = true
	}
	for _, l := range local {
		if !matched[l.ref] {
			res.Unmatched = append(res.Unmatched, l.title)
		}
	}
	res.Missing = len(remote) - len(units)
	if r.URL.Query().Get("dry") != "" {
		writeJSON(w, http.StatusOK, res)
		return
	}
	if _, err = s.lib.Link(ls.ID, book.ID, req.Source, d.ID, rbook, units); err == nil && req.Update != "" {
		_, err = s.lib.SetUpdateMode(ls.ID, book.ID, req.Update)
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.saveCatalog(req.Source, d.ID, d)
	s.moveIn(ls.ID, book.ID)
	if res.Series, err = s.lib.Series(ls.ID); err != nil {
		fail(w, err)
		return
	}
	// What is there now is the starting point of the automatic update.
	s.startFrom(req.Source, d, func(b source.Book) bool { return b.ID == rbook })
	info := s.updateInfo(res.Series.FindBook(book.ID))
	res.Info = &info
	writeJSON(w, http.StatusOK, res)
}

// unlink removes the online source of a book; its chapters stay.
func (s *Server) unlink(w http.ResponseWriter, r *http.Request) {
	if ls, err := s.lib.Series(r.PathValue("sid")); err == nil {
		s.moveOut(ls, r.PathValue("bid"))
	}
	ls, err := s.lib.Unlink(r.PathValue("sid"), r.PathValue("bid"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ls)
}
