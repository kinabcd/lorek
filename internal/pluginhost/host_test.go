package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// The test binary serves as the plugin when FAKE_PLUGIN_LOG is set: it
// appends what happens to that file, one event per line.
func TestMain(m *testing.M) {
	if log := os.Getenv("FAKE_PLUGIN_LOG"); log != "" {
		// Stray output of a library must not break the protocol.
		fmt.Println("noise before serving")
		event(log, "start")
		err := plugin.Serve(fakePlugin(log))
		event(log, "exit")
		if err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

var logMu sync.Mutex

func event(log, line string) {
	logMu.Lock()
	defer logMu.Unlock()
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

func fakePlugin(log string) plugin.Plugin {
	return plugin.Plugin{
		Name:     "Fake",
		Settings: []plugin.Field{{Key: "label", Label: "Label", Type: plugin.FieldText, Required: true}, {Key: "secret", Label: "Secret", Type: plugin.FieldPassword}},
		Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
			if settings["label"] == "" {
				return nil, fmt.Errorf("%w: label is required", source.ErrInvalid)
			}
			event(log, "open "+instance+" "+settings["label"])
			label := settings["label"]
			if fs := plugin.ServicesOf(ctx).FlareSolverr; fs != "" {
				label += " via " + fs
			}
			return &fakeSource{log: log, name: instance, label: label, image: settings["image"]}, nil
		},
	}
}

type fakeSource struct {
	log, name, label, image string
}

func (f *fakeSource) Close() error {
	event(f.log, "close "+f.name)
	return nil
}

func (f *fakeSource) Info() source.Info { return source.Info{ID: f.name} }

func (f *fakeSource) Catalogs(ctx context.Context) ([]source.Catalog, []source.Category, error) {
	return []source.Catalog{{ID: "1", Name: f.label}}, nil, nil
}

func (f *fakeSource) Browse(ctx context.Context, req source.BrowseRequest) ([]source.Item, bool, error) {
	if req.Mode != source.BrowseSearch {
		return nil, false, fmt.Errorf("%w: mode %s", source.ErrInvalid, req.Mode)
	}
	return []source.Item{{SeriesSummary: source.SeriesSummary{ID: "7", Name: req.Query}}}, true, nil
}

func (f *fakeSource) Series(ctx context.Context, id string) (*source.SeriesDetail, error) {
	switch id {
	case "crash":
		os.Exit(3)
	case "slow":
		select {
		case <-ctx.Done():
			event(f.log, "cancelled")
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
		}
	case "down":
		return nil, &source.RemoteError{Msg: "site is down"}
	case "7":
		return &source.SeriesDetail{SeriesSummary: source.SeriesSummary{ID: "7", Name: "勇者"}, Books: []source.Book{{ID: "-", Units: []source.Unit{{ID: "1", Title: "第1話"}}}}}, nil
	}
	return nil, source.ErrNotFound
}

func (f *fakeSource) Refresh(ctx context.Context, id string) error { return nil }

func (f *fakeSource) Cover(ctx context.Context, id string) (io.ReadCloser, string, error) {
	return io.NopCloser(strings.NewReader("cover " + id)), "image/png", nil
}

func (f *fakeSource) Article(ctx context.Context, sid, bid, uid string) (string, error) {
	if sid == "bg" {
		// Tells whether the request came as background work.
		return fmt.Sprint(source.IsBackground(ctx)), nil
	}
	return "", source.ErrWrongKind
}

func (f *fakeSource) Asset(ctx context.Context, sid, bid, uid, path string) (io.ReadCloser, string, error) {
	return io.NopCloser(strings.NewReader("asset " + bid + "/" + uid + "/" + path)), "image/gif", nil
}

func (f *fakeSource) Pages(ctx context.Context, sid, bid, uid string) ([]source.Page, error) {
	return []source.Page{{Name: "001"}, {Name: "002"}}, nil
}

func (f *fakeSource) OpenPage(ctx context.Context, sid, bid, uid string, index int) (io.ReadCloser, string, error) {
	return nil, "", errors.New("unused: PageBlob answers")
}

func (f *fakeSource) CoverBlob(ctx context.Context, id string) (*plugin.Blob, error) {
	rc, ct, _ := f.Cover(ctx, id)
	data, _ := io.ReadAll(rc)
	return &plugin.Blob{Data: data, Type: ct}, nil
}

func (f *fakeSource) PageBlob(ctx context.Context, sid, bid, uid string, index int) (*plugin.Blob, error) {
	return &plugin.Blob{URL: f.image + "/" + fmt.Sprint(index), Headers: map[string]string{"X-Key": "k"}}, nil
}

// ---- helpers ----

func newHost(t *testing.T, idle time.Duration) (*Host, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "events")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := New("fake", Config{Command: exe, Args: []string{"-test.run=^$"}, Env: map[string]string{"FAKE_PLUGIN_LOG": log}, Idle: idle})
	t.Cleanup(h.Close)
	return h, log
}

func events(t *testing.T, log string) []string {
	t.Helper()
	logMu.Lock()
	defer logMu.Unlock()
	b, _ := os.ReadFile(log)
	return strings.Fields(strings.ReplaceAll(string(b), " ", "_"))
}

// waitFor waits until the events contain want.
func waitFor(t *testing.T, log string, want ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ev := events(t, log)
		ok := true
		for _, w := range want {
			ok = ok && slices.Contains(ev, w)
		}
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("events %v, want %v", events(t, log), want)
}

func count(ev []string, e string) int {
	n := 0
	for _, x := range ev {
		if x == e {
			n++
		}
	}
	return n
}

func (h *Host) running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.proc != nil
}

