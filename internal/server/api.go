package server

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

func (s *Server) routes(mux *http.ServeMux) {
	// bookshelf and series
	mux.HandleFunc("GET /api/series", s.listSeries)
	mux.HandleFunc("POST /api/series", s.createSeries)
	mux.HandleFunc("GET /api/series/{sid}", s.getSeries)
	mux.HandleFunc("PATCH /api/series/{sid}", s.renameSeries)
	mux.HandleFunc("DELETE /api/series/{sid}", s.deleteSeries)
	mux.HandleFunc("PUT /api/series/{sid}/meta", s.saveMeta)
	mux.HandleFunc("PUT /api/series/{sid}/order", s.saveOrder)
	mux.HandleFunc("GET /api/series/{sid}/cover", s.getCover)
	mux.HandleFunc("PUT /api/series/{sid}/cover", s.putCover)
	mux.HandleFunc("DELETE /api/series/{sid}/cover", s.deleteCover)
	mux.HandleFunc("GET /api/series/{sid}/progress", s.getProgress)
	mux.HandleFunc("PUT /api/series/{sid}/progress", s.putProgress)
	mux.HandleFunc("PUT /api/series/{sid}/finished", s.putFinished)
	mux.HandleFunc("GET /api/tags", s.listTags)
	mux.HandleFunc("GET /api/authors", s.listAuthors)
	mux.HandleFunc("POST /api/rescan", s.rescan)
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("PUT /api/config", s.putConfig)
	mux.HandleFunc("GET /api/sources", s.getSources)
	mux.HandleFunc("PUT /api/sources", s.putSources)
	mux.HandleFunc("POST /api/sources/test", s.testSource)
	mux.HandleFunc("POST /api/flaresolverr/test", s.testFlareSolverr)
	mux.HandleFunc("GET /api/source-types", s.listSourceTypes)
	mux.HandleFunc("POST /api/source-types/{type}/suggest", s.suggestSetting)
	mux.HandleFunc("POST /api/source-types/{type}/fields", s.settingFields)
	mux.HandleFunc("GET /api/events", s.events)

	// books
	mux.HandleFunc("POST /api/series/{sid}/books", s.createBook)
	mux.HandleFunc("PATCH /api/series/{sid}/books/{bid}", s.renameBook)
	mux.HandleFunc("DELETE /api/series/{sid}/books/{bid}", s.deleteBook)

	// novels
	mux.HandleFunc("GET /api/novel/{sid}/{bid}/{uid}", s.getArticle)
	mux.HandleFunc("POST /api/novel/{sid}/{bid}", s.createArticle)
	mux.HandleFunc("PUT /api/novel/{sid}/{bid}/{uid}", s.saveArticle)
	mux.HandleFunc("PATCH /api/novel/{sid}/{bid}/{uid}", s.moveUnit(library.KindNovel))
	mux.HandleFunc("DELETE /api/novel/{sid}/{bid}/{uid}", s.deleteUnit(library.KindNovel))
	mux.HandleFunc("GET /api/novel/{sid}/{bid}/asset/{path...}", s.getAsset)
	mux.HandleFunc("POST /api/novel/{sid}/{bid}/asset", s.postAsset)

	// comics
	mux.HandleFunc("GET /api/comic/{sid}/{bid}/{uid}", s.getChapter)
	mux.HandleFunc("GET /api/comic/{sid}/{bid}/{uid}/{page}", s.getPage)
	mux.HandleFunc("POST /api/comic/{sid}/{bid}", s.createChapter)
	mux.HandleFunc("PUT /api/comic/{sid}/{bid}/{uid}/pages", s.editPages)
	mux.HandleFunc("PATCH /api/comic/{sid}/{bid}/{uid}", s.moveUnit(library.KindComic))
	mux.HandleFunc("DELETE /api/comic/{sid}/{bid}/{uid}", s.deleteUnit(library.KindComic))
}

func ids(r *http.Request) (sid, bid, uid string) {
	return r.PathValue("sid"), r.PathValue("bid"), r.PathValue("uid")
}

// decode reads a JSON body of at most 1 MiB.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) maxUpload() int64 {
	return int64(s.config().MaxUploadMB) << 20
}

// ---- bookshelf ----

