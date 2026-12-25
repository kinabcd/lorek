package pluginhost

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// blobClient downloads the images that plugins answer with an address.
var blobClient = &http.Client{Timeout: 3 * time.Minute}

// Instance is one configured source served by a plugin.
type Instance struct {
	h    *Host
	name string

	openMu sync.Mutex // held while opening or closing

	// guarded by h.mu
	info      source.Info
	settings  map[string]string
	gen       int   // changes with settings
	opened    *proc // the process it is open in, or nil
	openedGen int
	inflight  int
	held      int // Hold calls not released yet
	timer     *time.Timer
	removed   bool
}

var _ source.Online = (*Instance)(nil)

func (in *Instance) Info() source.Info {
	in.h.mu.Lock()
	defer in.h.mu.Unlock()
	return in.info
}

func (in *Instance) stopTimer() {
	if in.timer != nil {
		in.timer.Stop()
		in.timer = nil
	}
}

// acquire starts a request: it makes sure the process runs and the instance
// is open in it. The caller must call h.release(in) when err is nil.
func (in *Instance) acquire(ctx context.Context) (*proc, error) {
	h := in.h
	h.mu.Lock()
	if in.removed {
		h.mu.Unlock()
		return nil, &source.RemoteError{Msg: fmt.Sprintf("source %s was removed", in.name)}
	}
	in.inflight++
	h.inflight++
	in.stopTimer()
	h.mu.Unlock()
	p, err := in.open(ctx)
	if err != nil {
		h.release(in)
		return nil, err
	}
	return p, nil
}

func (in *Instance) open(ctx context.Context) (*proc, error) {
	h := in.h
	p, err := h.process(ctx)
	if err != nil {
		return nil, err
	}
	in.openMu.Lock()
	defer in.openMu.Unlock()
	h.mu.Lock()
	ok := in.opened == p && in.openedGen == in.gen
	gen, settings := in.gen, in.settings
	svc := h.services
	h.mu.Unlock()
	if ok {
		return p, nil
	}
	if settings == nil {
		settings = map[string]string{}
	}
	if err := p.call(ctx, plugin.MethodOpen, plugin.OpenParams{Instance: in.name, Settings: settings, Services: svc}, nil); err != nil {
		return nil, err
	}
	h.mu.Lock()
	in.opened, in.openedGen = p, gen
	h.mu.Unlock()
	return p, nil
}

// Hold keeps the instance, and so its process, open past its idle time
// until the returned function is called: for a download waiting to try
// again, so that what the plugin keeps in memory is still there. It does
// not start the process. Removing the instance closes it all the same.
func (in *Instance) Hold() (release func()) {
	h := in.h
	h.mu.Lock()
	in.held++
	in.stopTimer()
	h.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			in.held--
			in.idleLater()
		})
	}
}

// idleLater starts the idle time of an unused instance. Callers hold h.mu.
func (in *Instance) idleLater() {
	h := in.h
	if in.inflight > 0 || in.held > 0 || in.removed || h.cfg.Idle <= 0 || h.closed {
		return
	}
	in.stopTimer()
	in.timer = time.AfterFunc(h.cfg.Idle, in.idle)
}

// idle closes the instance after its idle time without requests.
func (in *Instance) idle() {
	in.h.mu.Lock()
	busy := in.inflight > 0 || in.held > 0
	in.h.mu.Unlock()
	if !busy {
		in.close()
	}
}

// close closes the instance in its process, if it is open and unused, and
// stops the process when nothing else uses it.
func (in *Instance) close() {
	h := in.h
	in.openMu.Lock()
	h.mu.Lock()
	if in.inflight > 0 {
		h.mu.Unlock()
		in.openMu.Unlock()
		return
	}
	p := in.opened
	in.opened = nil
	h.mu.Unlock()
	if p != nil {
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		if err := p.call(ctx, plugin.MethodClose, plugin.InstanceParams{Instance: in.name}, nil); err != nil && p.alive() {
			slog.Warn("plugin close", "type", h.typ, "instance", in.name, "err", err)
		}
		cancel()
	}
	h.mu.Lock()
	// A removed instance is forgotten once closed, unless it was configured
	// again meanwhile.
	if in.removed && in.opened == nil && in.inflight == 0 && h.instances[in.name] == in {
		delete(h.instances, in.name)
	}
	h.mu.Unlock()
	in.openMu.Unlock()
	if p != nil {
		h.stopIfUnused(p)
	}
}

// call runs one request of the instance.
func (in *Instance) call(ctx context.Context, method string, params, out any) error {
	p, err := in.acquire(ctx)
	if err != nil {
		return err
	}
	defer in.h.release(in)
	return p.call(ctx, method, params, out)
}

