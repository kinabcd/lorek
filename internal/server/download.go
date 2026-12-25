package server

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kinabcd/lorek/internal/fsutil"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

// Downloads copy chapters of an online series into the bookshelf (spec
// §8.4): comic chapters as cbz files, novel chapters as markdown with their
// images. Jobs run one at a time, in order; a job fills one bookshelf book.

const keepJobs = 30

type Job struct {
	ID      string `json:"id"`
	Source  string `json:"source"`
	Series  string `json:"series"` // remote series ID
	Local   string `json:"local"`  // bookshelf series ID
	Name    string `json:"name"`
	State   string `json:"state"` // queued, running, waiting, done, failed, cancelled
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Failed  int    `json:"failed"`
	Current string `json:"current"` // chapter being downloaded, with page count
	Error   string `json:"error,omitempty"`
	Auto    bool   `json:"auto,omitempty"` // queued by the automatic update
	// Kind is that of the remote series; "" in jobs saved by older versions.
	Kind    source.Kind `json:"kind,omitempty"`
	Created time.Time   `json:"created"`
	// A job whose chapters failed waits until RetryAt, then goes to the end
	// of the queue again with only those chapters.
	Attempts int       `json:"attempts,omitempty"` // retries so far
	RetryAt  time.Time `json:"retryAt,omitzero"`

	src      source.Online
	book     string   // bookshelf book; for a novel "" until its first chapter is in
	rbook    string   // remote book; "" for source.OnlineBook
	btitle   string   // title of the remote book, for the bookshelf book made for it
	catalog  []string // chapter IDs of the remote book in the order of the source
	chapters []source.Unit
	cancel   context.CancelFunc
	ctx      context.Context
	timer    *time.Timer // pending retry
	unhold   func()      // ends the hold on src while the job is unfinished
}

// holder is a source that can stay open longer than its idle time, such
// as a plugin instance (pluginhost.Instance.Hold).
type holder interface{ Hold() (release func()) }

// holdSource keeps the source of a job that waits to try again open, so
// that what its plugin keeps in memory, such as the pages of a chapter it
// read part of, is still there for the retry. Callers hold s.dl.mu.
func (j *Job) holdSource() {
	if h, ok := j.src.(holder); ok && j.unhold == nil {
		j.unhold = h.Hold()
	}
}

// releaseSource ends holdSource. Callers hold s.dl.mu.
func (j *Job) releaseSource() {
	if j.unhold != nil {
		j.unhold()
		j.unhold = nil
	}
}

type downloads struct {
	ctx    context.Context // the server's; stops retries on Close
	saveMu sync.Mutex      // serializes saveJobs
	mu     sync.Mutex
	jobs   []*Job
	queue  chan *Job
	wg     sync.WaitGroup
}

func (s *Server) startWorker(ctx context.Context) {
	s.dl.ctx = ctx
	s.dl.queue = make(chan *Job, 256)
	s.loadJobs()
	s.cleanCache()
	s.dl.wg.Add(1)
	go func() {
		defer s.dl.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case j := <-s.dl.queue:
				s.runJob(j)
			}
		}
	}()
}

// snapshot copies a job for JSON output.
func (s *Server) snapshot(j *Job) Job {
	s.dl.mu.Lock()
	defer s.dl.mu.Unlock()
	c := *j
	c.chapters, c.src, c.cancel, c.ctx, c.timer, c.unhold = nil, nil, nil, nil, nil, nil
	return c
}

func (s *Server) updateJob(j *Job, change func(*Job)) {
	s.dl.mu.Lock()
	before := [...]any{j.State, j.Done, j.Failed, j.Attempts, len(j.chapters)}
	change(j)
	after := [...]any{j.State, j.Done, j.Failed, j.Attempts, len(j.chapters)}
	s.dl.mu.Unlock()
	snap := s.snapshot(j)
	s.hub.publish("download", snap)
	// Page progress is not saved; the rest is.
	if before != after {
		s.saveJobs()
	}
}

func (s *Server) listDownloads(w http.ResponseWriter, r *http.Request) {
	s.dl.mu.Lock()
	jobs := slices.Clone(s.dl.jobs)
	s.dl.mu.Unlock()
	out := make([]Job, len(jobs))
	for i, j := range jobs {
		out[i] = s.snapshot(j)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) cancelDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.dl.mu.Lock()
	i := slices.IndexFunc(s.dl.jobs, func(j *Job) bool { return j.ID == id })
	var j *Job
	if i >= 0 {
		j = s.dl.jobs[i]
	}
	s.dl.mu.Unlock()
	if j == nil {
		writeError(w, http.StatusNotFound, "no such download")
		return
	}
	j.cancel()
	s.updateJob(j, func(j *Job) {
		// Queued and running jobs stop in the worker.
		if j.State == "waiting" {
			j.State, j.RetryAt = "cancelled", time.Time{}
			if j.timer != nil {
				j.timer.Stop()
			}
			j.releaseSource()
		}
	})
	s.dl.mu.Lock()
	state, chapters := j.State, j.chapters
	s.dl.mu.Unlock()
	if state == "cancelled" {
		s.dropPartial(j.Source, j.Series, chapters)
	}
	w.WriteHeader(http.StatusNoContent)
}

