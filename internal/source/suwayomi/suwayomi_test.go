package suwayomi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kinabcd/lorek/pkg/source"
)

// fakeServer answers the GraphQL operations used by Source with canned data.
func fakeServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var refreshed atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/graphql", func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "me" || p != "pw" {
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
			reply(`{"sources":{"nodes":[{"id":"0","displayName":"Local source","lang":"localsourcelang"},
				{"id":"111","displayName":"拷贝漫画 (ZH)","lang":"zh","isNsfw":false,"supportsLatest":true}]},
				"categories":{"nodes":[{"id":1,"name":"完結","order":1},{"id":0,"name":"Default","order":0}]}}`)
		case strings.Contains(q, "inLibrary: true"):
			reply(`{"mangas":{"nodes":[
				{"id":1,"title":"甲","author":"A, B","artist":"B","genre":["奇幻"],"status":"COMPLETED","inLibrary":true,"categories":{"nodes":[{"id":1}]}},
				{"id":2,"title":"乙","author":null,"genre":[],"status":"ONGOING","inLibrary":true,"categories":{"nodes":[]}}]}}`)
		case strings.Contains(q, "fetchSourceManga"):
			if req.Variables["type"] != "SEARCH" || req.Variables["query"] != "勇者" || req.Variables["source"] != "111" {
				t.Errorf("fetchSourceManga vars %v", req.Variables)
			}
			reply(`{"fetchSourceManga":{"hasNextPage":true,"mangas":[{"id":7,"title":"勇者","genre":[],"status":"UNKNOWN","inLibrary":false}]}}`)
		case strings.Contains(q, "fetchMangaAndChapters"):
			refreshed.Add(1)
			reply(`{"fetchMangaAndChapters":{"clientMutationId":null}}`)
		case strings.Contains(q, "manga(id"):
			id := req.Variables["id"].(float64)
			if id == 404 {
				io.WriteString(w, `{"errors":[{"message":"Manga not found"}]}`)
				return
			}
			chapters := `[{"id":12,"name":"第2話","chapterNumber":2,"sourceOrder":2,"uploadDate":"1772899200000"},
				{"id":11,"name":"第1話","chapterNumber":1,"sourceOrder":1,"uploadDate":"0","scanlator":"漢化組"}]`
			init := "true"
			if refreshed.Load() == 0 && id == 7 {
				chapters, init = "[]", "false"
			}
			reply(`{"manga":{"id":` + jsonNum(id) + `,"title":"勇者","author":"作者","genre":["冒險"],"status":"ONGOING",
				"description":" 簡介 ","realUrl":"https://example.com/7","initialized":` + init + `,"chapters":{"nodes":` + chapters + `}}}`)
		case strings.Contains(q, "fetchChapterPages"):
			reply(`{"fetchChapterPages":{"pages":["/api/v1/manga/7/chapter/1/page/0","/api/v1/manga/7/chapter/1/page/1"],"chapter":{"mangaId":7}}}`)
		default:
			t.Errorf("unexpected query %s", q)
		}
	})
	mux.HandleFunc("GET /api/v1/manga/7/chapter/1/page/{n}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		io.WriteString(w, "page"+r.PathValue("n"))
	})
	mux.HandleFunc("GET /api/v1/manga/7/thumbnail", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpg")
		io.WriteString(w, "thumb")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &refreshed
}

