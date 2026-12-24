package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// fakeNovelPlugin serves novel "n1" in two volumes, with an illustration in
// each unit and one more that is gone. With setting volumes=3 each volume
// has one more chapter, and there is a third volume.
var fakeNovelPlugin = plugin.Plugin{
	Name: "FakeNovel",
	Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
		return fakeNovel{third: settings["volumes"] == "3", flaky: settings["flaky"]}, nil
	},
}

// With setting flaky=<dir>, unit 101 has two more images: img/b.png, and
// img/c.png, which fails while <dir>/broken exists. Each image asked for is
// written as a line of <dir>/hits.
type fakeNovel struct {
	third bool
	flaky string
}

func (fakeNovel) Info() source.Info { return source.Info{} }
func (fakeNovel) Catalogs(ctx context.Context) ([]source.Catalog, []source.Category, error) {
	return nil, nil, nil
}
func (fakeNovel) Browse(ctx context.Context, req source.BrowseRequest) ([]source.Item, bool, error) {
	return nil, false, nil
}
func (fakeNovel) Refresh(ctx context.Context, id string) error { return nil }
func (f fakeNovel) Series(ctx context.Context, id string) (*source.SeriesDetail, error) {
	if id != "n1" {
		return nil, source.ErrNotFound
	}
	d := &source.SeriesDetail{
		SeriesSummary: source.SeriesSummary{ID: "n1", Kind: source.KindNovel, Name: "小說", Authors: []string{}, Tags: []string{}, Status: "ongoing"},
		Books: []source.Book{
			{ID: "v1", Title: "第一卷", Units: []source.Unit{{ID: "101", Title: "第1章"}, {ID: "102", Title: "第2章"}}},
			{ID: "v2", Title: "第二卷", Units: []source.Unit{{ID: "201", Title: "第1章"}}},
		},
	}
	if f.third {
		d.Books[0].Units = append(d.Books[0].Units, source.Unit{ID: "103", Title: "第3章"})
		d.Books[1].Units = append(d.Books[1].Units, source.Unit{ID: "202", Title: "第2章"})
		d.Books = append(d.Books, source.Book{ID: "v3", Title: "第三卷", Units: []source.Unit{{ID: "301", Title: "插圖"}, {ID: "302", Title: "後記"}}})
	}
	return d, nil
}
func (fakeNovel) Cover(ctx context.Context, id string) (io.ReadCloser, string, error) {
	return nil, "", source.ErrNotFound
}
func (f fakeNovel) Article(ctx context.Context, sid, bid, uid string) (string, error) {
	md := "# " + bid + "/" + uid + "\n\n![](img/a.png)\n\n![插圖](img/gone.png)\n\n![](https://example.com/x.png)\n"
	if f.flaky != "" && uid == "101" {
		md += "\n![](img/b.png)\n\n![](img/c.png)\n"
	}
	return md, nil
}
func (fakeNovel) Pages(ctx context.Context, sid, bid, uid string) ([]source.Page, error) {
	return nil, source.ErrWrongKind
}
func (fakeNovel) OpenPage(ctx context.Context, sid, bid, uid string, i int) (io.ReadCloser, string, error) {
	return nil, "", source.ErrWrongKind
}
func (f fakeNovel) Asset(ctx context.Context, sid, bid, uid, path string) (io.ReadCloser, string, error) {
	if f.flaky != "" {
		if h, err := os.OpenFile(filepath.Join(f.flaky, "hits"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintln(h, path)
			h.Close()
		}
		switch path {
		case "img/b.png":
			return io.NopCloser(strings.NewReader("png b")), "image/png", nil
		case "img/c.png":
			if _, err := os.Stat(filepath.Join(f.flaky, "broken")); err == nil {
				return nil, "", errors.New("429 Too Many Requests")
			}
			return io.NopCloser(strings.NewReader("png c")), "image/png", nil
		}
	}
	if path != "img/a.png" {
		return nil, "", source.ErrNotFound
	}
	return io.NopCloser(strings.NewReader("png " + bid + "/" + uid)), "image/png", nil
}

func TestRemoteNovel(t *testing.T) {
	e := newEnv(t)
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "nv", Type: "novel", Name: "小說站"}}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	base := "/api/remote/nv/series/n1"

	var ser remoteSeriesResponse
	e.json("GET", base, nil, &ser)
	if ser.Type != source.KindNovel || len(ser.Books) != 2 || ser.Books[1].Title != "第二卷" || len(ser.Chapters) != 3 || ser.Chapters[2].Book != "v2" {
		t.Fatalf("series %+v", ser)
	}

	// Units are found across volumes, with neighbors across them too.
	var a remoteArticleResponse
	e.json("GET", base+"/article/102", nil, &a)
	if a.Book != "v1" || a.Title != "第2章" || !strings.Contains(a.Markdown, "v1/102") || a.Prev.Unit != "101" || a.Next == nil || a.Next.Book != "v2" || a.Next.BookTitle != "第二卷" {
		t.Fatalf("article %+v", a)
	}
	if resp := e.do("GET", base+"/article/999", nil, nil, nil); resp.StatusCode != 404 {
		t.Fatalf("missing unit: %d", resp.StatusCode)
	}
	if resp := e.do("GET", base+"/chapter/101", nil, nil, nil); resp.StatusCode != 400 {
		t.Fatalf("pages of a novel: %d", resp.StatusCode)
	}
	resp := e.do("GET", base+"/asset/v1/101/img/a.png", nil, nil, nil)
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || string(b) != "png v1/101" {
		t.Fatalf("asset: %d %q", resp.StatusCode, b)
	}
	if resp := e.do("GET", base+"/asset/v1/101/nope.png", nil, nil, nil); resp.StatusCode != 404 {
		t.Fatalf("missing asset: %d", resp.StatusCode)
	}

	// Progress and finished units keep their volume.
	var prog progressView
	e.json("PUT", base+"/progress", library.ProgressUpdate{Unit: "201", Position: 0.5, Finished: true}, &prog)
	if prog.Book != "v2" || prog.Position != 0.5 || len(prog.Finished["v2"]) != 1 {
		t.Fatalf("progress %+v", prog)
	}
	e.json("PUT", base+"/finished", map[string]any{"unit": "101", "finished": true}, nil)
	e.json("GET", base, nil, &ser)
	if !ser.Chapters[0].Finished || ser.Chapters[1].Finished || !ser.Chapters[2].Finished {
		t.Fatalf("finished %+v", ser.Chapters)
	}
	var recent []historyItem
	e.json("GET", "/api/history", nil, &recent)
	if len(recent) != 1 || recent[0].Type != source.KindNovel || recent[0].Book != "v2" || recent[0].Name != "小說" || recent[0].Source != "nv" {
		t.Fatalf("recent %+v", recent)
	}

}