// retryNow queues a waiting job without waiting for its time.
func (s *Server) retryNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.dl.mu.Lock()
	i := slices.IndexFunc(s.dl.jobs, func(j *Job) bool { return j.ID == id })
	var j *Job
	if i >= 0 {
		j = s.dl.jobs[i]
	}
	s.dl.mu.Unlock()
	if j == nil {
		writeError(w, http.StatusNotFound, "no such download")
		return
	}
	if !s.requeue(j) {
		writeError(w, http.StatusConflict, "這個下載沒有在等待重試")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// retryBase is the wait before the first retry; it doubles up to retryMax.
var (
	retryBase = 5 * time.Minute
	retryMax  = time.Hour
)

func retryDelay(attempt int) time.Duration {
	d := retryBase
	for range attempt - 1 {
		d *= 2
		if d >= retryMax {
			return retryMax
		}
	}
	return d
}

// requeue puts a waiting job at the end of the queue. It reports false when
// the job is not waiting.
func (s *Server) requeue(j *Job) bool {
	s.dl.mu.Lock()
	if j.State != "waiting" || j.ctx.Err() != nil || s.dl.ctx.Err() != nil {
		s.dl.mu.Unlock()
		return false
	}
	if j.timer != nil {
		j.timer.Stop()
		j.timer = nil
	}
	select {
	case s.dl.queue <- j:
		j.State, j.RetryAt = "queued", time.Time{}
	default:
		// The queue is full; try again a little later.
		j.RetryAt = time.Now().Add(time.Minute).UTC()
		j.timer = time.AfterFunc(time.Minute, func() { s.requeue(j) })
	}
	s.dl.mu.Unlock()
	s.hub.publish("download", s.snapshot(j))
	s.saveJobs()
	return true
}

// permanent reports errors that a retry will not fix.
func permanent(err error) bool {
	return errors.Is(err, errNoBook) || errors.Is(err, library.ErrNotFound) || errors.Is(err, library.ErrWrongKind) ||
		errors.Is(err, source.ErrNotFound) || errors.Is(err, source.ErrWrongKind)
}

type downloadRequest struct {
	Chapters []string `json:"chapters"`
	// All asks for every chapter of the series, in place of Chapters.
	All bool `json:"all,omitempty"`
	// The first download creates a bookshelf series named Folder, with the
	// update mode Update, or that of the source by default.
	Folder string             `json:"folder,omitempty"`
	Update library.UpdateMode `json:"update,omitempty"`
}

// updateMode is the update mode of what is put on the bookshelf from rm: as
// asked, or else the default of the source.
func updateMode(rm *remote, asked library.UpdateMode) library.UpdateMode {
	if asked != "" {
		return asked
	}
	return library.UpdateModeOf(rm.cfg.NoAutoUpdate, rm.cfg.NoAutoDownload)
}

// validUpdate answers a request asking for an unknown update mode; "" asks
// for none.
func validUpdate(w http.ResponseWriter, m library.UpdateMode) bool {
	if m == "" || m.Valid() {
		return true
	}
	writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown update mode %q", m))
	return false
}

// startDownload queues the chapters of a remote series. The first download
// creates the bookshelf series, with the metadata and cover of the source.
func (s *Server) startDownload(w http.ResponseWriter, r *http.Request, rm *remote) {
	var req downloadRequest
	if !decode(w, r, &req) || !validUpdate(w, req.Update) {
		return
	}
	sid := r.PathValue("sid")
	d, err := s.detail(r.Context(), rm, sid, true)
	if err == nil {
		err = downloadable(d)
	}
	if err != nil {
		remoteFail(w, err)
		return
	}
	local, _ := s.lib.FindOrigin(rm.cfg.ID, sid)
	var ls *library.Series
	switch {
	case local != "":
		ls, err = s.lib.Series(local)
	default:
		ls, err = s.createLocal(r.Context(), rm, d, req.Folder, updateMode(rm, req.Update))
	}
	if err != nil {
		remoteFail(w, err)
		return
	}
	want := map[string]bool{}
	for _, c := range req.Chapters {
		want[c] = true
	}
	type batch struct {
		book     source.Book
		chapters []source.Unit
	}
	var batches []batch
	for _, b := range d.Books {
		lb := ls.OriginBook(rm.cfg.ID, sid, b.ID)
		var chapters []source.Unit
		for _, u := range b.Units {
			if !req.All && !want[u.ID] {
				continue
			}
			if lb != nil {
				if _, done := ls.OriginUnit(lb.ID, u.ID); done {
					continue
				}
				// Hidden chapters are downloaded only when picked.
				if req.All && lb.Origin.IsHidden(u.ID) {
					continue
				}
			}
			chapters = append(chapters, u)
		}
		if len(chapters) > 0 {
			batches = append(batches, batch{b, chapters})
		}
	}
	if len(batches) == 0 {
		writeError(w, http.StatusBadRequest, "沒有需要下載的章節")
		return
	}
	if st := s.readState(rm.cfg.ID, sid); st.Checked.IsZero() {
		// New chapters are the ones added after this (spec §8.5).
		s.markChecked(rm.cfg.ID, sid, d)
	}
	var jobs []Job
	for _, b := range batches {
		var j Job
		if j, err = s.queueJob(rm, d, ls, b.book, b.chapters, false); err != nil {
			break
		}
		jobs = append(jobs, j)
	}
	switch {
	case len(jobs) > 0:
		if err != nil {
			slog.Warn("download", "series", d.Name, "err", err)
		}
		writeJSON(w, http.StatusAccepted, downloadResponse{jobs[0], jobs})
	case errors.Is(err, errNoBook):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, errQueueFull):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		fail(w, err)
	}
}

