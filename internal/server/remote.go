package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/fsutil"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/internal/pluginhost"
	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// Online sources (spec §8): browsing, reading with progress kept under
// <data>/online/<source>/<series>.json, and downloading into contents.

// keepPassword stands for a stored password in GET /api/config, so the
// password itself never reaches the browser. PUT keeps the stored one when
// it sees this value.
const keepPassword = "••••••"

// detailTTL is how long a series detail is reused by the chapter endpoints.
const detailTTL = 5 * time.Minute

type remote struct {
	cfg config.Source
	src source.Online
}

type cachedDetail struct {
	d  *source.SeriesDetail
	at time.Time
}

type remotes struct {
	mu      sync.Mutex
	m       map[string]*remote
	details map[string]cachedDetail // by "source/series"
	stateMu sync.Mutex
}

// newHosts prepares the source plugins; none starts until used.
func newHosts(types map[string]config.SourceType, flaresolverr string) map[string]*pluginhost.Host {
	hosts := map[string]*pluginhost.Host{}
	for id, t := range types {
		hosts[id] = pluginhost.New(id, pluginhost.Config{
			Command: t.Command, Args: t.Args, Env: t.Env, Dir: t.Dir,
			Idle: time.Duration(t.Idle()) * time.Minute,
		})
	}
	setServices(hosts, flaresolverr)
	return hosts
}

// setServices gives the plugins what Lorek's settings offer to all sources.
func setServices(hosts map[string]*pluginhost.Host, flaresolverr string) {
	for _, h := range hosts {
		h.SetServices(plugin.Services{FlareSolverr: flaresolverr})
	}
}

// setRemotes rebuilds the online sources from the configuration. A source
// keeps its plugin instance, which opens again with new settings when they
// changed; removed sources are closed in their plugins.
func (s *Server) setRemotes(list []config.Source) {
	s.rem.mu.Lock()
	defer s.rem.mu.Unlock()
	old := s.rem.m
	s.rem.m = map[string]*remote{}
	for _, c := range list {
		h, ok := s.hosts[c.Type]
		if !ok {
			slog.Warn("online source: unknown type", "id", c.ID, "type", c.Type)
			continue
		}
		s.rem.m[c.ID] = &remote{c, h.Instance(c.ID, c.Name, c.Settings)}
	}
	for id, r := range old {
		if n, ok := s.rem.m[id]; !ok || n.cfg.Type != r.cfg.Type {
			if h, ok := s.hosts[r.cfg.Type]; ok {
				h.Remove(id)
			}
		}
	}
	if s.rem.details == nil {
		s.rem.details = map[string]cachedDetail{}
	}
}

func (s *Server) remote(id string) (*remote, bool) {
	s.rem.mu.Lock()
	defer s.rem.mu.Unlock()
	r, ok := s.rem.m[id]
	return r, ok
}

// detail returns the series detail, from the cache unless fresh is set.
func (s *Server) detail(ctx context.Context, rm *remote, sid string, fresh bool) (*source.SeriesDetail, error) {
	key := rm.cfg.ID + "/" + sid
	s.rem.mu.Lock()
	c, ok := s.rem.details[key]
	s.rem.mu.Unlock()
	if ok && !fresh && time.Since(c.at) < detailTTL {
		return c.d, nil
	}
	d, err := rm.src.Series(ctx, sid)
	if err != nil {
		return nil, err
	}
	s.rem.mu.Lock()
	for k, v := range s.rem.details {
		if time.Since(v.at) >= detailTTL {
			delete(s.rem.details, k)
		}
	}
	s.rem.details[key] = cachedDetail{d, time.Now()}
	s.rem.mu.Unlock()
	s.saveCatalog(rm.cfg.ID, sid, d)
	return d, nil
}

// remoteFail maps errors of online sources: failures on the other server
// are 502.
func remoteFail(w http.ResponseWriter, err error) {
	switch {
	case source.IsRemote(err):
		writeError(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, source.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		fail(w, err)
	}
}

// withRemote resolves {rid} for a handler.
func (s *Server) withRemote(h func(http.ResponseWriter, *http.Request, *remote)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rm, ok := s.remote(r.PathValue("rid"))
		if !ok {
			writeError(w, http.StatusNotFound, "unknown source")
			return
		}
		h(w, r, rm)
	}
}