func jsonNum(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func TestSource(t *testing.T) {
	srv, refreshed := fakeServer(t)
	ctx := context.Background()

	bad, _ := New("x", "x", srv.URL+"/", "me", "wrong")
	if _, _, err := bad.Catalogs(ctx); err == nil || !source.IsRemote(err) || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("wrong password: %v", err)
	}

	s, err := New("home", "家裡", srv.URL+"/", "me", "pw")
	if err != nil {
		t.Fatal(err)
	}
	cats, categories, err := s.Catalogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != 1 || cats[0].ID != "111" || !cats[0].Latest {
		t.Fatalf("catalogs %+v", cats)
	}
	if len(categories) != 2 || categories[0].Name != "Default" {
		t.Fatalf("categories %+v", categories)
	}

	all, more, err := s.Browse(ctx, source.BrowseRequest{Mode: source.BrowseLibrary})
	if err != nil || more || len(all) != 2 {
		t.Fatalf("library %v %v %v", all, more, err)
	}
	if a := all[0]; a.Status != "completed" || strings.Join(a.Authors, ",") != "A,B" || !a.InLibrary {
		t.Fatalf("item %+v", a)
	}
	def, _, _ := s.Browse(ctx, source.BrowseRequest{Mode: source.BrowseLibrary, Category: "0"})
	done, _, _ := s.Browse(ctx, source.BrowseRequest{Mode: source.BrowseLibrary, Category: "1"})
	if len(def) != 1 || def[0].Name != "乙" || len(done) != 1 || done[0].Name != "甲" {
		t.Fatalf("categories: %v %v", def, done)
	}

	found, more, err := s.Browse(ctx, source.BrowseRequest{Mode: source.BrowseSearch, Catalog: "111", Query: "勇者", Page: 1})
	if err != nil || !more || len(found) != 1 || found[0].ID != "7" {
		t.Fatalf("search %v %v %v", found, more, err)
	}
	if _, _, err := s.Browse(ctx, source.BrowseRequest{Mode: "nope"}); !errors.Is(err, source.ErrInvalid) {
		t.Fatalf("bad mode: %v", err)
	}

	// An uninitialized series is fetched from the site when opened.
	d, err := s.Series(ctx, "7")
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Load() != 1 {
		t.Fatalf("refreshed %d times", refreshed.Load())
	}
	units := d.Books[0].Units
	if d.Summary != "簡介" || d.URL != "https://example.com/7" || len(units) != 2 || units[0].Title != "第1話" || units[0].Group != "漢化組" {
		t.Fatalf("detail %+v", d)
	}
	if units[1].Uploaded.IsZero() || !units[0].Uploaded.IsZero() {
		t.Fatalf("upload dates %v %v", units[0].Uploaded, units[1].Uploaded)
	}
	if _, err := s.Series(ctx, "404"); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := s.Series(ctx, "abc"); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}

	pages, err := s.Pages(ctx, "7", Book, "11")
	if err != nil || len(pages) != 2 || pages[1].Name != "002" {
		t.Fatalf("pages %v %v", pages, err)
	}
	rc, ct, err := s.OpenPage(ctx, "7", Book, "11", 1)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "page1" || ct != "image/webp" {
		t.Fatalf("page %q %q", b, ct)
	}
	if _, _, err := s.OpenPage(ctx, "7", Book, "11", 2); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("page out of range: %v", err)
	}
	// The chapter belongs to series 7, not 8.
	if _, err := s.Pages(ctx, "8", Book, "11"); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("wrong series: %v", err)
	}
	rc, ct, err = s.Cover(ctx, "7")
	if err != nil || ct != "image/jpeg" {
		t.Fatalf("cover %q %v", ct, err)
	}
	rc.Close()
	if _, err := s.Article(ctx, "7", Book, "11"); !errors.Is(err, source.ErrWrongKind) {
		t.Fatalf("article: %v", err)
	}
}

// TestLive runs against a real server, for example
// LOREK_SUWAYOMI=http://localhost:4567 go test -run Live ./internal/source/suwayomi
func TestLive(t *testing.T) {
	base := os.Getenv("LOREK_SUWAYOMI")
	if base == "" {
		t.Skip("LOREK_SUWAYOMI not set")
	}
	ctx := context.Background()
	s, err := New("live", "live", base, os.Getenv("LOREK_SUWAYOMI_USER"), os.Getenv("LOREK_SUWAYOMI_PASS"))
	if err != nil {
		t.Fatal(err)
	}
	cats, categories, err := s.Catalogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d catalogs, categories %v", len(cats), categories)
	lib, _, err := s.Browse(ctx, source.BrowseRequest{Mode: source.BrowseLibrary})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("library: %d series", len(lib))
	if len(lib) == 0 {
		return
	}
	d, err := s.Series(ctx, lib[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	units := d.Books[0].Units
	t.Logf("%s: %d chapters, status %s, tags %v", d.Name, len(units), d.Status, d.Tags)
	if len(units) == 0 {
		return
	}
	u := units[len(units)-1]
	pages, err := s.Pages(ctx, d.ID, Book, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	rc, ct, err := s.OpenPage(ctx, d.ID, Book, u.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := io.Copy(io.Discard, rc)
	rc.Close()
	t.Logf("%s: %d pages, first page %s %d bytes", u.Title, len(pages), ct, n)
}