// downloadResponse is the first job queued, for series of one book, and all
// of them: a job fills one book.
type downloadResponse struct {
	Job
	Jobs []Job `json:"jobs"`
}

// jobBook returns the bookshelf book of job j, made and linked when the
// series has none for its remote book yet: books appear when their first
// chapter is downloaded. A series no longer linked to the remote series of
// the job, as when it was switched to another source while the job waited,
// gets nothing: the chapters would not be those of its book.
func (s *Server) jobBook(j *Job) (string, error) {
	ls, err := s.lib.Series(j.Local)
	if err != nil {
		return "", err
	}
	bid := s.knownBook(j, ls)
	if bid == "" && s.jobVolumes(j, ls) && jobLinked(j, ls) {
		kind := library.KindNovel
		if j.Kind == source.KindComic {
			kind = library.KindComic
		}
		if _, bid, err = s.addVolume(ls, kind, j.Source, j.Series, j.remoteBook(), j.btitle); err != nil {
			return "", err
		}
	}
	if bid == "" {
		return "", errNoBook
	}
	s.updateJob(j, func(j *Job) { j.book = bid })
	return bid, nil
}

// jobVolumes reports whether job j makes the book it fills when ls has none
// linked to its remote book: every job does, but those saved by versions
// that made only the books of novels so.
func (s *Server) jobVolumes(j *Job, ls *library.Series) bool {
	if j.Kind != "" {
		return true
	}
	return s.jobNovel(j, ls)
}

// jobNovel reports whether job j downloads novel chapters into ls.
func (s *Server) jobNovel(j *Job, ls *library.Series) bool {
	if j.Kind != "" {
		return j.Kind == source.KindNovel
	}
	if bid := s.knownBook(j, ls); bid != "" {
		return ls.BookType(bid) == library.KindNovel
	}
	return ls.Type == library.KindNovel
}

// knownBook returns the bookshelf book of job j without making one, or "":
// the book still linked to the remote book of the job.
func (s *Server) knownBook(j *Job, ls *library.Series) string {
	s.dl.mu.Lock()
	bid := j.book
	s.dl.mu.Unlock()
	if b := ls.FindBook(bid); b != nil && b.Origin != nil && b.Origin.Source == j.Source && b.Origin.ID == j.Series &&
		(b.Origin.Book == "" || b.Origin.Book == j.remoteBook()) {
		return bid
	}
	if lb := ls.OriginBook(j.Source, j.Series, j.remoteBook()); lb != nil {
		return lb.ID
	}
	return ""
}

// jobLinked reports whether series ls is still linked to the remote series
// of job j: it follows it, or one of its books is linked there.
func jobLinked(j *Job, ls *library.Series) bool {
	if ls.FollowOf(j.Source, j.Series) != nil {
		return true
	}
	return slices.ContainsFunc(ls.Origins(), func(o library.OriginRef) bool { return o.Source == j.Source && o.ID == j.Series })
}

// addVolume adds to series ls a book of type kind named title, linked to
// book rbook of remote series id.
func (s *Server) addVolume(ls *library.Series, kind library.Kind, rid, id, rbook, title string) (*library.Series, string, error) {
	title = strings.TrimSpace(title)
	switch {
	case rbook == source.OnlineBook && len(ls.Books) == 0:
		// The only book of a series is "-", as when it was on the bookshelf.
		title = source.OnlineBook
	case title == "" || title == source.OnlineBook:
		title = ls.Name
	}
	var err error
	for i := 1; ; i++ {
		name := title
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", title, i)
		}
		var next *library.Series
		next, err = s.lib.CreateBook(ls.ID, name, kind)
		if errors.Is(err, library.ErrExists) && i < 100 {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		// The new book is the one not there before.
		bid := ""
		for _, b := range next.Books {
			if ls.FindBook(b.ID) == nil {
				bid = b.ID
			}
		}
		if bid == "" {
			return nil, "", errNoBook
		}
		next, err = s.lib.Link(ls.ID, bid, rid, id, rbook, nil)
		// A volume is updated as the series following it is.
		if f := ls.FollowOf(rid, id); err == nil && f != nil && f.UpdateMode() != library.UpdateDownload {
			next, err = s.lib.SetUpdateMode(ls.ID, bid, f.UpdateMode())
		}
		if err == nil {
			if d := s.keptDetail(rid, id); d != nil {
				s.saveCatalog(rid, id, d)
			}
			s.moveIn(ls.ID, bid)
			next, err = s.lib.Series(ls.ID)
		}
		return next, bid, err
	}
}