// ---- tests ----

func TestRequests(t *testing.T) {
	var gotKey string
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Key")
		if r.URL.Path == "/9" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/jpg")
		io.WriteString(w, "page"+r.URL.Path)
	}))
	defer img.Close()
	h, log := newHost(t, 0)
	ctx := context.Background()

	info, err := h.Info(ctx)
	if err != nil || info.Name != "Fake" || len(info.Settings) != 2 || info.Settings[1].Type != plugin.FieldPassword {
		t.Fatalf("info %+v %v", info, err)
	}
	a := h.Instance("a", "甲", map[string]string{"label": "A", "image": img.URL})
	if a.Info().Name != "甲" || !a.Info().Online {
		t.Fatalf("info %+v", a.Info())
	}
	cats, _, err := a.Catalogs(ctx)
	if err != nil || len(cats) != 1 || cats[0].Name != "A" {
		t.Fatalf("catalogs %+v %v", cats, err)
	}
	items, more, err := a.Browse(ctx, source.BrowseRequest{Mode: source.BrowseSearch, Query: "勇者", Page: 1})
	if err != nil || len(items) != 1 || items[0].Name != "勇者" || !more {
		t.Fatalf("browse %+v %v %v", items, more, err)
	}
	if _, _, err := a.Browse(ctx, source.BrowseRequest{Mode: "zzz"}); !errors.Is(err, source.ErrInvalid) {
		t.Fatalf("bad mode: %v", err)
	}
	d, err := a.Series(ctx, "7")
	if err != nil || d.Name != "勇者" || len(d.Books[0].Units) != 1 {
		t.Fatalf("series %+v %v", d, err)
	}
	if _, err := a.Series(ctx, "nope"); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("missing series: %v", err)
	}
	if _, err := a.Series(ctx, "down"); !source.IsRemote(err) || !strings.Contains(err.Error(), "site is down") {
		t.Fatalf("remote failure: %v", err)
	}
	if _, err := a.Article(ctx, "7", "-", "1"); !errors.Is(err, source.ErrWrongKind) {
		t.Fatalf("article: %v", err)
	}
	if bg, err := a.Article(ctx, "bg", "-", "1"); err != nil || bg != "false" {
		t.Fatalf("read request: %q %v", bg, err)
	}
	if bg, err := a.Article(source.WithBackground(ctx), "bg", "-", "1"); err != nil || bg != "true" {
		t.Fatalf("background request: %q %v", bg, err)
	}
	pages, err := a.Pages(ctx, "7", "-", "1")
	if err != nil || len(pages) != 2 {
		t.Fatalf("pages %+v %v", pages, err)
	}

	// Images come as bytes or as an address that Lorek downloads.
	rc, ct, err := a.Cover(ctx, "7")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "cover 7" || ct != "image/png" {
		t.Fatalf("cover %q %s", b, ct)
	}
	rc, ct, err = a.OpenPage(ctx, "7", "-", "1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "page/1" || ct != "image/jpeg" || gotKey != "k" {
		t.Fatalf("page %q %s %q", b, ct, gotKey)
	}
	rc.Close()
	if _, _, err := a.OpenPage(ctx, "7", "-", "1", 9); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("missing page: %v", err)
	}
	rc, ct, err = a.Asset(ctx, "7", "v1", "1", "img/a.png")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "asset v1/1/img/a.png" || ct != "image/gif" {
		t.Fatalf("asset %q %s", b, ct)
	}

	// Open fails for bad settings.
	bad := h.Instance("bad", "bad", map[string]string{})
	if _, _, err := bad.Catalogs(ctx); !errors.Is(err, source.ErrInvalid) {
		t.Fatalf("bad settings: %v", err)
	}
	// Test opens a temporary instance and closes it.
	if n, _, err := h.Test(ctx, map[string]string{"label": "T"}); err != nil || n != 1 {
		t.Fatalf("test %d %v", n, err)
	}
	waitFor(t, log, "open_$test-1_T", "close_$test-1")
	if ev := events(t, log); count(ev, "start") != 1 || count(ev, "open_a_A") != 1 {
		t.Fatalf("events %v", ev)
	}
}