func (s *Server) listSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	typ, tag, author, status := q.Get("type"), q.Get("tag"), q.Get("author"), q.Get("status")
	text := strings.ToLower(strings.TrimSpace(q.Get("q")))
	out := []library.Summary{}
	for _, sum := range s.lib.List() {
		switch {
		case typ != "" && string(sum.Type) != typ && !(sum.Type == library.KindMixed && (typ == "novel" || typ == "comic")),
			status != "" && sum.Status != status,
			tag != "" && !slices.Contains(sum.Tags, tag),
			author != "" && !slices.Contains(sum.Authors, author),
			text != "" && !matchText(sum, text):
			continue
		}
		out = append(out, sum)
	}
	switch q.Get("sort") {
	case "updated":
		slices.SortStableFunc(out, func(a, b library.Summary) int { return b.ModTime.Compare(a.ModTime) })
	case "read":
		slices.SortStableFunc(out, func(a, b library.Summary) int { return readAt(b).Compare(readAt(a)) })
	}
	writeJSON(w, http.StatusOK, out)
}

func readAt(s library.Summary) time.Time {
	if s.Progress == nil {
		return time.Time{}
	}
	return s.Progress.UpdatedAt
}

func matchText(sum library.Summary, text string) bool {
	if strings.Contains(strings.ToLower(sum.Name), text) || strings.Contains(strings.ToLower(library.DecodeName(sum.ID)), text) {
		return true
	}
	for _, a := range sum.Authors {
		if strings.Contains(strings.ToLower(a), text) {
			return true
		}
	}
	return false
}

type countItem struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *Server) listTags(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.count(func(sum library.Summary) []string { return sum.Tags }))
}

func (s *Server) listAuthors(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.count(func(sum library.Summary) []string { return sum.Authors }))
}

// count tallies values over all series, most used first.
func (s *Server) count(values func(library.Summary) []string) []countItem {
	counts := map[string]int{}
	for _, sum := range s.lib.List() {
		for _, v := range values(sum) {
			counts[v]++
		}
	}
	out := make([]countItem, 0, len(counts))
	for name, n := range counts {
		out = append(out, countItem{name, n})
	}
	slices.SortFunc(out, func(a, b countItem) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return library.NaturalCompare(a.Name, b.Name)
	})
	return out
}

func (s *Server) rescan(w http.ResponseWriter, r *http.Request) {
	s.lib.Rescan()
	writeJSON(w, http.StatusOK, s.lib.List())
}

type configResponse struct {
	config.Config
	DataDir string `json:"dataDir"`
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, configResponse{s.maskConfig(s.config()), s.dataDir})
}

func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	c := config.Default()
	// A body without "sources" keeps the stored list; the explore page edits
	// it through /api/sources.
	c.Sources = nil
	if !decode(w, r, &c) {
		return
	}
	c.Version = config.Version
	if c.Sources == nil {
		c.Sources = s.config().Sources
	}
	if s.saveConfig(r.Context(), w, c) {
		writeJSON(w, http.StatusOK, configResponse{s.maskConfig(s.config()), s.dataDir})
	}
}

// ---- series ----

type createSeriesRequest struct {
	Folder string       `json:"folder"`
	Type   library.Kind `json:"type"`
	library.EditableMeta
}

func (s *Server) createSeries(w http.ResponseWriter, r *http.Request) {
	var req createSeriesRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Folder == "" {
		req.Folder = req.Name
	}
	ser, err := s.lib.CreateSeries(req.Folder, req.Type, req.EditableMeta)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ser)
}

func (s *Server) getSeries(w http.ResponseWriter, r *http.Request) {
	ser, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ser)
}

func (s *Server) renameSeries(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Folder string `json:"folder"`
	}
	if !decode(w, r, &req) {
		return
	}
	ser, err := s.lib.RenameSeries(r.PathValue("sid"), req.Folder)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ser)
}

// deleteSeries deletes a series; the progress of its books linked to online
// sources goes back there.
func (s *Server) deleteSeries(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	if ls, err := s.lib.Series(sid); err == nil {
		for _, b := range ls.Books {
			s.moveOut(ls, b.ID)
		}
	}
	if err := s.lib.DeleteSeries(sid); err != nil {
		fail(w, err)
		return
	}
	s.hist.forget(s, sid)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) saveMeta(w http.ResponseWriter, r *http.Request) {
	var req library.EditableMeta
	if !decode(w, r, &req) {
		return
	}
	s.respondSeries(w)(s.lib.SaveMeta(r.PathValue("sid"), req))
}

func (s *Server) saveOrder(w http.ResponseWriter, r *http.Request) {
	var req library.Order
	if !decode(w, r, &req) {
		return
	}
	s.respondSeries(w)(s.lib.SaveOrder(r.PathValue("sid"), req))
}

// respondSeries writes a series or the error from a library call.
func (s *Server) respondSeries(w http.ResponseWriter) func(*library.Series, error) {
	return func(ser *library.Series, err error) {
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, ser)
	}
}