// downloadable reports why the chapters of d cannot be downloaded into the
// bookshelf.
func downloadable(d *source.SeriesDetail) error {
	if d.Kind != source.KindNovel && d.Kind != source.KindComic {
		return fmt.Errorf("%w: 不支援的作品類型 %q", source.ErrInvalid, d.Kind)
	}
	return nil
}

var (
	errNoBook    = errors.New("書架上找不到要放章節的本")
	errQueueFull = errors.New("下載佇列已滿")
)

// queueJob queues chapters of book rb of the remote series d for the
// bookshelf series ls: for the book linked to rb, or for a novel a new book
// made when the first chapter is in.
func (s *Server) queueJob(rm *remote, d *source.SeriesDetail, ls *library.Series, rb source.Book, chapters []source.Unit, auto bool) (Job, error) {
	if err := downloadable(d); err != nil {
		return Job{}, err
	}
	bid := ""
	if lb := ls.OriginBook(rm.cfg.ID, d.ID, rb.ID); lb != nil {
		bid = lb.ID
	}
	name := d.Name
	if len(d.Books) > 1 && rb.Title != "" {
		name += "・" + rb.Title
	}
	rbook := rb.ID
	if rbook == source.OnlineBook {
		rbook = ""
	}
	chapters = numberSameTitles(rb.Units, chapters)
	// Downloads are background work: sources may serve them more slowly.
	ctx, cancel := context.WithCancel(source.WithBackground(context.Background()))
	j := &Job{
		ID: randomID(), Source: rm.cfg.ID, Series: d.ID, Local: ls.ID, Name: name,
		State: "queued", Total: len(chapters), Auto: auto, Kind: d.Kind, Created: time.Now().UTC(),
		src: rm.src, book: bid, rbook: rbook, btitle: rb.Title, catalog: unitIDs(rb.Units), chapters: chapters, cancel: cancel, ctx: ctx,
	}
	s.dl.mu.Lock()
	s.dl.jobs = append(s.dl.jobs, j)
	if n := len(s.dl.jobs); n > keepJobs {
		// Forget old finished jobs.
		kept := s.dl.jobs[:0]
		for i, old := range s.dl.jobs {
			if old.State == "queued" || old.State == "running" || old.State == "waiting" || i >= n-keepJobs {
				kept = append(kept, old)
			}
		}
		s.dl.jobs = kept
	}
	s.dl.mu.Unlock()
	select {
	case s.dl.queue <- j:
	default:
		cancel()
		s.updateJob(j, func(j *Job) { j.State = "cancelled" })
		return Job{}, errQueueFull
	}
	snap := s.snapshot(j)
	s.hub.publish("download", snap)
	s.saveJobs()
	return snap, nil
}

func unitIDs(units []source.Unit) []string {
	ids := make([]string, len(units))
	for i, u := range units {
		ids[i] = u.ID
	}
	return ids
}

// numberSameTitles returns chapters with the titles that several chapters
// of the remote book share told apart by their place in it: the first keeps
// the title, the nth gets " (n)". The bookshelf names units after titles,
// so the names follow the order of the source, not that of the downloads.
func numberSameTitles(all, chapters []source.Unit) []source.Unit {
	count := map[string]int{}
	for _, u := range all {
		count[u.Title]++
	}
	nth := map[string]int{} // by chapter ID
	seen := map[string]int{}
	for _, u := range all {
		if count[u.Title] > 1 {
			seen[u.Title]++
			nth[u.ID] = seen[u.Title]
		}
	}
	out := slices.Clone(chapters)
	for i, u := range out {
		if n := nth[u.ID]; n > 1 {
			out[i].Title = fmt.Sprintf("%s (%d)", u.Title, n)
		}
	}
	return out
}

// createLocal creates the bookshelf series for a remote series. It starts
// with no book and follows the remote series: a book is made for each of its
// books when a chapter of it is downloaded, or right away when asked. mode
// is what is done about what the source adds.
func (s *Server) createLocal(ctx context.Context, rm *remote, d *source.SeriesDetail, folder string, mode library.UpdateMode) (*library.Series, error) {
	if folder == "" {
		folder = d.Name
	}
	kind := library.KindComic
	if d.Kind == source.KindNovel {
		kind = library.KindNovel
	}
	// The source's own tags come after those of the series.
	tags := slices.Clone(d.Tags)
	for _, src := range s.config().Sources {
		if src.ID == rm.cfg.ID {
			tags = append(tags, src.Tags...)
		}
	}
	meta := library.EditableMeta{Name: d.Name, Authors: d.Authors, Tags: tags, Status: d.Status, Summary: d.Summary}
	if kind == library.KindComic {
		// How it was read online.
		st := s.readState(rm.cfg.ID, d.ID)
		meta.ViewMode, meta.Direction = st.ViewMode, st.Direction
	}
	ls, err := s.lib.CreateSeries(folder, kind, meta)
	if err != nil {
		return nil, err
	}
	// The empty "-" CreateSeries made is not needed.
	if ls, err = s.lib.DeleteBook(ls.ID, source.OnlineBook); err == nil {
		f := library.Follow{Source: rm.cfg.ID, ID: d.ID}
		f.SetUpdateMode(mode)
		ls, err = s.lib.Follow(ls.ID, f)
	}
	if err != nil {
		return nil, err
	}
	if rc, ct, err := rm.src.Cover(ctx, d.ID); err == nil {
		if with, err := s.lib.SetCover(ls.ID, ct, rc); err == nil {
			ls = with
		} else {
			slog.Warn("download cover", "series", d.Name, "err", err)
		}
		rc.Close()
	}
	return ls, nil
}