func TestRemoteNovelDownload(t *testing.T) {
	e := newEnv(t)
	sources := func(settings map[string]string) {
		t.Helper()
		if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "nv", Type: "novel", Name: "小說站", Settings: settings}}, nil); resp.StatusCode != 200 {
			t.Fatalf("sources: %d", resp.StatusCode)
		}
	}
	sources(nil)
	base := "/api/remote/nv/series/n1"

	// Putting it on the shelf makes an empty series following it.
	var ls *library.Series
	if resp := e.json("POST", base+"/add", addRequest{Folder: "線上小說"}, &ls); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if ls.Type != library.KindNovel || len(ls.Books) != 0 || ls.FollowOf("nv", "n1") == nil || len(ls.Follows) != 1 {
		t.Fatalf("added %+v", ls)
	}
	if resp := e.json("POST", base+"/add", addRequest{Folder: "另一份"}, nil); resp.StatusCode != 409 {
		t.Fatalf("add twice: %d", resp.StatusCode)
	}
	var ser remoteSeriesResponse
	e.json("GET", base, nil, &ser)
	if ser.Local != ls.ID {
		t.Fatalf("local %q", ser.Local)
	}

	// A volume gets its book with its first downloaded chapter.
	var dl downloadResponse
	if resp := e.json("POST", base+"/download", downloadRequest{Chapters: []string{"101"}}, &dl); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	if len(dl.Jobs) != 1 || dl.Name != "小說・第一卷" {
		t.Fatalf("jobs %+v", dl)
	}
	waitJob(t, e, dl.ID)
	ls, _ = e.lib.Series(ls.ID)
	if len(ls.Books) != 1 || ls.Books[0].ID != "第一卷" || ls.Books[0].Origin == nil || ls.Books[0].Origin.Book != "v1" {
		t.Fatalf("books %+v", ls.Books)
	}
	a, err := e.lib.Article(ls.ID, "第一卷", "第1章.md")
	if err != nil {
		t.Fatal(err)
	}
	if a.Markdown != "# v1/101\n\n![](images/第1章-001.png)\n\n\n\n![](https://example.com/x.png)\n" {
		t.Fatalf("markdown %q", a.Markdown)
	}
	pf, err := e.lib.OpenAsset(ls.ID, "第一卷", "images/第1章-001.png")
	if err != nil {
		t.Fatal(err)
	}
	img, _ := io.ReadAll(pf)
	pf.Close()
	if string(img) != "png v1/101" {
		t.Fatalf("image %q", img)
	}
	e.json("GET", base, nil, &ser)
	if ser.Chapters[0].Downloaded != "第一卷/第1章.md" || ser.Chapters[1].Downloaded != "" || ser.Chapters[2].Downloaded != "" {
		t.Fatalf("downloaded %+v", ser.Chapters)
	}
	if resp := e.json("POST", base+"/download", downloadRequest{Chapters: []string{"101"}}, nil); resp.StatusCode != 400 {
		t.Fatalf("again: %d", resp.StatusCode)
	}

	// The source adds a chapter to each volume and a third volume.
	sources(map[string]string{"volumes": "3"})

	// Checking a book looks only for its new chapters.
	var res struct {
		checkResult
		Info updateInfo `json:"info"`
	}
	if resp := e.json("POST", "/api/series/"+ls.ID+"/books/第一卷/update", nil, &res); resp.StatusCode != 200 {
		t.Fatalf("check book: %d", resp.StatusCode)
	}
	if res.New != 1 || len(res.Jobs) != 1 || res.Job.Total != 1 {
		t.Fatalf("check book %+v", res)
	}
	waitJob(t, e, res.Job.ID)

	// The series check finds the new volume: a new book with all of it.
	// The second volume, known before and not on the shelf, stays away.
	var info []updateInfo
	e.json("GET", "/api/series/"+ls.ID+"/updates", nil, &info)
	if len(info) != 2 || info[0].Book != "" || info[0].Update != library.UpdateDownload || info[1].Book != "第一卷" {
		t.Fatalf("updates %+v", info)
	}
	res = struct {
		checkResult
		Info updateInfo `json:"info"`
	}{}
	if resp := e.json("POST", "/api/series/"+ls.ID+"/follows/nv/n1", nil, &res); resp.StatusCode != 200 {
		t.Fatalf("check series: %d", resp.StatusCode)
	}
	if res.New != 2 || len(res.Jobs) != 1 || res.Job.Name != "小說・第三卷" || res.Info.Book != "" {
		t.Fatalf("check series %+v", res)
	}
	waitJob(t, e, res.Job.ID)
	ls, _ = e.lib.Series(ls.ID)
	if len(ls.Books) != 2 || ls.OriginBook("nv", "n1", "v2") != nil {
		t.Fatalf("books %+v", ls.Books)
	}
	if b := ls.OriginBook("nv", "n1", "v3"); b == nil || len(b.Units) != 2 {
		t.Fatalf("third volume %+v", b)
	} else if b.Units[0].ID != "插圖.md" || b.Units[1].ID != "後記.md" {
		// By name 後記 would come first: the units follow the source.
		t.Errorf("third volume not in the order of the source: %s, %s", b.Units[0].ID, b.Units[1].ID)
	}
	if b := ls.OriginBook("nv", "n1", "v1"); fileUnits(b) != 2 {
		t.Fatalf("first volume %+v", b.Units)
	}

	// A job saved before jobs kept the catalog fetches it.
	rm, _ := e.s.remote("nv")
	old := &Job{Series: "n1", rbook: "v3", src: rm.src, ctx: context.Background()}
	if got := strings.Join(e.s.jobCatalog(old), ","); got != "301,302" || strings.Join(old.catalog, ",") != "301,302" {
		t.Errorf("catalog of an old job: %q", got)
	}

	// Following can be turned off, then stopped; the books stay linked.
	var fi updateInfo
	if resp := e.json("PUT", "/api/series/"+ls.ID+"/follows/nv/n1", map[string]string{"update": "off"}, &fi); resp.StatusCode != 200 || fi.Update != library.UpdateOff {
		t.Fatalf("auto off: %d %+v", resp.StatusCode, fi)
	}
	var after library.Series
	if resp := e.json("DELETE", "/api/series/"+ls.ID+"/follows/nv/n1", nil, &after); resp.StatusCode != 200 || len(after.Follows) != 0 || after.Books[0].Origin == nil {
		t.Fatalf("unfollow: %d %+v", resp.StatusCode, after)
	}
}