func (s *Server) getCover(w http.ResponseWriter, r *http.Request) {
	pf, err := s.lib.OpenCover(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	defer pf.Close()
	serveFile(w, r, pf)
}

func (s *Server) putCover(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, s.maxUpload())
	s.respondSeries(w)(s.lib.SetCover(r.PathValue("sid"), r.Header.Get("Content-Type"), body))
}

func (s *Server) deleteCover(w http.ResponseWriter, r *http.Request) {
	s.respondSeries(w)(s.lib.DeleteCover(r.PathValue("sid")))
}

func (s *Server) getProgress(w http.ResponseWriter, r *http.Request) {
	ser, err := s.lib.Series(r.PathValue("sid"))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ser.Progress)
}

func (s *Server) putProgress(w http.ResponseWriter, r *http.Request) {
	var req library.ProgressUpdate
	if !decode(w, r, &req) {
		return
	}
	ser, err := s.lib.SaveProgress(r.PathValue("sid"), req)
	if err != nil {
		fail(w, err)
		return
	}
	s.hist.recordLocal(s, ser, req)
	writeJSON(w, http.StatusOK, ser.Progress)
}

func (s *Server) putFinished(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Book string `json:"book"`
		// Unit and Units are left out to mark the whole book.
		Unit     string   `json:"unit"`
		Units    []string `json:"units"`
		Finished bool     `json:"finished"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Units) > 0 {
		s.respondSeries(w)(s.lib.SetUnitsFinished(r.PathValue("sid"), req.Book, req.Units, req.Finished))
		return
	}
	if req.Unit == "" {
		s.respondSeries(w)(s.lib.SetBookFinished(r.PathValue("sid"), req.Book, req.Finished))
		return
	}
	s.respondSeries(w)(s.lib.SetFinished(r.PathValue("sid"), req.Book, req.Unit, req.Finished))
}

// ---- books ----

type nameRequest struct {
	Name string `json:"name"`
}

func (s *Server) createBook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		// Type is that of the series when left out.
		Type library.Kind `json:"type"`
		// Link makes the book follow one book of an online series; its type
		// is then that of the online series, and Name may be left out.
		Link *remoteRef `json:"link,omitempty"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Link != nil {
		s.linkNewBook(w, r, r.PathValue("sid"), strings.TrimSpace(req.Name), *req.Link)
		return
	}
	s.respondSeries(w)(s.lib.CreateBook(r.PathValue("sid"), req.Name, req.Type))
}

func (s *Server) renameBook(w http.ResponseWriter, r *http.Request) {
	var req nameRequest
	if !decode(w, r, &req) {
		return
	}
	s.respondSeries(w)(s.lib.RenameBook(r.PathValue("sid"), r.PathValue("bid"), req.Name))
}

func (s *Server) deleteBook(w http.ResponseWriter, r *http.Request) {
	s.respondSeries(w)(s.lib.DeleteBook(r.PathValue("sid"), r.PathValue("bid")))
}

// ---- units ----

type unitResponse struct {
	Series *library.Series `json:"series"`
	Unit   string          `json:"unit"`
}

type moveRequest struct {
	Title string `json:"title"`
	Book  string `json:"book"`
}

func (s *Server) moveUnit(kind library.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req moveRequest
		if !decode(w, r, &req) {
			return
		}
		sid, bid, uid := ids(r)
		ser, nid, err := s.lib.MoveUnit(sid, bid, uid, req.Book, req.Title, kind)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, unitResponse{ser, nid})
	}
}

// deleteUnit deletes a unit; with ?hide=1 the remote chapters it was
// downloaded from are hidden, so that they are not offered again.
func (s *Server) deleteUnit(kind library.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sid, bid, uid := ids(r)
		var chapters []library.ChapterRef
		if r.URL.Query().Get("hide") != "" {
			if ls, err := s.lib.Series(sid); err == nil {
				chapters = ls.OriginChapters(bid, uid)
			}
		}
		ls, err := s.lib.DeleteUnit(sid, bid, uid, kind)
		for _, c := range chapters {
			if err == nil {
				ls, err = s.lib.SetHidden(sid, c.Book, []string{c.Chapter}, true)
			}
		}
		s.respondSeries(w)(ls, err)
	}
}

// ---- novels ----

type articleResponse struct {
	Title    string           `json:"title"`
	Markdown string           `json:"markdown"`
	Prev     *library.UnitRef `json:"prev"`
	Next     *library.UnitRef `json:"next"`
	// Base is where the relative image paths of an online unit resolve.
	Base string `json:"base,omitempty"`
}