func (s *Server) remoteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/remotes", s.listRemotes)
	mux.HandleFunc("GET /api/remote/{rid}/catalogs", s.withRemote(s.remoteCatalogs))
	mux.HandleFunc("GET /api/remote/{rid}/browse", s.withRemote(s.remoteBrowse))
	mux.HandleFunc("GET /api/remote/{rid}/links", s.remoteLinks)
	mux.HandleFunc("GET /api/remote/{rid}/series/{sid}", s.withRemote(s.remoteSeries))
	mux.HandleFunc("GET /api/remote/{rid}/series/{sid}/cover", s.withRemote(s.remoteCover))
	mux.HandleFunc("GET /api/remote/{rid}/series/{sid}/chapter/{uid}", s.withRemote(s.remoteChapter))
	mux.HandleFunc("GET /api/remote/{rid}/series/{sid}/chapter/{uid}/{page}", s.withRemote(s.remotePage))
	mux.HandleFunc("GET /api/remote/{rid}/series/{sid}/article/{uid}", s.withRemote(s.remoteArticle))
	mux.HandleFunc("GET /api/remote/{rid}/series/{sid}/asset/{bid}/{uid}/{path...}", s.withRemote(s.remoteAsset))
	mux.HandleFunc("PUT /api/remote/{rid}/series/{sid}/progress", s.withRemote(s.remoteProgress))
	mux.HandleFunc("PUT /api/remote/{rid}/series/{sid}/finished", s.withRemote(s.remoteFinished))
	mux.HandleFunc("PUT /api/remote/{rid}/series/{sid}/view", s.withRemote(s.remoteView))
	mux.HandleFunc("POST /api/remote/{rid}/series/{sid}/download", s.withRemote(s.startDownload))
	mux.HandleFunc("POST /api/remote/{rid}/series/{sid}/add", s.withRemote(s.addRemote))
	mux.HandleFunc("GET /api/downloads", s.listDownloads)
	mux.HandleFunc("DELETE /api/downloads/{id}", s.cancelDownload)
	mux.HandleFunc("POST /api/downloads/{id}/retry", s.retryNow)
}

type remoteInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Update is the default update mode of the series put on the bookshelf
	// from the source.
	Update library.UpdateMode `json:"update"`
}

func newRemoteInfo(c config.Source) remoteInfo {
	return remoteInfo{c.ID, c.Name, c.Type, library.UpdateModeOf(c.NoAutoUpdate, c.NoAutoDownload)}
}

func (s *Server) listRemotes(w http.ResponseWriter, r *http.Request) {
	out := []remoteInfo{}
	for _, c := range s.config().Sources {
		out = append(out, newRemoteInfo(c))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) remoteCatalogs(w http.ResponseWriter, r *http.Request, rm *remote) {
	cats, categories, err := rm.src.Catalogs(r.Context())
	if err != nil {
		remoteFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"catalogs": cats, "categories": categories})
}

type browseItem struct {
	source.Item
	// Local is the bookshelf series downloaded from this one, or "".
	Local string `json:"local"`
}

// localLinks maps remote series IDs of a source to local series IDs.
func (s *Server) localLinks(rid string) map[string]string {
	m := map[string]string{}
	for _, sum := range s.lib.List() {
		for _, o := range sum.Origins {
			if o.Source == rid {
				m[o.ID] = sum.ID
			}
		}
	}
	return m
}

// remoteLinks maps the remote series of a source that are on the bookshelf
// to their bookshelf series, so lists shown earlier can be brought up to
// date without asking the source again.
func (s *Server) remoteLinks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.localLinks(r.PathValue("rid")))
}

func (s *Server) remoteBrowse(w http.ResponseWriter, r *http.Request, rm *remote) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	items, more, err := rm.src.Browse(r.Context(), source.BrowseRequest{
		Mode:     source.BrowseMode(q.Get("mode")),
		Catalog:  q.Get("catalog"),
		Category: q.Get("category"),
		Query:    q.Get("q"),
		Page:     max(page, 1),
	})
	if err != nil {
		remoteFail(w, err)
		return
	}
	links := s.localLinks(rm.cfg.ID)
	out := make([]browseItem, len(items))
	for i, it := range items {
		out[i] = browseItem{it, links[it.ID]}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "hasMore": more})
}

// ---- reading state ----