func TestNumberSameTitles(t *testing.T) {
	all := []source.Unit{{ID: "8", Title: "第10話"}, {ID: "7", Title: "第10話"}, {ID: "9", Title: "第11話"}, {ID: "6", Title: "第10話"}}
	// Downloading the later ones alone, or in another order, gives the
	// same names.
	got := numberSameTitles(all, []source.Unit{{ID: "6", Title: "第10話"}, {ID: "9", Title: "第11話"}, {ID: "7", Title: "第10話"}})
	want := []string{"第10話 (3)", "第11話", "第10話 (2)"}
	for i, u := range got {
		if u.Title != want[i] {
			t.Errorf("%s: %q, want %q", u.ID, u.Title, want[i])
		}
	}
	if got := numberSameTitles(all, []source.Unit{{ID: "8", Title: "第10話"}}); got[0].Title != "第10話" {
		t.Errorf("first: %q", got[0].Title)
	}
}

func TestRemoteNovelDownloadResume(t *testing.T) {
	oldBase, oldWait := retryBase, pageRetryWait
	t.Cleanup(func() { retryBase, pageRetryWait = oldBase, oldWait })
	retryBase, pageRetryWait = 100*time.Millisecond, time.Millisecond
	e := newEnv(t)
	flaky := t.TempDir()
	broken := filepath.Join(flaky, "broken")
	os.WriteFile(broken, nil, 0o644)
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "nv", Type: "novel", Name: "小說站", Settings: map[string]string{"flaky": flaky}}}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	base := "/api/remote/nv/series/n1"
	if resp := e.json("POST", base+"/add", addRequest{Folder: "線上小說"}, nil); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}

	// The third image fails: the job waits, keeping the images it has.
	var dl downloadResponse
	if resp := e.json("POST", base+"/download", downloadRequest{Chapters: []string{"101"}}, &dl); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	jobState(t, e, dl.ID, func(j Job) bool { return j.State == "waiting" })
	partial := filepath.Join(e.data, "cache", "online", "nv", "n1", "101")
	for ref, ext := range map[string]string{"img/a.png": "png", "img/b.png": "png", "img/gone.png": goneExt} {
		if _, err := os.Stat(filepath.Join(partial, assetKey(ref)+"."+ext)); err != nil {
			t.Fatalf("%s not kept: %v", ref, err)
		}
	}

	// Retries fetch only the image still missing.
	jobState(t, e, dl.ID, func(j Job) bool { return j.Attempts >= 2 })
	os.Remove(broken)
	waitJob(t, e, dl.ID)
	data, _ := os.ReadFile(filepath.Join(flaky, "hits"))
	count := map[string]int{}
	for _, l := range strings.Fields(string(data)) {
		count[l]++
	}
	if count["img/a.png"] != 1 || count["img/b.png"] != 1 || count["img/gone.png"] != 1 || count["img/c.png"] < 3*2+1 {
		t.Fatalf("fetches %v", count)
	}
	a, err := e.lib.Article(dl.Local, "第一卷", "第1章.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(a.Markdown, "img/") || strings.Count(a.Markdown, "](images/") != 3 {
		t.Fatalf("markdown %q", a.Markdown)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("images left after importing: %v", err)
	}
}