func (in *Instance) Catalogs(ctx context.Context) ([]source.Catalog, []source.Category, error) {
	var r plugin.CatalogsResult
	if err := in.call(ctx, plugin.MethodCatalogs, plugin.InstanceParams{Instance: in.name}, &r); err != nil {
		return nil, nil, err
	}
	return r.Catalogs, r.Categories, nil
}

func (in *Instance) Browse(ctx context.Context, req source.BrowseRequest) ([]source.Item, bool, error) {
	var r plugin.BrowseResult
	err := in.call(ctx, plugin.MethodBrowse, plugin.BrowseParams{
		Instance: in.name, Mode: req.Mode, Catalog: req.Catalog, Category: req.Category, Query: req.Query, Page: req.Page,
	}, &r)
	if err != nil {
		return nil, false, err
	}
	return r.Items, r.HasMore, nil
}

func (in *Instance) Series(ctx context.Context, seriesID string) (*source.SeriesDetail, error) {
	var d source.SeriesDetail
	if err := in.call(ctx, plugin.MethodSeries, plugin.SeriesParams{Instance: in.name, Series: seriesID}, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (in *Instance) Refresh(ctx context.Context, seriesID string) error {
	return in.call(ctx, plugin.MethodRefresh, plugin.SeriesParams{Instance: in.name, Series: seriesID}, nil)
}

func (in *Instance) Article(ctx context.Context, seriesID, bookID, unitID string) (string, error) {
	var r plugin.ArticleResult
	err := in.call(ctx, plugin.MethodArticle, plugin.UnitParams{Instance: in.name, Series: seriesID, Book: bookID, Unit: unitID}, &r)
	return r.Markdown, err
}

func (in *Instance) Pages(ctx context.Context, seriesID, bookID, unitID string) ([]source.Page, error) {
	var r plugin.PagesResult
	if err := in.call(ctx, plugin.MethodPages, plugin.UnitParams{Instance: in.name, Series: seriesID, Book: bookID, Unit: unitID}, &r); err != nil {
		return nil, err
	}
	return r.Pages, nil
}

func (in *Instance) Cover(ctx context.Context, seriesID string) (io.ReadCloser, string, error) {
	var b plugin.Blob
	if err := in.call(ctx, plugin.MethodCover, plugin.SeriesParams{Instance: in.name, Series: seriesID}, &b); err != nil {
		return nil, "", err
	}
	return openBlob(ctx, &b)
}

func (in *Instance) OpenPage(ctx context.Context, seriesID, bookID, unitID string, index int) (io.ReadCloser, string, error) {
	var b plugin.Blob
	err := in.call(ctx, plugin.MethodPage, plugin.PageParams{Instance: in.name, Series: seriesID, Book: bookID, Unit: unitID, Index: index}, &b)
	if err != nil {
		return nil, "", err
	}
	return openBlob(ctx, &b)
}

func (in *Instance) Asset(ctx context.Context, seriesID, bookID, unitID, path string) (io.ReadCloser, string, error) {
	var b plugin.Blob
	err := in.call(ctx, plugin.MethodAsset, plugin.AssetParams{Instance: in.name, Series: seriesID, Book: bookID, Unit: unitID, Path: path}, &b)
	if err != nil {
		return nil, "", err
	}
	return openBlob(ctx, &b)
}

// openBlob returns the bytes of an image, downloading it when the plugin
// gave its address.
func openBlob(ctx context.Context, b *plugin.Blob) (io.ReadCloser, string, error) {
	if b.URL == "" {
		return io.NopCloser(bytes.NewReader(b.Data)), b.Type, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.URL, nil)
	if err != nil {
		return nil, "", &source.RemoteError{Msg: "bad image address: " + err.Error()}
	}
	for k, v := range b.Headers {
		req.Header.Set(k, v)
	}
	resp, err := blobClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", &source.RemoteError{Msg: fmt.Sprintf("cannot reach %s: %v", req.URL.Host, err)}
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, "", source.ErrNotFound
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, "", &source.RemoteError{Msg: fmt.Sprintf("GET %s: %s", req.URL.Path, resp.Status)}
	}
	ct := b.Type
	if ct == "" {
		ct, _, _ = mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if ct == "image/jpg" {
			ct = "image/jpeg"
		}
	}
	return sizedBody{resp.Body, resp.ContentLength}, ct, nil
}

// sizedBody is an image being downloaded that knows its size, or -1.
type sizedBody struct {
	io.ReadCloser
	size int64
}

func (b sizedBody) Size() int64 { return b.size }