// addRequest is the body of POST /api/remote/{rid}/series/{sid}/add.
type addRequest struct {
	Folder string             `json:"folder"`
	Update library.UpdateMode `json:"update,omitempty"` // as in downloadRequest
	// Books adds a book for each book of the series right away, its chapters
	// online, instead of when one is downloaded.
	Books bool `json:"books,omitempty"`
}

// addRemote puts remote series sid on the bookshelf as a new series linked
// to it, without downloading any chapter. Chapters already on the
// source count as known, so automatic updates fetch only later ones.
func (s *Server) addRemote(w http.ResponseWriter, r *http.Request, rm *remote) {
	var req addRequest
	if !decode(w, r, &req) || !validUpdate(w, req.Update) {
		return
	}
	sid := r.PathValue("sid")
	if local, bid := s.lib.FindOrigin(rm.cfg.ID, sid); local != "" {
		where := local
		if bid != "" {
			where += "」的「" + library.DecodeName(bid)
		}
		writeError(w, http.StatusConflict, fmt.Sprintf("已經連結到書架上的「%s」", where))
		return
	}
	d, err := s.detail(r.Context(), rm, sid, true)
	if err == nil {
		err = downloadable(d)
	}
	if err != nil {
		remoteFail(w, err)
		return
	}
	ls, err := s.createLocal(r.Context(), rm, d, req.Folder, updateMode(rm, req.Update))
	if err != nil {
		remoteFail(w, err)
		return
	}
	s.markChecked(rm.cfg.ID, sid, d)
	if req.Books {
		kind := library.KindComic
		if d.Kind == source.KindNovel {
			kind = library.KindNovel
		}
		for _, b := range d.Books {
			if ls, _, err = s.addVolume(ls, kind, rm.cfg.ID, d.ID, b.ID, b.Title); err != nil {
				fail(w, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusCreated, ls)
}

// runJob downloads the chapters of a job. Chapters leave j.chapters as they
// are done or given up, so what is left is what a retry, or a restart, still
// has to fetch.
func (s *Server) runJob(j *Job) {
	closing := func() bool { return s.dl.ctx.Err() != nil }
	if j.ctx.Err() != nil {
		s.updateJob(j, func(j *Job) {
			if !closing() {
				j.State = "cancelled"
			}
			j.releaseSource()
		})
		return
	}
	s.dl.mu.Lock()
	todo := slices.Clone(j.chapters)
	s.dl.mu.Unlock()
	s.updateJob(j, func(j *Job) {
		j.State = "running"
		j.Failed = 0
	})
	drop := func(j *Job, id string) {
		j.chapters = slices.DeleteFunc(slices.Clone(j.chapters), func(u source.Unit) bool { return u.ID == id })
	}
	var given []source.Unit
	var lastErr, finalErr error
	for i, u := range todo {
		if j.ctx.Err() != nil {
			break
		}
		var err error
		if ls, lerr := s.lib.Series(j.Local); lerr == nil {
			bid := s.knownBook(j, ls)
			// It may have been downloaded by another job meanwhile.
			if _, done := ls.OriginUnit(bid, u.ID); done {
				s.updateJob(j, func(j *Job) {
					j.Done++
					drop(j, u.ID)
				})
				continue
			}
			// Nothing is fetched for a series no longer linked there.
			if bid == "" && !(s.jobVolumes(j, ls) && jobLinked(j, ls)) {
				err = errNoBook
			}
		}
		if err == nil {
			s.updateJob(j, func(j *Job) { j.Current = fmt.Sprintf("%s（%d/%d）", u.Title, i+1, len(todo)) })
			err = s.downloadChapter(j, i, len(todo), u)
		}
		switch {
		case err == nil:
			s.updateJob(j, func(j *Job) {
				j.Done++
				drop(j, u.ID)
			})
		case j.ctx.Err() != nil:
		default:
			slog.Warn("download chapter", "series", j.Name, "chapter", u.Title, "err", err)
			perm := permanent(err)
			if perm {
				finalErr = err
				given = append(given, u)
			} else {
				lastErr = err
			}
			s.updateJob(j, func(j *Job) {
				j.Failed++
				if perm {
					drop(j, u.ID)
				}
			})
		}
	}
	waiting := false
	s.updateJob(j, func(j *Job) {
		j.Current = ""
		defer func() {
			if waiting {
				j.holdSource()
			} else {
				j.releaseSource()
			}
		}()
		switch {
		case j.ctx.Err() != nil && closing():
			// Interrupted by shutdown: it goes on after the restart.
			j.State = "queued"
		case j.ctx.Err() != nil:
			j.State = "cancelled"
		case lastErr != nil:
			j.State, waiting = "waiting", true
			j.Attempts++
			delay := retryDelay(j.Attempts)
			j.RetryAt = time.Now().Add(delay).UTC()
			j.Error = fmt.Sprintf("%d 章失敗：%v", len(j.chapters), lastErr)
			if finalErr != nil {
				j.Error += fmt.Sprintf("；另有無法重試的章節：%v", finalErr)
			}
			j.timer = time.AfterFunc(delay, func() { s.requeue(j) })
		case j.Failed > 0:
			j.State = "failed"
			j.Error = fmt.Sprintf("%d 章失敗：%v", j.Failed, finalErr)
		default:
			j.State = "done"
			j.Error = ""
		}
	})
	// Pages saved for chapters that may be fetched again stay, also when
	// the server is closing, so downloading them later resumes.
	s.dropPartial(j.Source, j.Series, given)
	if j.ctx.Err() != nil && !closing() {
		s.dl.mu.Lock()
		left := j.chapters
		s.dl.mu.Unlock()
		s.dropPartial(j.Source, j.Series, left)
	}
	if !waiting {
		j.cancel()
	}
	s.cleanCache()
}

var pageExts = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
	"image/gif":  "gif",
	"image/avif": "avif",
}

// Pages of a chapter being downloaded or read online, and the images of a
// novel chapter, are kept one file each under
// <data>/cache/online/<source>/<series>/<chapter>/, so a retry, or a
// download after reading, fetches only those still missing. The directory
// goes away once the chapter is on the bookshelf, when its job is
// cancelled, after partialTTL untouched, or, oldest first, when they take
// more than the onlineCacheMB setting (pagecache.go).
const partialTTL = 7 * 24 * time.Hour

// partialManifest records the page count the files were named for; the
// directory starts over when the source reports another count.
type partialManifest struct {
	Pages int `json:"pages"`
}

var pageFile = regexp.MustCompile(`^(\d+)\.([a-z]+)$`)

// cacheRoot holds what can be fetched again: the chapter directories under
// online/, and cbz files being packed. Users may delete it any time Lorek
// is not running.
func (s *Server) cacheRoot() string {
	return filepath.Join(s.dataDir, "cache")
}

// onlineCache holds the chapter directories, by source and series.
func (s *Server) onlineCache() string {
	return filepath.Join(s.cacheRoot(), "online")
}

// chapterDir is the page directory of chapter uid of series sid, or ""
// when an ID is empty.
func (s *Server) chapterDir(rid, sid, uid string) string {
	sname, uname := idFile(sid), idFile(uid)
	if sname == "" || uname == "" {
		return ""
	}
	return filepath.Join(s.onlineCache(), rid, sname, uname)
}

// pageBase names page i (from 0) of a chapter of n pages, before its
// extension.
func pageBase(i, n int) string {
	return fmt.Sprintf("%0*d", max(3, len(strconv.Itoa(n))), i+1)
}

// imageExt is the extension of an image of content type ct, from its bytes
// when ct is not one; "" when it is not an image.
func imageExt(ct string, data []byte) string {
	ct, _, _ = strings.Cut(ct, ";")
	if ext := pageExts[strings.TrimSpace(strings.ToLower(ct))]; ext != "" {
		return ext
	}
	return sniffExt(data)
}

// downloadChapter fetches the missing pages of one chapter, then packs them
// into a cbz and adds it to the bookshelf.
func (s *Server) downloadChapter(j *Job, index, count int, u source.Unit) error {
	if ls, err := s.lib.Series(j.Local); err == nil && s.jobNovel(j, ls) {
		return s.downloadArticle(j, u)
	}
	ctx := j.ctx
	pages, err := j.src.Pages(ctx, j.Series, j.remoteBook(), u.ID)
	if err != nil {
		return err
	}
	if len(pages) == 0 {
		return errors.New("no pages")
	}
	dir := s.chapterDir(j.Source, j.Series, u.ID)
	if dir == "" {
		return fmt.Errorf("unusable chapter ID %q", u.ID)
	}
	unlock := s.lockDir(dir)
	have, err := openPartial(dir, len(pages))
	unlock()
	if err != nil {
		return err
	}
	last := time.Now()
	for i := range pages {
		if have[i] == "" {
			// The page may have been read online since.
			have[i], _ = findFile(dir, pageBase(i, len(pages)))
		}
		if have[i] == "" {
			name, err := s.savePage(ctx, j, u.ID, i, len(pages), dir)
			if err != nil {
				return fmt.Errorf("page %d: %w", i+1, err)
			}
			have[i] = name
		}
		if time.Since(last) > 500*time.Millisecond {
			last = time.Now()
			s.updateJob(j, func(j *Job) {
				j.Current = fmt.Sprintf("%s（%d/%d）・%d/%d 頁", u.Title, index+1, count, i+1, len(pages))
			})
		}
	}
	if err := s.packChapter(j, u, dir, have); err != nil {
		return err
	}
	s.removeDir(dir)
	return nil
}

// remoteBook is the book of the remote series the job reads from.
func (j *Job) remoteBook() string {
	if j.rbook == "" {
		return source.OnlineBook
	}
	return j.rbook
}

// imageRef finds the images of markdown: ![alt](target) and
// ![alt](target "title").
var imageRef = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

// maxImage is the largest image of an article that is kept.
const maxImage = 32 << 20

// downloadArticle fetches a novel chapter and the images it refers to with
// relative paths, and adds it to the bookshelf. An image the source no
// longer has is left out. Images are kept in the chapter's partial
// directory as they come, so a retry fetches only those still missing.
func (s *Server) downloadArticle(j *Job, u source.Unit) error {
	ctx := j.ctx
	md, err := j.src.Article(ctx, j.Series, j.remoteBook(), u.ID)
	if err != nil {
		return err
	}
	dir := s.chapterDir(j.Source, j.Series, u.ID)
	saved, err := openAssets(dir)
	if err != nil {
		return err
	}
	var images []library.ArticleImage
	seen := map[string]bool{}
	var missing []string
	for _, m := range imageRef.FindAllStringSubmatch(md, -1) {
		ref := m[1]
		if seen[ref] || !relativeRef(ref) {
			continue
		}
		seen[ref] = true
		key := assetKey(ref)
		if name, ok := saved[key]; ok {
			_, ext, _ := strings.Cut(name, ".")
			if ext == goneExt {
				missing = append(missing, ref)
				continue
			}
			if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil && len(data) > 0 {
				images = append(images, library.ArticleImage{Ref: ref, Ext: "." + ext, Data: data})
				continue
			}
		}
		data, ct, err := s.fetchAsset(ctx, j, u.ID, ref)
		if errors.Is(err, source.ErrNotFound) {
			slog.Warn("download image", "series", j.Name, "chapter", u.Title, "image", ref, "err", err)
			missing = append(missing, ref)
			saveAsset(dir, key, goneExt, nil)
			continue
		}
		if err != nil {
			return fmt.Errorf("image %s: %w", ref, err)
		}
		ext := imageExt(ct, data)
		if ext == "" {
			missing = append(missing, ref)
			saveAsset(dir, key, goneExt, nil)
			continue
		}
		if err := saveAsset(dir, key, ext, data); err != nil {
			return err
		}
		images = append(images, library.ArticleImage{Ref: ref, Ext: "." + ext, Data: data})
	}
	if len(missing) > 0 {
		md = imageRef.ReplaceAllStringFunc(md, func(m string) string {
			if slices.Contains(missing, imageRef.FindStringSubmatch(m)[1]) {
				return ""
			}
			return m
		})
	}
	title := strings.TrimSpace(u.Title)
	if title == "" {
		title = u.ID
	}
	bid, err := s.jobBook(j)
	if err != nil {
		return err
	}
	if _, _, err := s.lib.ImportArticle(j.Local, bid, title, u.ID, md, images, s.jobCatalog(j)); err != nil {
		return err
	}
	if dir != "" {
		s.removeDir(dir)
	}
	return nil
}

// goneExt marks, in a partial directory, an image of an article that the
// source does not have or that is not an image: it is left out again.
const goneExt = "gone"

// assetKey names the saved file of the image at ref of an article, before
// its extension. The prefix keeps it apart from the numbered comic pages.
func assetKey(ref string) string {
	h := sha256.Sum256([]byte(ref))
	return "a-" + hex.EncodeToString(h[:12])
}

// openAssets creates dir, the partial directory of an article, and returns
// the file name of each image saved there by its key. With dir "" nothing
// is kept.
func openAssets(dir string) (map[string]string, error) {
	saved := map[string]string{}
	if dir == "" {
		return saved, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if key, _, ok := strings.Cut(e.Name(), "."); ok && !e.IsDir() && strings.HasPrefix(key, "a-") {
			saved[key] = e.Name()
		}
	}
	return saved, nil
}

// saveAsset keeps an image of an article in dir as key.ext.
func saveAsset(dir, key, ext string, data []byte) error {
	if dir == "" {
		return nil
	}
	return writeBytes(filepath.Join(dir, key+"."+ext), data)
}

// writeBytes writes data to path atomically.
func writeBytes(path string, data []byte) error {
	return fsutil.WriteFile(path, 0o644, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// jobCatalog returns the chapter IDs of the remote book of job j in the
// order of the source. Jobs saved before they kept it fetch it once.
func (s *Server) jobCatalog(j *Job) []string {
	s.dl.mu.Lock()
	catalog := j.catalog
	s.dl.mu.Unlock()
	if len(catalog) > 0 {
		return catalog
	}
	d, err := j.src.Series(j.ctx, j.Series)
	if err != nil {
		slog.Warn("download: no catalog to order chapters by", "series", j.Name, "err", err)
		return nil
	}
	rbook := j.remoteBook()
	for _, b := range d.Books {
		if b.ID == rbook {
			catalog = unitIDs(b.Units)
		}
	}
	s.updateJob(j, func(j *Job) { j.catalog = catalog })
	return catalog
}

// relativeRef reports whether an image target of an article is a path the
// source serves through Asset.
func relativeRef(ref string) bool {
	if strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "#") || strings.Contains(ref, "..") {
		return false
	}
	if i := strings.IndexAny(ref, ":/"); i >= 0 && ref[i] == ':' {
		return false // http:, data: and the like
	}
	return true
}

// fetchAsset reads an image of an article, trying again a few times.
func (s *Server) fetchAsset(ctx context.Context, j *Job, uid, ref string) ([]byte, string, error) {
	var err error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(pageRetryWait * time.Duration(attempt)):
			}
		}
		var rc io.ReadCloser
		var ct string
		rc, ct, err = j.src.Asset(ctx, j.Series, j.remoteBook(), uid, ref)
		if err != nil {
			if permanent(err) || ctx.Err() != nil {
				return nil, "", err
			}
			continue
		}
		var data []byte
		data, err = io.ReadAll(io.LimitReader(rc, maxImage+1))
		rc.Close()
		if err == nil && len(data) > maxImage {
			return nil, "", fmt.Errorf("%w: image too large", source.ErrNotFound)
		}
		if err == nil {
			return data, ct, nil
		}
	}
	return nil, "", err
}