func (s *Server) getArticle(w http.ResponseWriter, r *http.Request) {
	sid, bid, uid := ids(r)
	ser, err := s.lib.Series(sid)
	if err != nil {
		fail(w, err)
		return
	}
	if ser.FindBook(bid) != nil && ser.BookType(bid) != library.KindNovel {
		fail(w, library.ErrWrongKind)
		return
	}
	if t, online, err := s.onlineUnit(ser, bid, uid); online {
		if err == nil {
			err = s.onlineArticle(w, r, ser, bid, uid, t)
		}
		if err != nil {
			onlineFail(w, err)
		}
		return
	}
	// the content goes through the Source interface; the ETag for If-Match
	// comes from the library
	a, err := s.lib.Article(sid, bid, uid)
	if err != nil {
		fail(w, err)
		return
	}
	md, err := s.src.Article(r.Context(), sid, bid, uid)
	if err != nil {
		fail(w, err)
		return
	}
	prev, next := ser.Neighbors(bid, uid)
	w.Header().Set("ETag", a.ETag)
	writeJSON(w, http.StatusOK, articleResponse{a.Title, md, prev, next, ""})
}

func (s *Server) createArticle(w http.ResponseWriter, r *http.Request) {
	sid, bid, _ := ids(r)
	if isMultipart(r) {
		files, cleanup, err := s.uploads(w, r, "files")
		if err != nil {
			fail(w, err)
			return
		}
		defer cleanup()
		s.respondSeries(w)(s.lib.ImportArticles(sid, bid, files))
		return
	}
	var req struct {
		Title    string `json:"title"`
		Markdown string `json:"markdown"`
	}
	if !decode(w, r, &req) {
		return
	}
	ser, uid, err := s.lib.CreateArticle(sid, bid, req.Title, req.Markdown)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, unitResponse{ser, uid})
}

func (s *Server) saveArticle(w http.ResponseWriter, r *http.Request) {
	sid, bid, uid := ids(r)
	ifMatch := r.Header.Get("If-Match")
	if ifMatch == "" {
		writeError(w, http.StatusPreconditionRequired, "If-Match is required")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.maxUpload()))
	if err != nil {
		fail(w, err)
		return
	}
	a, err := s.lib.SaveArticle(sid, bid, uid, string(data), ifMatch)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("ETag", a.ETag)
	writeJSON(w, http.StatusOK, map[string]string{"etag": a.ETag})
}

func (s *Server) getAsset(w http.ResponseWriter, r *http.Request) {
	sid, bid, _ := ids(r)
	pf, err := s.lib.OpenAsset(sid, bid, r.PathValue("path"))
	if err != nil {
		fail(w, err)
		return
	}
	defer pf.Close()
	serveFile(w, r, pf)
}

func (s *Server) postAsset(w http.ResponseWriter, r *http.Request) {
	sid, bid, _ := ids(r)
	files, cleanup, err := s.uploads(w, r, "file")
	if err != nil {
		fail(w, err)
		return
	}
	defer cleanup()
	if len(files) != 1 {
		writeError(w, http.StatusBadRequest, "exactly one file is required")
		return
	}
	rel, err := s.lib.UploadAsset(sid, bid, files[0])
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": rel})
}

// ---- comics ----

type chapterResponse struct {
	Title string           `json:"title"`
	Mode  string           `json:"mode"`
	Pages []library.Page   `json:"pages"`
	Prev  *library.UnitRef `json:"prev"`
	Next  *library.UnitRef `json:"next"`
}

func (s *Server) getChapter(w http.ResponseWriter, r *http.Request) {
	sid, bid, uid := ids(r)
	ser, err := s.lib.Series(sid)
	if err != nil {
		fail(w, err)
		return
	}
	if ser.FindBook(bid) != nil && ser.BookType(bid) != library.KindComic {
		fail(w, library.ErrWrongKind)
		return
	}
	if t, online, err := s.onlineUnit(ser, bid, uid); online {
		if err == nil {
			err = s.onlineChapter(w, r, ser, bid, uid, t)
		}
		if err != nil {
			onlineFail(w, err)
		}
		return
	}
	c, err := s.lib.Chapter(sid, bid, uid)
	if err != nil {
		fail(w, err)
		return
	}
	prev, next := ser.Neighbors(bid, uid)
	w.Header().Set("ETag", c.ETag)
	writeJSON(w, http.StatusOK, chapterResponse{library.UnitTitle(uid), c.Mode, c.Pages, prev, next})
}