// remoteState is what Lorek remembers about reading an online series.
type remoteState struct {
	Version   int                 `json:"version"`
	Name      string              `json:"name"`
	Book      string              `json:"book"`
	Unit      string              `json:"unit"`
	UnitTitle string              `json:"unitTitle"`
	Page      int                 `json:"page"`
	Position  float64             `json:"position"`
	UpdatedAt time.Time           `json:"updatedAt,omitzero"`
	Finished  map[string][]string `json:"finished"`
	ViewMode  string              `json:"viewMode,omitempty"`
	Direction string              `json:"direction,omitempty"`
	Kind      source.Kind         `json:"kind,omitempty"` // of the series, for the recent list
	// Books has the titles of its books by ID, as of the last check, when
	// it has several.
	Books map[string]string `json:"books,omitempty"`
	// Automatic update (spec §8.5): the chapters known at the last check.
	Known      []string  `json:"known,omitempty"`
	Checked    time.Time `json:"checked,omitzero"` // last successful check
	Tried      time.Time `json:"tried,omitzero"`   // last check, failed or not
	CheckError string    `json:"checkError,omitempty"`
}

// plainID is the form of a remote ID that names its files as it is.
var plainID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// idFile is the file name of the remote series or chapter ID id: id itself
// when it is plain, otherwise "~" and a hash of it, since a source may use
// any non-empty string; "" for "". Nothing reads an ID back from its name.
func idFile(id string) string {
	if plainID.MatchString(id) {
		return id
	}
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return "~" + hex.EncodeToString(sum[:16])
}

func (s *Server) statePath(rid, sid string) (string, bool) {
	name := idFile(sid)
	if name == "" {
		return "", false
	}
	return filepath.Join(s.dataDir, "online", rid, name+".json"), true
}

func (s *Server) readState(rid, sid string) remoteState {
	st := remoteState{Finished: map[string][]string{}}
	p, ok := s.statePath(rid, sid)
	if !ok {
		return st
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		slog.Warn("online state", "path", p, "err", err)
	}
	if st.Finished == nil {
		st.Finished = map[string][]string{}
	}
	return st
}

// updateState changes the state of a series under a lock.
func (s *Server) updateState(rid, sid string, change func(*remoteState)) (remoteState, error) {
	p, ok := s.statePath(rid, sid)
	if !ok {
		return remoteState{}, source.ErrNotFound
	}
	s.rem.stateMu.Lock()
	defer s.rem.stateMu.Unlock()
	st := s.readState(rid, sid)
	change(&st)
	st.Version = 1
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return st, err
	}
	return st, fsutil.WriteJSON(p, st)
}

// progressView is the Progress shape the readers use.
type progressView struct {
	Book      string              `json:"book"`
	Unit      string              `json:"unit"`
	Page      int                 `json:"page"`
	Position  float64             `json:"position"`
	UpdatedAt time.Time           `json:"updatedAt,omitzero"`
	Finished  map[string][]string `json:"finished"`
}

func (st remoteState) progress() *progressView {
	if st.Unit == "" && len(st.Finished) == 0 {
		return nil
	}
	return &progressView{st.Book, st.Unit, st.Page, st.Position, st.UpdatedAt, st.Finished}
}

func setFinished(st *remoteState, book, unit string, finished bool) {
	list := st.Finished[book]
	i := slices.Index(list, unit)
	switch {
	case finished && i < 0:
		st.Finished[book] = append(list, unit)
	case !finished && i >= 0:
		st.Finished[book] = slices.Delete(list, i, i+1)
		if len(st.Finished[book]) == 0 {
			delete(st.Finished, book)
		}
	}
}

// ---- series ----

type remoteChapterInfo struct {
	source.Unit
	Book     string `json:"book"`
	Finished bool   `json:"finished"`
	// Downloaded is the bookshelf unit of this chapter, as "book/unit".
	Downloaded string `json:"downloaded"`
}

type remoteBook struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Local is the book of the bookshelf series linked to it, if any.
	Local string `json:"local,omitempty"`
}

type remoteSeriesResponse struct {
	Source    remoteInfo          `json:"source"`
	ID        string              `json:"id"`
	Type      source.Kind         `json:"type"`
	Name      string              `json:"name"`
	Authors   []string            `json:"authors"`
	Tags      []string            `json:"tags"`
	Status    string              `json:"status"`
	Summary   string              `json:"summary"`
	URL       string              `json:"url"`
	Books     []remoteBook        `json:"books"`
	Chapters  []remoteChapterInfo `json:"chapters"`
	Progress  *progressView       `json:"progress"`
	ViewMode  string              `json:"viewMode"`
	Direction string              `json:"direction"`
	Local     string              `json:"local"`     // bookshelf series downloading from here
	LocalBook string              `json:"localBook"` // its book that the chapters go into
}