// openPartial prepares dir for a chapter of n pages and returns the file
// name of each page already there, or "".
func openPartial(dir string, n int) ([]string, error) {
	have := make([]string, n)
	mpath := filepath.Join(dir, "pages.json")
	var m partialManifest
	if data, err := os.ReadFile(mpath); err == nil && json.Unmarshal(data, &m) == nil && m.Pages == n {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			sm := pageFile.FindStringSubmatch(e.Name())
			if sm == nil || e.IsDir() {
				continue
			}
			i, _ := strconv.Atoi(sm[1])
			if info, err := e.Info(); err == nil && info.Size() > 0 && i >= 1 && i <= n {
				have[i-1] = e.Name()
			}
		}
		return have, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return have, fsutil.WriteJSON(mpath, partialManifest{n})
}

// packChapter writes the pages in dir into a cbz in a temporary file, then
// adds it to the bookshelf.
func (s *Server) packChapter(j *Job, u source.Unit, dir string, pages []string) error {
	if err := os.MkdirAll(s.cacheRoot(), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.cacheRoot(), "chapter-*.cbz")
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()
	zw := zip.NewWriter(f)
	for _, name := range pages {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		// Images are compressed already.
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	if err := writeComicInfo(zw, j.Name, u); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	bid, err := s.jobBook(j)
	if err != nil {
		return err
	}
	_, _, err = s.lib.ImportChapter(j.Local, bid, u.Title, u.ID, f)
	return err
}

// pageRetryWait is the wait before retrying a page, times the attempt.
var pageRetryWait = 2 * time.Second

// maxPage is the largest page of a comic.
const maxPage = 256 << 20

// savePage stores page i of n in dir and returns its file name, retrying a
// few times since sites are flaky.
func (s *Server) savePage(ctx context.Context, j *Job, uid string, i, n int, dir string) (string, error) {
	var err error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt) * pageRetryWait):
			}
		}
		var rc io.ReadCloser
		var ct string
		rc, ct, err = j.src.OpenPage(ctx, j.Series, j.remoteBook(), uid, i)
		if err != nil {
			continue
		}
		var data []byte
		data, err = io.ReadAll(io.LimitReader(rc, maxPage))
		rc.Close()
		if err != nil {
			continue
		}
		ext := imageExt(ct, data)
		if ext == "" {
			return "", fmt.Errorf("not an image (%s)", ct)
		}
		name := pageBase(i, n) + "." + ext
		defer s.lockDir(dir)()
		return name, writeBytes(filepath.Join(dir, name), data)
	}
	return "", err
}

