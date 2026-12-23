package server

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// fakeComicsPlugin serves comic "c1" in two books, as no real source does
// yet. With setting books=3 there is a third book.
var fakeComicsPlugin = plugin.Plugin{
	Name: "FakeComics",
	Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
		return fakeComics{third: settings["books"] == "3"}, nil
	},
	// Suggest offers the counts of books; Fields adds a choice with three.
	Suggest: func(ctx context.Context, key, query string, settings map[string]string) ([]plugin.Option, error) {
		var out []plugin.Option
		for _, o := range []plugin.Option{{Value: "2", Label: "兩本"}, {Value: "3", Label: "三本", Detail: "多一本"}} {
			if key == "books" && (strings.Contains(o.Value, query) || strings.Contains(o.Label, query)) {
				out = append(out, o)
			}
		}
		return out, nil
	},
	Fields: func(ctx context.Context, settings map[string]string) ([]plugin.Field, error) {
		if settings["books"] != "3" {
			return nil, nil
		}
		return []plugin.Field{
			{Key: "pref.order", Label: "順序", Type: plugin.FieldSelect, Default: "new", Options: []plugin.Option{{Value: "new", Label: "新到舊"}, {Value: "old", Label: "舊到新"}}},
			{Key: "pref.token", Label: "權杖", Type: plugin.FieldPassword},
			{Key: "pref.login", Label: "登入", Type: plugin.FieldPassword},
		}, nil
	},
	Secrets: []string{"pref.login"}, // not pref.token
}

type fakeComics struct{ third bool }

func (fakeComics) Info() source.Info { return source.Info{} }
func (fakeComics) Catalogs(ctx context.Context) ([]source.Catalog, []source.Category, error) {
	return nil, nil, nil
}
func (fakeComics) Browse(ctx context.Context, req source.BrowseRequest) ([]source.Item, bool, error) {
	return nil, false, nil
}
func (fakeComics) Refresh(ctx context.Context, id string) error { return nil }

// A series and a chapter whose IDs are no file names: a source may use any
// string, such as one carrying a URL.
const oddSeries = "42~L2cvNDUwNzY3Lw"

var oddUnit = strings.Repeat("L2FwaS92Mi9", 8)

func (f fakeComics) Series(ctx context.Context, id string) (*source.SeriesDetail, error) {
	if id == oddSeries {
		return &source.SeriesDetail{
			SeriesSummary: source.SeriesSummary{ID: id, Kind: source.KindComic, Name: "奇怪的ID", Authors: []string{}, Tags: []string{}, Status: "ongoing"},
			Books:         []source.Book{{ID: "-", Title: "-", Units: []source.Unit{{ID: oddUnit, Title: "第1話"}}}},
		}, nil
	}
	if id != "c1" {
		return nil, source.ErrNotFound
	}
	d := &source.SeriesDetail{
		SeriesSummary: source.SeriesSummary{ID: "c1", Kind: source.KindComic, Name: "多本漫畫", Authors: []string{}, Tags: []string{}, Status: "ongoing"},
		Books: []source.Book{
			{ID: "b1", Title: "第一本", Units: []source.Unit{{ID: "c11", Title: "第1話"}, {ID: "c12", Title: "第2話"}}},
			{ID: "b2", Title: "第二本", Units: []source.Unit{{ID: "c21", Title: "第1話"}}},
		},
	}
	if f.third {
		d.Books = append(d.Books, source.Book{ID: "b3", Title: "第三本", Units: []source.Unit{{ID: "c31", Title: "第1話"}}})
	}
	return d, nil
}
func (fakeComics) Cover(ctx context.Context, id string) (io.ReadCloser, string, error) {
	return nil, "", source.ErrNotFound
}
func (fakeComics) Article(ctx context.Context, sid, bid, uid string) (string, error) {
	return "", source.ErrWrongKind
}
func (fakeComics) Pages(ctx context.Context, sid, bid, uid string) ([]source.Page, error) {
	return make([]source.Page, 2), nil
}
func (fakeComics) OpenPage(ctx context.Context, sid, bid, uid string, i int) (io.ReadCloser, string, error) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 3))); err != nil {
		return nil, "", err
	}
	return io.NopCloser(&b), "image/png", nil
}
func (fakeComics) Asset(ctx context.Context, sid, bid, uid, path string) (io.ReadCloser, string, error) {
	return nil, "", source.ErrWrongKind
}

