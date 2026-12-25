package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

// fakeChapters is the number of chapters of the fake series, from ID 11.
var fakeChapters atomic.Int32

// fakeBroken makes the pages of this chapter number fail with 500: only
// page fakeBrokenPage (from 0), or all of them when it is -1.
var fakeBroken, fakeBrokenPage atomic.Int32

// fakeSlow delays every page, to catch a job while it runs.
var fakeSlow atomic.Bool

// fakeHits counts the requests of each page, by "chapter/page".
var fakeHits sync.Map

// fakeSuwayomi serves series 7 with chapters 11 and 12 (or as many as
// fakeChapters says) of two pages each.
func fakeSuwayomi(t *testing.T) *httptest.Server {
	t.Helper()
	fakeChapters.Store(2)
	fakeBroken.Store(0)
	fakeBrokenPage.Store(-1)
	fakeHits.Clear()
	fakeSlow.Store(false)
	page := pngBytes(t, 3, 5)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/graphql", func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "me" || p != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		q := req.Query
		reply := func(data string) { io.WriteString(w, `{"data":`+data+`}`) }
		switch {
		case strings.Contains(q, "sources {"):
			reply(`{"sources":{"nodes":[{"id":"111","displayName":"站 (ZH)","lang":"zh","supportsLatest":true}]},"categories":{"nodes":[{"id":0,"name":"Default","order":0}]}}`)
		case strings.Contains(q, "inLibrary: true"):
			reply(`{"mangas":{"nodes":[{"id":7,"title":"勇者","genre":["冒險"],"status":"ONGOING","inLibrary":true,"categories":{"nodes":[]}}]}}`)
		case strings.Contains(q, "manga(id"):
			var nodes []string
			for n := int(fakeChapters.Load()); n >= 1; n-- {
				nodes = append(nodes, fmt.Sprintf(`{"id":%d,"name":"第%d話","chapterNumber":%d,"sourceOrder":%d,"uploadDate":"0"}`, 10+n, n, n, n))
			}
			reply(`{"manga":{"id":7,"title":"勇者","author":"作者","genre":["冒險"],"status":"ONGOING","description":"簡介",
				"realUrl":"https://example.com/7","initialized":true,"chapters":{"nodes":[` + strings.Join(nodes, ",") + `]}}}`)
		case strings.Contains(q, "fetchChapterPages"):
			id := int(req.Variables["id"].(float64))
			n := strconv.Itoa(id - 10)
			reply(`{"fetchChapterPages":{"pages":["/api/v1/manga/7/chapter/` + n + `/page/0","/api/v1/manga/7/chapter/` + n + `/page/1"],"chapter":{"mangaId":7}}}`)
		case strings.Contains(q, "fetchMangaAndChapters"):
			reply(`{"fetchMangaAndChapters":{"clientMutationId":null}}`)
		default:
			t.Errorf("unexpected query %s", q)
		}
	})
	mux.HandleFunc("GET /api/v1/manga/7/chapter/{n}/page/{p}", func(w http.ResponseWriter, r *http.Request) {
		if fakeSlow.Load() {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
		c, _ := fakeHits.LoadOrStore(r.PathValue("n")+"/"+r.PathValue("p"), new(atomic.Int32))
		c.(*atomic.Int32).Add(1)
		p, _ := strconv.Atoi(r.PathValue("p"))
		if n, _ := strconv.Atoi(r.PathValue("n")); n == int(fakeBroken.Load()) && (fakeBrokenPage.Load() < 0 || p == int(fakeBrokenPage.Load())) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/v1/manga/7/thumbnail", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(page)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestRemoteAPI(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)

	// ---- configuration: passwords never go back to the browser ----
	var cfg configResponse
	e.json("GET", "/api/config", nil, &cfg)
	cfg.Sources = []config.Source{suwa("home", "家裡", fake.URL, true)}
	if resp := e.json("PUT", "/api/config", cfg.Config, &cfg); resp.StatusCode != 200 {
		t.Fatalf("put config: %d", resp.StatusCode)
	}
	if cfg.Sources[0].Settings["password"] != keepPassword {
		t.Fatalf("password returned: %q", cfg.Sources[0].Settings["password"])
	}
	// Saving the masked value keeps the stored password.
	cfg.Sources[0].Name = "家裡的伺服器"
	e.json("PUT", "/api/config", cfg.Config, &cfg)
	stored, _ := config.Load(filepath.Join(e.data, "config.json"))
	if stored.Sources[0].Settings["password"] != "secret" || stored.Sources[0].Name != "家裡的伺服器" {
		t.Fatalf("stored %+v", stored.Sources[0])
	}
	bad := cfg.Config
	bad.Sources = []config.Source{suwa("Bad ID", "x", fake.URL, false)}
	if resp := e.json("PUT", "/api/config", bad, nil); resp.StatusCode != 400 {
		t.Fatalf("bad source: %d", resp.StatusCode)
	}

	// /api/sources edits only the list; a config body without "sources"
	// keeps it.
	var srcs []config.Source
	e.json("GET", "/api/sources", nil, &srcs)
	if len(srcs) != 1 || srcs[0].Settings["password"] != keepPassword {
		t.Fatalf("sources %+v", srcs)
	}
	srcs = append(srcs, suwa("second", "第二台", fake.URL, false))
	if resp := e.json("PUT", "/api/sources", srcs, &srcs); resp.StatusCode != 200 || len(srcs) != 2 {
		t.Fatalf("put sources: %d %+v", resp.StatusCode, srcs)
	}
	if resp := e.json("PUT", "/api/config", map[string]any{"novel": cfg.Novel, "comic": cfg.Comic, "listen": cfg.Listen, "maxUploadMB": 512}, nil); resp.StatusCode != 200 {
		t.Fatalf("put config without sources: %d", resp.StatusCode)
	}
	stored, _ = config.Load(filepath.Join(e.data, "config.json"))
	if len(stored.Sources) != 2 || stored.Sources[0].Settings["password"] != "secret" || stored.MaxUploadMB != 512 {
		t.Fatalf("stored %+v", stored)
	}
	if resp := e.json("PUT", "/api/sources", srcs[:1], &srcs); resp.StatusCode != 200 || len(srcs) != 1 {
		t.Fatalf("remove source: %d %+v", resp.StatusCode, srcs)
	}
	if resp := e.json("PUT", "/api/sources", []config.Source{srcs[0], srcs[0]}, nil); resp.StatusCode != 400 {
		t.Fatalf("duplicate id: %d", resp.StatusCode)
	}
	// Testing a source uses the stored password for the masked value.
	var counts map[string]int
	if resp := e.json("POST", "/api/sources/test", srcs[0], &counts); resp.StatusCode != 200 || counts["catalogs"] == 0 {
		t.Fatalf("test source: %d %v", resp.StatusCode, counts)
	}
	if resp := e.json("POST", "/api/sources/test", suwa("x", "x", "http://127.0.0.1:1", false), nil); resp.StatusCode != 502 {
		t.Fatalf("unreachable source: %d", resp.StatusCode)
	}

	// Testing a FlareSolverr address, which must include its /v1.
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			io.WriteString(w, `{"error":"Method not allowed."}`)
			return
		}
		io.WriteString(w, `{"status":"ok","solution":{"userAgent":"Browser/1","response":"Example Domain"}}`)
	}))
	defer fs.Close()
	for addr, want := range map[string]int{fs.URL + "/v1": 200, fs.URL: 502, "http://127.0.0.1:1/v1": 502, "localhost:8191": 400, "": 400} {
		if resp := e.json("POST", "/api/flaresolverr/test", map[string]string{"url": addr}, nil); resp.StatusCode != want {
			t.Errorf("test flaresolverr %q: %d, want %d", addr, resp.StatusCode, want)
		}
	}

	var remotes []remoteInfo
	e.json("GET", "/api/remotes", nil, &remotes)
	if len(remotes) != 1 || remotes[0].ID != "home" {
		t.Fatalf("remotes %+v", remotes)
	}
	if resp := e.do("GET", "/api/remote/nope/catalogs", nil, nil, nil); resp.StatusCode != 404 {
		t.Fatalf("unknown source: %d", resp.StatusCode)
	}

	// ---- browsing ----
	var cats struct {
		Catalogs   []map[string]any `json:"catalogs"`
		Categories []map[string]any `json:"categories"`
	}
	e.json("GET", "/api/remote/home/catalogs", nil, &cats)
	if len(cats.Catalogs) != 1 || len(cats.Categories) != 1 {
		t.Fatalf("catalogs %+v", cats)
	}
	var browse struct {
		Items []browseItem `json:"items"`
	}
	e.json("GET", "/api/remote/home/browse?mode=library", nil, &browse)
	if len(browse.Items) != 1 || browse.Items[0].ID != "7" || browse.Items[0].Local != "" {
		t.Fatalf("browse %+v", browse)
	}
	if resp := e.do("GET", "/api/remote/home/browse?mode=zzz", nil, nil, nil); resp.StatusCode != 400 {
		t.Fatalf("bad mode: %d", resp.StatusCode)
	}

	// ---- reading ----
	var ser remoteSeriesResponse
	e.json("GET", "/api/remote/home/series/7", nil, &ser)
	if ser.Name != "勇者" || len(ser.Chapters) != 2 || ser.Chapters[0].ID != "11" || ser.Progress != nil || ser.Local != "" {
		t.Fatalf("series %+v", ser)
	}
	var ch struct {
		Title string           `json:"title"`
		Mode  string           `json:"mode"`
		Pages []library.Page   `json:"pages"`
		Prev  *library.UnitRef `json:"prev"`
		Next  *library.UnitRef `json:"next"`
	}
	e.json("GET", "/api/remote/home/series/7/chapter/11", nil, &ch)
	if ch.Title != "第1話" || ch.Mode != "remote" || len(ch.Pages) != 2 || ch.Prev != nil || ch.Next == nil || ch.Next.Unit != "12" {
		t.Fatalf("chapter %+v", ch)
	}
	if resp := e.do("GET", "/api/remote/home/series/7/chapter/99", nil, nil, nil); resp.StatusCode != 404 {
		t.Fatalf("missing chapter: %d", resp.StatusCode)
	}
	resp := e.do("GET", "/api/remote/home/series/7/chapter/11/1", nil, nil, nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("page: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp := e.do("GET", "/api/remote/home/series/7/cover", nil, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("cover: %d", resp.StatusCode)
	}

	var prog progressView
	e.json("PUT", "/api/remote/home/series/7/progress", library.ProgressUpdate{Book: "-", Unit: "11", Page: 1, Finished: true}, &prog)
	if prog.Unit != "11" || prog.Page != 1 || len(prog.Finished["-"]) != 1 {
		t.Fatalf("progress %+v", prog)
	}
	if _, err := os.Stat(filepath.Join(e.data, "online", "home", "7.json")); err != nil {
		t.Fatal(err)
	}
	e.json("PUT", "/api/remote/home/series/7/view", map[string]string{"viewMode": "webtoon"}, nil)
	if resp := e.json("PUT", "/api/remote/home/series/7/view", map[string]string{"viewMode": "x"}, nil); resp.StatusCode != 400 {
		t.Fatalf("bad view: %d", resp.StatusCode)
	}
	e.json("PUT", "/api/remote/home/series/7/finished", map[string]any{"unit": "12", "finished": true}, nil)
	e.json("GET", "/api/remote/home/series/7", nil, &ser)
	if !ser.Chapters[0].Finished || !ser.Chapters[1].Finished || ser.ViewMode != "webtoon" || ser.Progress.Page != 1 {
		t.Fatalf("series after reading %+v", ser)
	}
	var recent []historyItem
	e.json("GET", "/api/history", nil, &recent)
	if len(recent) != 1 || recent[0].Name != "勇者" || recent[0].UnitTitle != "第1話" || recent[0].SourceName == "" {
		t.Fatalf("recent %+v", recent)
	}
	// An ID that is no file name is kept under a hash of it.
	if resp := e.json("PUT", "/api/remote/home/series/..%2Fx/progress", library.ProgressUpdate{Unit: "1"}, nil); resp.StatusCode != 200 {
		t.Fatalf("odd series id: %d", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(e.data, "online", "home", idFile("../x")+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.data, "online", "x.json")); err == nil {
		t.Fatal("progress written out of its folder")
	}

	// ---- downloading ----
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Folder: "勇者:下載", Chapters: []string{"11", "12"}}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	if job.Local != "勇者%3A下載" || job.Total != 2 {
		t.Fatalf("job %+v", job)
	}
	waitJob(t, e, job.ID)
	var local library.Series
	e.json("GET", "/api/series/"+seg(job.Local), nil, &local)
	if o := local.Books[0].Origin; o == nil || o.Source != "home" || o.ID != "7" || !local.HasCover {
		t.Fatalf("local %+v", local)
	}
	units := local.Books[0].Units
	if len(units) != 2 || units[0].ID != "第1話.cbz" || units[1].ID != "第2話.cbz" {
		t.Fatalf("units %+v", units)
	}
	var chapter struct {
		Pages []library.Page `json:"pages"`
	}
	e.json("GET", "/api/comic/"+seg(job.Local, "-", "第1話.cbz"), nil, &chapter)
	if len(chapter.Pages) != 2 || chapter.Pages[0].Name != "001.png" || chapter.Pages[0].W != 3 {
		t.Fatalf("downloaded pages %+v", chapter.Pages)
	}
	e.json("GET", "/api/remote/home/series/7", nil, &ser)
	if ser.Local != job.Local || ser.Chapters[1].Downloaded != "-/第2話.cbz" {
		t.Fatalf("series after download %+v", ser)
	}
	e.json("GET", "/api/remote/home/browse?mode=library", nil, &browse)
	if browse.Items[0].Local != job.Local {
		t.Fatalf("browse local %+v", browse.Items[0])
	}
	// Everything is downloaded already.
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}}, nil); resp.StatusCode != 400 {
		t.Fatalf("download again: %d", resp.StatusCode)
	}
	// A deleted unit can be downloaded again into the same series.
	e.do("DELETE", "/api/comic/"+seg(job.Local, "-", "第1話.cbz"), nil, nil, nil)
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11", "12"}}, &job)
	if job.Total != 1 {
		t.Fatalf("redownload job %+v", job)
	}
	waitJob(t, e, job.ID)
}

func waitJob(t *testing.T, e *env, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var jobs []Job
		e.json("GET", "/api/downloads", nil, &jobs)
		for _, j := range jobs {
			if j.ID != id {
				continue
			}
			switch j.State {
			case "done":
				return
			case "failed", "cancelled":
				t.Fatalf("job %+v", j)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("download did not finish")
}