// dropPartial removes the saved pages of chapters of series sid that will
// not be downloaded after all.
func (s *Server) dropPartial(rid, sid string, chapters []source.Unit) {
	for _, u := range chapters {
		if dir := s.chapterDir(rid, sid, u.ID); dir != "" {
			s.removeDir(dir)
		}
	}
}

func sniffExt(data []byte) string {
	return pageExts[http.DetectContentType(data)]
}

func writeComicInfo(zw *zip.Writer, series string, u source.Unit) error {
	type comicInfo struct {
		XMLName    xml.Name `xml:"ComicInfo"`
		Title      string   `xml:"Title,omitempty"`
		Series     string   `xml:"Series,omitempty"`
		Number     string   `xml:"Number,omitempty"`
		Translator string   `xml:"Translator,omitempty"`
	}
	ci := comicInfo{Title: u.Title, Series: series, Translator: u.Group}
	if u.Number > 0 {
		ci.Number = strconv.FormatFloat(u.Number, 'f', -1, 64)
	}
	w, err := zw.Create("ComicInfo.xml")
	if err != nil {
		return err
	}
	io.WriteString(w, xml.Header)
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	return enc.Encode(ci)
}

func randomID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- events ----

// hub broadcasts server events other than bookshelf changes.
type hub struct {
	mu   sync.Mutex
	subs map[chan hubEvent]struct{}
}

type hubEvent struct {
	name string
	data []byte
}

func (h *hub) subscribe() (<-chan hubEvent, func()) {
	ch := make(chan hubEvent, 64)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan hubEvent]struct{}{}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *hub) publish(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- hubEvent{name, data}:
		default:
		}
	}
}