// A comic of several books is kept like a novel: the series follows it,
// and each book gets its book on the shelf.
func TestRemoteComicBooks(t *testing.T) {
	updatePause = 0
	e := newEnv(t)
	sources := func(settings map[string]string) {
		t.Helper()
		if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "cm", Type: "comics", Name: "漫畫站", Settings: settings}}, nil); resp.StatusCode != 200 {
			t.Fatalf("sources: %d", resp.StatusCode)
		}
	}
	sources(nil)
	base := "/api/remote/cm/series/c1"

	// Putting it on the shelf makes an empty series following it.
	var ls *library.Series
	if resp := e.json("POST", base+"/add", addRequest{Folder: "線上漫畫"}, &ls); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if ls.Type != library.KindComic || len(ls.Books) != 0 || ls.FollowOf("cm", "c1") == nil {
		t.Fatalf("added %+v", ls)
	}
	sid := seg(ls.ID)

	// A book gets its bookshelf book with its first downloaded chapter.
	var dl downloadResponse
	if resp := e.json("POST", base+"/download", downloadRequest{Chapters: []string{"c21"}}, &dl); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, dl.ID)
	ls, _ = e.lib.Series(ls.ID)
	b := ls.OriginBook("cm", "c1", "b2")
	if len(ls.Books) != 1 || b == nil || b.ID != "第二本" || b.Type != library.KindComic || fileUnits(b) != 1 {
		t.Fatalf("books %+v", ls.Books)
	}

	// The follow finds the new book; the first, known before and not on
	// the shelf, stays away.
	sources(map[string]string{"books": "3"})
	var res struct {
		checkResult
	}
	if resp := e.json("POST", "/api/series/"+sid+"/follows/cm/c1", nil, &res); resp.StatusCode != 200 || res.New != 1 || len(res.Jobs) != 1 {
		t.Fatalf("check: %d %+v", resp.StatusCode, res)
	}
	waitJob(t, e, res.Job.ID)
	ls, _ = e.lib.Series(ls.ID)
	if b := ls.OriginBook("cm", "c1", "b3"); len(ls.Books) != 2 || b == nil || fileUnits(b) != 1 {
		t.Fatalf("books %+v", ls.Books)
	}

	// A bookshelf book is linked to one of the books.
	if resp := e.json("POST", "/api/series/"+sid+"/books", map[string]string{"name": "手動"}, nil); resp.StatusCode != 200 {
		t.Fatalf("new book: %d", resp.StatusCode)
	}
	origin := "/api/series/" + sid + "/books/" + seg("手動") + "/origin"
	if resp := e.json("POST", origin+"?dry=1", relinkRequest{Source: "cm", ID: "c1"}, nil); resp.StatusCode != 400 {
		t.Fatalf("relink without a book: %d", resp.StatusCode)
	}
	if resp := e.json("POST", origin, relinkRequest{Source: "cm", ID: "c1", Book: "b2"}, nil); resp.StatusCode != 409 {
		t.Fatalf("relink to a linked book: %d", resp.StatusCode)
	}
	var rl relinkResult
	if resp := e.json("POST", origin, relinkRequest{Source: "cm", ID: "c1", Book: "b1"}, &rl); resp.StatusCode != 200 || rl.Chapters != 2 {
		t.Fatalf("relink: %d %+v", resp.StatusCode, rl)
	}
	if b := rl.Series.FindBook("手動"); b.Origin == nil || b.Origin.Book != "b1" {
		t.Fatalf("relinked %+v", b)
	}

	// A pasted book link makes a new book; one already linked is refused.
	link := map[string]any{"link": remoteRef{Source: "cm", ID: "c1", Book: "b1"}}
	if resp := e.json("POST", "/api/series/"+sid+"/books", link, nil); resp.StatusCode != 409 {
		t.Fatalf("link a linked book: %d", resp.StatusCode)
	}
	e.json("DELETE", origin, nil, nil)
	var after library.Series
	if resp := e.json("POST", "/api/series/"+sid+"/books", link, &after); resp.StatusCode != 200 {
		t.Fatalf("linked book: %d", resp.StatusCode)
	}
	if b := after.FindBook("第一本"); b == nil || b.Type != library.KindComic || b.Origin == nil || b.Origin.Book != "b1" || len(b.Units) != 2 {
		t.Fatalf("linked book %+v", after.Books)
	}
}

