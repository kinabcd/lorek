package server

import (
	"net/http"
	"slices"

	"github.com/kinabcd/lorek/pkg/source"
)

// The chapters of the online series that the books of a bookshelf series
// are linked to, so the series page can list those not downloaded, to read
// online, download or hide.

type onlineChapter struct {
	source.Unit
	Finished bool `json:"finished"` // read online
	// Local is the unit of the book downloaded from the chapter, "" when
	// there is none.
	Local  string `json:"local,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

// onlineBook is the remote chapters of a linked book, in the order of the
// source.
type onlineBook struct {
	Book     string          `json:"book"`
	Chapters []onlineChapter `json:"chapters"`
	Error    string          `json:"error,omitempty"`
}

// getOnline lists the remote chapters of each linked book. The chapter list
// kept from the last fetch is used; the source is asked only when there is
// none.
func (s *Server) getOnline(w http.ResponseWriter, r *http.Request) {
	ls, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	type key struct{ source, id string }
	catalogs := map[key][]source.Book{}
	errs := map[key]string{}
	out := []onlineBook{}
	for i := range ls.Books {
		b := &ls.Books[i]
		o := b.Origin
		if o == nil {
			continue
		}
		k := key{o.Source, o.ID}
		cat, ok := catalogs[k]
		if !ok && errs[k] == "" {
			st := s.readState(o.Source, o.ID)
			cat = st.Catalog
			if cat == nil {
				if rm, ok := s.remote(o.Source); !ok {
					errs[k] = "線上來源「" + o.Source + "」已不在設定中"
				} else if d, err := s.detail(r, rm, o.ID, false); err != nil {
					errs[k] = err.Error()
				} else {
					cat = d.Books
				}
			}
			catalogs[k] = cat
		}
		if e := errs[k]; e != "" {
			out = append(out, onlineBook{Book: b.ID, Chapters: []onlineChapter{}, Error: e})
			continue
		}
		finished := s.readState(o.Source, o.ID).Finished
		ob := onlineBook{Book: b.ID, Chapters: []onlineChapter{}}
		for _, rb := range cat {
			if o.Book != "" && rb.ID != o.Book {
				continue
			}
			for _, u := range rb.Units {
				c := onlineChapter{Unit: u, Finished: slices.Contains(finished[rb.ID], u.ID), Hidden: o.IsHidden(u.ID)}
				if lu, ok := ls.OriginUnit(b.ID, u.ID); ok {
					c.Local = lu
				}
				ob.Chapters = append(ob.Chapters, c)
			}
		}
		out = append(out, ob)
	}
	writeJSON(w, http.StatusOK, out)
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

func (s *Server) onlineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/series/{sid}/online", s.getOnline)
	mux.HandleFunc("PUT /api/series/{sid}/books/{bid}/hidden", s.putHidden)
}