func TestIdle(t *testing.T) {
	h, log := newHost(t, 300*time.Millisecond)
	ctx := context.Background()
	a := h.Instance("a", "a", map[string]string{"label": "A"})
	b := h.Instance("b", "b", map[string]string{"label": "B"})
	a.Catalogs(ctx)
	b.Catalogs(ctx)
	// a keeps being used while b goes idle: only b closes.
	for range 8 {
		time.Sleep(80 * time.Millisecond)
		if _, _, err := a.Catalogs(ctx); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, log, "close_b")
	if ev := events(t, log); slices.Contains(ev, "close_a") || !h.running() {
		t.Fatalf("a closed too: %v", ev)
	}
	// b opens again in the same process.
	b.Catalogs(ctx)
	if ev := events(t, log); count(ev, "open_b_B") != 2 || count(ev, "start") != 1 {
		t.Fatalf("events %v", ev)
	}
	// Once both are idle, the process stops; the next request starts it.
	waitFor(t, log, "close_a", "exit")
	time.Sleep(50 * time.Millisecond)
	if h.running() {
		t.Fatal("process still running")
	}
	if _, _, err := a.Catalogs(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := events(t, log); count(ev, "start") != 2 || count(ev, "open_a_A") != 2 {
		t.Fatalf("events %v", ev)
	}
}

// A held instance stays open past its idle time, and closes after it once
// released.
func TestHold(t *testing.T) {
	h, log := newHost(t, 150*time.Millisecond)
	ctx := context.Background()
	a := h.Instance("a", "a", map[string]string{"label": "A"})
	if _, _, err := a.Catalogs(ctx); err != nil {
		t.Fatal(err)
	}
	release := a.Hold()
	time.Sleep(500 * time.Millisecond)
	if ev := events(t, log); slices.Contains(ev, "close_a") || !h.running() {
		t.Fatalf("held instance closed: %v", ev)
	}
	// A request while held does not end the hold.
	if _, _, err := a.Catalogs(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if ev := events(t, log); slices.Contains(ev, "close_a") {
		t.Fatalf("closed after a request while held: %v", ev)
	}
	release()
	release() // only once
	waitFor(t, log, "close_a", "exit")
}

func TestInfoOnlyStops(t *testing.T) {
	h, log := newHost(t, 200*time.Millisecond)
	if _, err := h.Info(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, log, "exit")
	// The answer stays cached.
	if h.CachedInfo() == nil {
		t.Fatal("info forgotten")
	}
}

func TestSettingsAndRemove(t *testing.T) {
	h, log := newHost(t, 0)
	ctx := context.Background()
	a := h.Instance("a", "a", map[string]string{"label": "A"})
	a.Catalogs(ctx)
	// New settings reopen the instance on its next request.
	if h.Instance("a", "a", map[string]string{"label": "A2"}) != a {
		t.Fatal("not the same instance")
	}
	cats, _, _ := a.Catalogs(ctx)
	if cats[0].Name != "A2" {
		t.Fatalf("catalogs %+v", cats)
	}
	h.Instance("a", "a", map[string]string{"label": "A2"})
	a.Catalogs(ctx)
	if ev := events(t, log); count(ev, "open_a_A2") != 1 {
		t.Fatalf("reopened for the same settings: %v", ev)
	}
	h.Remove("a")
	waitFor(t, log, "close_a", "exit")
	if _, _, err := a.Catalogs(ctx); !source.IsRemote(err) {
		t.Fatalf("removed instance: %v", err)
	}
}

func TestServices(t *testing.T) {
	h, _ := newHost(t, 0)
	ctx := context.Background()
	a := h.Instance("a", "a", map[string]string{"label": "A"})
	name := func() string {
		t.Helper()
		cats, _, err := a.Catalogs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return cats[0].Name
	}
	if n := name(); n != "A" {
		t.Fatalf("without services: %q", n)
	}
	// New services reopen open instances with them.
	h.SetServices(plugin.Services{FlareSolverr: "http://fs/v1"})
	if n := name(); n != "A via http://fs/v1" {
		t.Fatalf("with services: %q", n)
	}
	h.SetServices(plugin.Services{})
	if n := name(); n != "A" {
		t.Fatalf("services removed: %q", n)
	}
}

func TestCancel(t *testing.T) {
	h, log := newHost(t, 0)
	a := h.Instance("a", "a", map[string]string{"label": "A"})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := a.Series(ctx, "slow"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("slow: %v after %s", err, time.Since(start))
	}
	waitFor(t, log, "cancelled")
	// The instance still works.
	if _, err := a.Series(context.Background(), "7"); err != nil {
		t.Fatal(err)
	}
}

func TestCrash(t *testing.T) {
	h, log := newHost(t, 0)
	ctx := context.Background()
	a := h.Instance("a", "a", map[string]string{"label": "A"})
	if _, err := a.Series(ctx, "crash"); !source.IsRemote(err) || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("crash: %v", err)
	}
	// An early exit backs off before starting again.
	time.Sleep(50 * time.Millisecond)
	if _, _, err := a.Catalogs(ctx); !source.IsRemote(err) || !strings.Contains(err.Error(), "retrying") {
		t.Fatalf("right after crash: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, _, err := a.Catalogs(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := events(t, log); count(ev, "start") != 2 || count(ev, "open_a_A") != 2 {
		t.Fatalf("events %v", ev)
	}
}

func TestBadCommand(t *testing.T) {
	h := New("x", Config{Command: filepath.Join(t.TempDir(), "missing")})
	defer h.Close()
	in := h.Instance("a", "a", nil)
	if _, _, err := in.Catalogs(context.Background()); !source.IsRemote(err) {
		t.Fatalf("missing command: %v", err)
	}
}