// Put on the bookshelf with all its books, each book gets a book there
// right away, its chapters online.
func TestRemoteComicAllBooks(t *testing.T) {
	e := newEnv(t)
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "cm", Type: "comics", Name: "漫畫站"}}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	base := "/api/remote/cm/series/c1"
	var ls *library.Series
	if resp := e.json("POST", base+"/add", addRequest{Folder: "線上漫畫", Books: true}, &ls); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if len(ls.Books) != 2 || ls.FollowOf("cm", "c1") == nil {
		t.Fatalf("books %+v", ls.Books)
	}
	for _, want := range []struct{ rbook, title string }{{"b1", "第一本"}, {"b2", "第二本"}} {
		b := ls.OriginBook("cm", "c1", want.rbook)
		if b == nil || b.ID != want.title || b.Type != library.KindComic || fileUnits(b) != 0 || len(b.Units) == 0 {
			t.Fatalf("book %s: %+v", want.rbook, b)
		}
	}
	var ser remoteSeriesResponse
	e.json("GET", base, nil, &ser)
	if ser.Local != ls.ID || len(ser.Books) != 2 || ser.Books[0].Local != "第一本" || ser.Books[1].Local != "第二本" {
		t.Fatalf("remote %+v", ser.Books)
	}
}

// IDs that are no file names keep their progress and pages under hashes.
func TestRemoteOddIDs(t *testing.T) {
	if idFile("7") != "7" || idFile("") != "" || idFile(oddSeries) == oddSeries || !strings.HasPrefix(idFile(oddUnit), "~") {
		t.Fatalf("idFile: %q %q", idFile(oddSeries), idFile(oddUnit))
	}
	e := newEnv(t)
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "cm", Type: "comics", Name: "漫畫站"}}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	base := "/api/remote/cm/series/" + url.PathEscape(oddSeries)
	if resp := e.do("GET", base+"/chapter/"+oddUnit+"/0", nil, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("page: %d", resp.StatusCode)
	}
	var prog progressView
	if resp := e.json("PUT", base+"/progress", library.ProgressUpdate{Book: "-", Unit: oddUnit, Page: 1}, &prog); resp.StatusCode != 200 || prog.Unit != oddUnit {
		t.Fatalf("progress: %d %+v", resp.StatusCode, prog)
	}
	if _, err := os.Stat(filepath.Join(e.data, "online", "cm", idFile(oddSeries)+".json")); err != nil {
		t.Fatal(err)
	}
	var job Job
	if resp := e.json("POST", base+"/download", downloadRequest{Folder: "奇怪的ID", All: true}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	var local library.Series
	e.json("GET", "/api/series/"+seg(job.Local), nil, &local)
	if len(local.Books) != 1 || fileUnits(&local.Books[0]) != 1 {
		t.Fatalf("local %+v", local.Books)
	}
	if o := local.Books[0].Origin; o == nil || o.ID != oddSeries || o.Units[oddUnit] == "" {
		t.Fatalf("origin %+v", local.Books[0].Origin)
	}
}

// A job queued for a book that was then linked to another work does not
// put its chapters there: they would be no chapters of that work.
func TestJobBookSwitched(t *testing.T) {
	e := newEnv(t)
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "cm", Type: "comics", Name: "漫畫站"}}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	var ls *library.Series
	if resp := e.json("POST", "/api/remote/cm/series/"+url.PathEscape(oddSeries)+"/add", addRequest{Folder: "換來源", Books: true}, &ls); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	j := &Job{Source: "cm", Series: oddSeries, Local: ls.ID, Kind: source.KindComic, book: source.OnlineBook}
	if bid, err := e.s.jobBook(j); err != nil || bid != source.OnlineBook {
		t.Fatalf("linked: %q %v", bid, err)
	}

	// The book now downloads from another work, and the series follows
	// that one instead.
	if _, err := e.lib.Unfollow(ls.ID, "cm", oddSeries); err != nil {
		t.Fatal(err)
	}
	if _, err := e.lib.Link(ls.ID, source.OnlineBook, "cm", "c1", "b1", nil); err != nil {
		t.Fatal(err)
	}
	if bid, err := e.s.jobBook(j); !errors.Is(err, errNoBook) || !permanent(err) {
		t.Fatalf("switched: %q %v", bid, err)
	}
	ls, _ = e.lib.Series(ls.ID)
	if len(ls.Books) != 1 || len(ls.Books[0].Origin.Units) != 0 {
		t.Fatalf("books %+v", ls.Books)
	}
}
