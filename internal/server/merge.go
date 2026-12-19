package server

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/kinabcd/lorek/internal/library"
)

// mergeRequest is the body of POST /api/series/{sid}/merge.
type mergeRequest struct {
	From []string `json:"from"`
	// Dry only tells what the merge would do.
	Dry bool `json:"dry"`
}

type mergeResponse struct {
	Series *library.Series    `json:"series"`
	Plan   *library.MergePlan `json:"plan"`
}

// mergeSeries moves the books of the series of the request into series
// {sid} (see library.MergeSeries). Series with downloads not finished are
// not merged: their jobs name the books they fill.
func (s *Server) mergeSeries(w http.ResponseWriter, r *http.Request) {
	var req mergeRequest
	if !decode(w, r, &req) {
		return
	}
	sid := r.PathValue("sid")
	if req.Dry {
		plan, err := s.lib.PlanMerge(sid, req.From)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, plan)
		return
	}
	// No job for these series is queued while they are merged.
	s.dl.mu.Lock()
	busy := ""
	for _, j := range s.dl.jobs {
		if (j.Local == sid || slices.Contains(req.From, j.Local)) && (j.State == "queued" || j.State == "running" || j.State == "waiting") {
			busy = j.Local
			break
		}
	}
	if busy != "" {
		s.dl.mu.Unlock()
		writeError(w, http.StatusConflict, fmt.Sprintf("「%s」還有下載中的章節，請等下載完成或取消後再合併", library.DecodeName(busy)))
		return
	}
	ls, plan, err := s.lib.MergeSeries(sid, req.From)
	s.dl.mu.Unlock()
	if err != nil {
		fail(w, err)
		return
	}
	s.hist.merged(s, ls, plan)
	writeJSON(w, http.StatusOK, mergeResponse{ls, plan})
}

// merged makes the history entries of the series merged into ls those of
// ls; the newest of them is kept.
func (h *history) merged(s *Server, ls *library.Series, plan *library.MergePlan) {
	moved := map[string]map[string]string{} // series -> book -> book in ls
	for _, b := range plan.Books {
		if moved[b.Series] == nil {
			moved[b.Series] = map[string]string{}
		}
		moved[b.Series][b.From] = b.To
	}
	h.change(s, func(list []historyEntry) []historyEntry {
		out := list[:0]
		seen := false
		for _, e := range list {
			books, ok := moved[e.Series]
			if !ok {
				out = append(out, e)
				continue
			}
			if seen {
				continue // newest first: an older entry of ls
			}
			seen = true
			bid := books[e.Book]
			if bid == "" {
				bid = e.Book
			}
			out = append(out, localEntry(ls, bid, e.Unit, e.Page, e.Position, e.UpdatedAt))
		}
		return out
	})
}

func (s *Server) mergeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/series/{sid}/merge", s.mergeSeries)
}