func (s *Server) remoteSeries(w http.ResponseWriter, r *http.Request, rm *remote) {
	sid := r.PathValue("sid")
	fresh := r.URL.Query().Get("refresh") != ""
	if fresh {
		if err := rm.src.Refresh(r.Context(), sid); err != nil {
			remoteFail(w, err)
			return
		}
	}
	d, err := s.detail(r.Context(), rm, sid, true)
	if err != nil {
		remoteFail(w, err)
		return
	}
	st := s.readState(rm.cfg.ID, sid)
	resp := remoteSeriesResponse{
		Source: newRemoteInfo(rm.cfg),
		ID:     d.ID, Type: d.Kind, Name: d.Name, Authors: d.Authors, Tags: d.Tags, Status: d.Status,
		Summary: d.Summary, URL: d.URL, Books: []remoteBook{}, Chapters: []remoteChapterInfo{},
		Progress: s.progressOf(rm.cfg.ID, d, st), ViewMode: st.ViewMode, Direction: st.Direction,
	}
	var local *library.Series
	if lid, bid := s.lib.FindOrigin(rm.cfg.ID, sid); lid != "" {
		if ls, err := s.lib.Series(lid); err == nil {
			local = ls
			resp.Local, resp.LocalBook = lid, bid
		}
	}
	for _, b := range d.Books {
		rb := remoteBook{ID: b.ID, Title: b.Title}
		if local != nil {
			if lb := local.OriginBook(rm.cfg.ID, sid, b.ID); lb != nil {
				rb.Local = lb.ID
			}
		}
		resp.Books = append(resp.Books, rb)
		for _, u := range b.Units {
			c := remoteChapterInfo{Unit: u, Book: b.ID}
			if resp.Progress != nil {
				c.Finished = slices.Contains(resp.Progress.Finished[b.ID], u.ID)
			}
			if local != nil {
				if lb := local.OriginBook(rm.cfg.ID, sid, b.ID); lb != nil {
					if lu, ok := local.OriginUnit(lb.ID, u.ID); ok {
						c.Downloaded = lb.ID + "/" + lu
					}
				}
			}
			resp.Chapters = append(resp.Chapters, c)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) remoteCover(w http.ResponseWriter, r *http.Request, rm *remote) {
	sid := r.PathValue("sid")
	s.serveImage(w, r, imageKey("cover", rm.cfg.ID, sid), func(ctx context.Context, f *imageFetch) ([]byte, string, error) {
		release, err := s.images.coverSlot(ctx, rm.cfg.ID)
		if err != nil {
			return nil, "", err
		}
		defer release()
		rc, ct, err := rm.src.Cover(ctx, sid)
		if err != nil {
			return nil, "", err
		}
		data, err := f.read(rc, maxImage)
		return data, ct, err
	})
}

// place is where a unit is in a series: its book, its title and the units
// before and after it, across books.
type place struct {
	book, title string
	prev, next  *library.UnitRef
}

// neighbors finds unit uid in d. Unit IDs are unique within a series.
func neighbors(d *source.SeriesDetail, uid string) (place, bool) {
	var all []library.UnitRef
	for _, b := range d.Books {
		for _, u := range b.Units {
			all = append(all, library.UnitRef{Book: b.ID, Unit: u.ID, Title: u.Title, BookTitle: b.Title})
		}
	}
	i := slices.IndexFunc(all, func(u library.UnitRef) bool { return u.Unit == uid })
	if i < 0 {
		return place{}, false
	}
	p := place{book: all[i].Book, title: all[i].Title}
	if i > 0 {
		p.prev = &all[i-1]
	}
	if i+1 < len(all) {
		p.next = &all[i+1]
	}
	return p, true
}

// locate finds unit uid of series sid, fetching the chapter list again when
// the cached one does not have it.
func (s *Server) locate(ctx context.Context, rm *remote, sid, uid string) (*source.SeriesDetail, place, error) {
	d, err := s.detail(ctx, rm, sid, false)
	if err != nil {
		return nil, place{}, err
	}
	if p, ok := neighbors(d, uid); ok {
		return d, p, nil
	}
	// The chapter list may have changed since it was cached.
	if d, err = s.detail(ctx, rm, sid, true); err != nil {
		return nil, place{}, err
	}
	if p, ok := neighbors(d, uid); ok {
		return d, p, nil
	}
	return nil, place{}, fmt.Errorf("%w: chapter %s", source.ErrNotFound, uid)
}

func (s *Server) remoteChapter(w http.ResponseWriter, r *http.Request, rm *remote) {
	sid, uid := r.PathValue("sid"), r.PathValue("uid")
	_, p, err := s.locate(r.Context(), rm, sid, uid)
	if err != nil {
		remoteFail(w, err)
		return
	}
	pages, err := rm.src.Pages(r.Context(), sid, p.book, uid)
	if err != nil {
		remoteFail(w, err)
		return
	}
	s.preparePages(s.readCacheDir(rm.cfg.ID, sid, uid), len(pages))
	writeJSON(w, http.StatusOK, chapterResponse{p.title, "remote", toPages(pages), p.prev, p.next})
}

type remoteArticleResponse struct {
	articleResponse
	Book string `json:"book"`
}

// remoteArticle is a unit of an online novel. Relative image paths in its
// markdown resolve to remoteAsset.
func (s *Server) remoteArticle(w http.ResponseWriter, r *http.Request, rm *remote) {
	sid, uid := r.PathValue("sid"), r.PathValue("uid")
	_, p, err := s.locate(r.Context(), rm, sid, uid)
	if err != nil {
		remoteFail(w, err)
		return
	}
	md, err := rm.src.Article(r.Context(), sid, p.book, uid)
	if err != nil {
		remoteFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, remoteArticleResponse{articleResponse{p.title, md, p.prev, p.next, ""}, p.book})
}

// remoteAsset is a file referred to by the markdown of a unit, such as an
// illustration, downloaded through the source and kept for a download of
// the unit.
func (s *Server) remoteAsset(w http.ResponseWriter, r *http.Request, rm *remote) {
	sid, uid, path := r.PathValue("sid"), r.PathValue("uid"), r.PathValue("path")
	dir := s.readCacheDir(rm.cfg.ID, sid, uid)
	if dir != "" {
		if kept, ext := s.cachedAsset(dir, path); ext == goneExt {
			writeError(w, http.StatusNotFound, "not found")
			return
		} else if kept != "" && serveKept(w, r, kept) {
			return
		}
	}
	bid := r.PathValue("bid")
	s.serveImage(w, r, imageKey("asset", rm.cfg.ID, sid, bid, uid, path), func(ctx context.Context, f *imageFetch) ([]byte, string, error) {
		rc, ct, err := rm.src.Asset(ctx, sid, bid, uid, path)
		if err != nil {
			return nil, "", err
		}
		data, err := f.read(rc, maxImage)
		if err == nil && dir != "" {
			s.keepAsset(dir, path, ct, data)
		}
		return data, ct, err
	})
}

func toPages(in []source.Page) []library.Page {
	out := make([]library.Page, len(in))
	for i, p := range in {
		out[i] = library.Page{Name: p.Name, W: p.W, H: p.H}
	}
	return out
}

func (s *Server) remotePage(w http.ResponseWriter, r *http.Request, rm *remote) {
	index, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.serveRemotePage(w, r, rm, r.PathValue("sid"), r.PathValue("uid"), index)
}

// serveRemotePage serves page index of chapter uid of remote series sid,
// keeping it for a later download.
func (s *Server) serveRemotePage(w http.ResponseWriter, r *http.Request, rm *remote, sid, uid string, index int) {
	dir := s.readCacheDir(rm.cfg.ID, sid, uid)
	if dir != "" {
		if kept := s.cachedPage(dir, index); kept != "" && serveKept(w, r, kept) {
			return
		}
	}
	s.serveImage(w, r, imageKey("page", rm.cfg.ID, sid, uid, strconv.Itoa(index)), func(ctx context.Context, f *imageFetch) ([]byte, string, error) {
		_, p, err := s.locate(ctx, rm, sid, uid)
		if err != nil {
			return nil, "", err
		}
		rc, ct, err := rm.src.OpenPage(ctx, sid, p.book, uid, index)
		if err != nil {
			return nil, "", err
		}
		data, err := f.read(rc, maxPage)
		if err == nil && dir != "" {
			s.keepPage(dir, index, ct, data)
		}
		return data, ct, err
	})
}

func (s *Server) remoteProgress(w http.ResponseWriter, r *http.Request, rm *remote) {
	var req library.ProgressUpdate
	if !decode(w, r, &req) {
		return
	}
	sid := r.PathValue("sid")
	// Names come from the cached detail, so the explore page can list
	// recent series without asking the source.
	var name, unitTitle string
	var kind source.Kind
	book := req.Book
	s.rem.mu.Lock()
	if c, ok := s.rem.details[rm.cfg.ID+"/"+sid]; ok {
		name, kind = c.d.Name, c.d.Kind
		if p, ok := neighbors(c.d, req.Unit); ok {
			unitTitle, book = p.title, p.book
		}
	}
	s.rem.mu.Unlock()
	if book == "" {
		book = source.OnlineBook
	}
	// A series on the bookshelf keeps its progress there.
	if ls, bid, uid, ok := s.linkedUnit(rm.cfg.ID, sid, book, req.Unit); ok {
		u := library.ProgressUpdate{Book: bid, Unit: uid, Page: req.Page, Position: req.Position, Finished: req.Finished}
		if ls, err := s.lib.SaveProgress(ls.ID, u); err == nil {
			s.hist.recordLocal(s, ls, u)
			writeJSON(w, http.StatusOK, s.viewProgress(rm.cfg.ID, sid))
			return
		}
	}
	st, err := s.updateState(rm.cfg.ID, sid, func(st *remoteState) {
		if name != "" {
			st.Name = name
		}
		if kind != "" {
			st.Kind = kind
		}
		if unitTitle != "" || st.Unit != req.Unit {
			st.UnitTitle = unitTitle
		}
		st.Book, st.Unit = book, req.Unit
		st.Page = max(req.Page, 0)
		st.Position = min(max(req.Position, 0), 1)
		st.UpdatedAt = time.Now().UTC().Truncate(time.Second)
		if req.Finished {
			setFinished(st, book, req.Unit, true)
		}
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.hist.record(s, historyEntry{Source: rm.cfg.ID, Remote: sid, Type: st.Kind, Name: st.Name, Book: st.Book, Unit: st.Unit,
		UnitTitle: st.UnitTitle, Page: st.Page, Position: st.Position, UpdatedAt: st.UpdatedAt})
	writeJSON(w, http.StatusOK, s.viewProgress(rm.cfg.ID, sid))
}

// viewProgress is the progress of remote series sid as the online reader
// sees it (see progressOf).
func (s *Server) viewProgress(rid, sid string) *progressView {
	st := s.readState(rid, sid)
	if d := s.keptDetail(rid, sid); d != nil {
		return s.progressOf(rid, d, st)
	}
	return st.progress()
}

func (s *Server) remoteFinished(w http.ResponseWriter, r *http.Request, rm *remote) {
	var req struct {
		Unit     string `json:"unit"`
		Finished bool   `json:"finished"`
	}
	if !decode(w, r, &req) {
		return
	}
	sid := r.PathValue("sid")
	_, p, err := s.locate(r.Context(), rm, sid, req.Unit)
	if err != nil {
		remoteFail(w, err)
		return
	}
	if ls, bid, uid, ok := s.linkedUnit(rm.cfg.ID, sid, p.book, req.Unit); ok {
		if _, err := s.lib.SetFinished(ls.ID, bid, uid, req.Finished); err == nil {
			writeJSON(w, http.StatusOK, s.viewProgress(rm.cfg.ID, sid))
			return
		}
	}
	if _, err := s.updateState(rm.cfg.ID, sid, func(st *remoteState) {
		setFinished(st, p.book, req.Unit, req.Finished)
	}); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.viewProgress(rm.cfg.ID, sid))
}

func (s *Server) remoteView(w http.ResponseWriter, r *http.Request, rm *remote) {
	var req struct {
		ViewMode  string `json:"viewMode"`
		Direction string `json:"direction"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !slices.Contains([]string{"", "single", "webtoon"}, req.ViewMode) || !slices.Contains([]string{"", "ltr", "rtl"}, req.Direction) {
		writeError(w, http.StatusBadRequest, "unknown viewMode or direction")
		return
	}
	_, err := s.updateState(rm.cfg.ID, r.PathValue("sid"), func(st *remoteState) {
		st.ViewMode, st.Direction = req.ViewMode, req.Direction
	})
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