func (s *Server) getPage(w http.ResponseWriter, r *http.Request) {
	sid, bid, uid := ids(r)
	index, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, ok := library.OnlineChapter(uid); ok {
		ser, err := s.lib.Series(sid)
		if err != nil {
			fail(w, err)
			return
		}
		t, _, err := s.onlineUnit(ser, bid, uid)
		if err != nil {
			onlineFail(w, err)
			return
		}
		s.serveRemotePage(w, r, t.rm, t.series, t.chapter, index)
		return
	}
	pf, err := s.lib.OpenPage(sid, bid, uid, index)
	if err != nil {
		fail(w, err)
		return
	}
	defer pf.Close()
	serveFile(w, r, pf)
}

func (s *Server) createChapter(w http.ResponseWriter, r *http.Request) {
	sid, bid, _ := ids(r)
	files, cleanup, err := s.uploads(w, r, "files")
	if err != nil {
		fail(w, err)
		return
	}
	defer cleanup()
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		s.respondSeries(w)(s.lib.AddCBZ(sid, bid, files))
		return
	}
	ser, uid, err := s.lib.AddImageChapter(sid, bid, title, files)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, unitResponse{ser, uid})
}

func (s *Server) editPages(w http.ResponseWriter, r *http.Request) {
	sid, bid, uid := ids(r)
	ifMatch := r.Header.Get("If-Match")
	if ifMatch == "" {
		writeError(w, http.StatusPreconditionRequired, "If-Match is required")
		return
	}
	_, cleanup, err := s.parseMultipart(w, r)
	if err != nil {
		fail(w, err)
		return
	}
	defer cleanup()
	var plan []library.PlanItem
	if err := json.Unmarshal([]byte(r.FormValue("plan")), &plan); err != nil {
		writeError(w, http.StatusBadRequest, "invalid plan: "+err.Error())
		return
	}
	uploads := map[string]library.Upload{}
	var opened []io.Closer
	defer func() {
		for _, c := range opened {
			c.Close()
		}
	}()
	for field, headers := range r.MultipartForm.File {
		if len(headers) != 1 {
			continue
		}
		f, err := headers[0].Open()
		if err != nil {
			fail(w, err)
			return
		}
		opened = append(opened, f)
		uploads[field] = library.Upload{Name: headers[0].Filename, R: f}
	}
	c, err := s.lib.EditPages(sid, bid, uid, ifMatch, plan, uploads)
	if err != nil {
		fail(w, err)
		return
	}
	ser, err := s.lib.Series(sid)
	if err != nil {
		fail(w, err)
		return
	}
	prev, next := ser.Neighbors(bid, uid)
	w.Header().Set("ETag", c.ETag)
	writeJSON(w, http.StatusOK, chapterResponse{library.UnitTitle(uid), c.Mode, c.Pages, prev, next})
}

// ---- uploads and files ----

func isMultipart(r *http.Request) bool {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return mt == "multipart/form-data"
}

// parseMultipart parses a multipart body limited to maxUploadMB. Large
// files are spooled to the system temp directory by net/http.
func (s *Server) parseMultipart(w http.ResponseWriter, r *http.Request) (bool, func(), error) {
	if !isMultipart(r) {
		return false, nil, fmt.Errorf("%w: multipart/form-data expected", library.ErrInvalid)
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload())
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return false, nil, err
	}
	return true, func() { r.MultipartForm.RemoveAll() }, nil
}

// uploads returns the files of a multipart field in upload order.
func (s *Server) uploads(w http.ResponseWriter, r *http.Request, field string) ([]library.Upload, func(), error) {
	_, cleanup, err := s.parseMultipart(w, r)
	if err != nil {
		return nil, nil, err
	}
	var files []library.Upload
	var opened []io.Closer
	done := func() {
		for _, c := range opened {
			c.Close()
		}
		cleanup()
	}
	for _, h := range r.MultipartForm.File[field] {
		f, err := h.Open()
		if err != nil {
			done()
			return nil, nil, err
		}
		opened = append(opened, f)
		files = append(files, library.Upload{Name: h.Filename, R: f})
	}
	if len(files) == 0 {
		done()
		return nil, nil, fmt.Errorf("%w: no files in %q", library.ErrInvalid, field)
	}
	return files, done, nil
}

// serveFile serves an image with an ETag and a revalidated cache.
func serveFile(w http.ResponseWriter, r *http.Request, pf *library.PageFile) {
	h := w.Header()
	h.Set("Content-Type", pf.ContentType)
	h.Set("ETag", pf.ETag)
	h.Set("Cache-Control", "private, max-age=86400, must-revalidate")
	if seeker := pf.Seeker(); seeker != nil {
		http.ServeContent(w, r, pf.Name, pf.ModTime, seeker)
		return
	}
	if match := r.Header.Get("If-None-Match"); match != "" && match == pf.ETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(pf.Size, 10))
	io.Copy(w, pf)
}
