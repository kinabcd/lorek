package library

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func unitIDs(b Book) []string {
	var ids []string
	for _, u := range b.Units {
		ids = append(ids, u.ID)
	}
	return ids
}

func TestScanNovel(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.Series("範例小說")
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != KindNovel || s.Name != "範例小說" || s.MetaSource != "default" || s.Status != StatusOngoing {
		t.Fatalf("meta: %+v", s)
	}
	if s.HasCover {
		t.Fatal("novel without cover.* has no cover")
	}
	if len(s.Books) != 2 || s.Books[0].ID != "第一卷" || s.Books[1].ID != "第二卷" {
		t.Fatalf("books: %+v", s.Books)
	}
	if got := unitIDs(s.Books[0]); !slices.Equal(got, []string{"第1章.md", "第2章.md", "第10章.md"}) {
		t.Fatalf("units: %v", got)
	}
	if s.Books[0].Units[0].Title != "第1章" || s.Books[0].Units[0].Mode != ModeMarkdown {
		t.Fatalf("unit: %+v", s.Books[0].Units[0])
	}
	prev, next := s.Neighbors("第一卷", "第10章.md")
	if prev == nil || prev.Unit != "第2章.md" || next == nil || next.Book != "第二卷" || next.Unit != "第1章.md" {
		t.Fatalf("neighbors: %+v %+v", prev, next)
	}
	prev, next = s.Neighbors("第一卷", "第1章.md")
	if prev != nil || next == nil {
		t.Fatalf("first neighbors: %+v %+v", prev, next)
	}
	if _, next := s.Neighbors("第二卷", "第1章.md"); next != nil {
		t.Fatalf("last next: %+v", next)
	}
}

func TestScanComicInfoFallback(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.Series("小精灵是恶棍")
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != KindComic || s.MetaSource != "comicinfo" {
		t.Fatalf("type %q source %q", s.Type, s.MetaSource)
	}
	if !slices.Equal(s.Authors, []string{"매사", "앙우"}) || !slices.Equal(s.Tags, []string{"纯爱", "奇幻"}) {
		t.Fatalf("authors %v tags %v", s.Authors, s.Tags)
	}
	if s.Summary != "暂无" || s.Status != StatusOngoing {
		t.Fatalf("summary %q status %q", s.Summary, s.Status)
	}
	// name stays the folder name, not <Series>
	if s.Name != "小精灵是恶棍" || !s.HasCover {
		t.Fatalf("name %q cover %v", s.Name, s.HasCover)
	}
	if got := unitIDs(s.Books[0]); !slices.Equal(got, []string{"第20话.cbz", "第21话.cbz"}) {
		t.Fatalf("units: %v", got)
	}

	s2, err := l.Series("範例漫畫2")
	if err != nil {
		t.Fatal(err)
	}
	if s2.Status != StatusCompleted || !slices.Equal(s2.Authors, []string{"matoba"}) || s2.Books[0].Units[0].Mode != ModeDir {
		t.Fatalf("dir comic: %+v", s2)
	}
}

func TestScanUnknownAndHidden(t *testing.T) {
	_, l := sampleLibrary(t)
	var ids []string
	for _, s := range l.List() {
		ids = append(ids, s.ID)
	}
	slices.Sort(ids)
	want := []string{"小精灵是恶棍", "空系列", "範例小說", "範例漫畫2"}
	if !slices.Equal(ids, want) {
		t.Fatalf("ids %v", ids)
	}
	s, err := l.Series("空系列")
	if err != nil || s.Type != KindUnknown {
		t.Fatalf("empty: %+v %v", s, err)
	}
	for _, id := range []string{".tmp", "../x", "nope", ""} {
		if _, err := l.Series(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestChapterCBZ(t *testing.T) {
	_, l := sampleLibrary(t)
	c, err := l.Chapter("小精灵是恶棍", "-", "第20话.cbz")
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{{"001.jpg", 8, 12}, {"002.jpg", 8, 40}, {"010.webp", 4, 6}}
	if !slices.Equal(c.Pages, want) || c.Mode != ModeCBZ {
		t.Fatalf("pages %+v", c.Pages)
	}
	// a stored entry is seekable, a deflated one is not
	for i, seek := range []bool{true, false} {
		pf, err := l.OpenPage("小精灵是恶棍", "-", "第20话.cbz", i)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(pf)
		pf.Close()
		if (pf.Seeker() != nil) != seek || pf.ContentType != "image/jpeg" || int64(len(data)) != pf.Size {
			t.Fatalf("page %d: seek %v type %s size %d/%d", i, pf.Seeker() != nil, pf.ContentType, len(data), pf.Size)
		}
	}
	if _, err := l.OpenPage("小精灵是恶棍", "-", "第20话.cbz", 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out of range: %v", err)
	}
	c, err = l.Chapter("小精灵是恶棍", "-", "第21话.cbz")
	if err != nil || len(c.Pages) != 1 || c.Pages[0].W != 4 || c.Pages[0].H != 6 {
		t.Fatalf("avif: %+v %v", c, err)
	}
}

func TestChapterDir(t *testing.T) {
	_, l := sampleLibrary(t)
	c, err := l.Chapter("範例漫畫2", "神的誕生篇", "第1話")
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{{"001.jpg", 10, 14}, {"002.png", 10, 30}, {"010.gif", 10, 10}}
	if !slices.Equal(c.Pages, want) {
		t.Fatalf("pages %+v", c.Pages)
	}
	pf, err := l.OpenPage("範例漫畫2", "神的誕生篇", "第1話", 1)
	if err != nil || pf.Seeker() == nil || pf.ContentType != "image/png" {
		t.Fatalf("open: %+v %v", pf, err)
	}
	pf.Close()
	// wrong kind and traversal
	if _, err := l.Chapter("範例小說", "第一卷", "第1章.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("novel as comic: %v", err)
	}
	if _, err := l.Chapter("範例漫畫2", "..", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("traversal: %v", err)
	}
}

func TestChapterCacheInvalidates(t *testing.T) {
	dir, l := sampleLibrary(t)
	c1, _ := l.Chapter("範例漫畫2", "神的誕生篇", "第1話")
	if err := os.WriteFile(filepath.Join(dir, "範例漫畫2/神的誕生篇/第1話/003.jpg"), imageBytes(t, "jpg", 2, 2), 0o644); err != nil {
		t.Fatal(err)
	}
	c2, _ := l.Chapter("範例漫畫2", "神的誕生篇", "第1話")
	if len(c2.Pages) != len(c1.Pages)+1 || c1.ETag == c2.ETag {
		t.Fatalf("cache not invalidated: %d -> %d", len(c1.Pages), len(c2.Pages))
	}
}

func TestArticleAndAssets(t *testing.T) {
	_, l := sampleLibrary(t)
	a, err := l.Article("範例小說", "第一卷", "第2章.md")
	if err != nil || a.Markdown != "第二章" || a.Title != "第2章" || a.ETag == "" {
		t.Fatalf("article %+v %v", a, err)
	}
	pf, err := l.OpenAsset("範例小說", "第一卷", "images/a.png")
	if err != nil {
		t.Fatal(err)
	}
	pf.Close()
	for _, bad := range []string{"../第二卷/第1章.md", "images/../../x.png", "第1章.md", ".hidden/a.png"} {
		if _, err := l.OpenAsset("範例小說", "第一卷", bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestCover(t *testing.T) {
	dir, l := sampleLibrary(t)
	// comic falls back to the first page
	pf, err := l.OpenCover("小精灵是恶棍")
	if err != nil || pf.Name != "001.jpg" {
		t.Fatalf("fallback: %+v %v", pf, err)
	}
	pf.Close()
	if _, err := l.OpenCover("範例小說"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("novel: %v", err)
	}
	png := imageBytes(t, "png", 2, 3)
	if err := os.WriteFile(filepath.Join(dir, "範例小說/cover.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	pf, err = l.OpenCover("範例小說")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(pf)
	pf.Close()
	if !bytes.Equal(data, png) {
		t.Fatal("wrong cover")
	}
	s, _ := l.Series("範例小說")
	if !s.HasCover || s.CoverVersion == "" {
		t.Fatalf("cover flags %+v", s)
	}
}

func TestOrderAndProgressFromFiles(t *testing.T) {
	dir, l := sampleLibrary(t)
	tree(t, dir, map[string][]byte{
		"範例小說/series.json": []byte(`{"version":1,"type":"novel","name":"顯示名","status":"completed",
			"order":{"books":["第二卷"],"units":{"第一卷":["第10章.md","gone.md"]}}}`),
		"範例小說/progress.json": []byte(`{"version":1,"book":"第一卷","unit":"第2章.md","finished":{"第一卷":["第1章.md"]}}`),
	})
	s, err := l.Series("範例小說")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "顯示名" || s.Status != StatusCompleted || s.MetaSource != "series.json" {
		t.Fatalf("meta %+v", s)
	}
	if s.Books[0].ID != "第二卷" {
		t.Fatalf("book order %v", s.Books)
	}
	if got := unitIDs(s.Books[1]); !slices.Equal(got, []string{"第10章.md", "第1章.md", "第2章.md"}) {
		t.Fatalf("unit order %v", got)
	}
	if !s.Books[1].Units[1].Finished || s.Books[1].Units[0].Finished {
		t.Fatal("finished flags")
	}
	sum := s.summary()
	if sum.Progress == nil || sum.Progress.UnitTitle != "第2章" || sum.Progress.Finished != 1 || sum.Units != 4 {
		t.Fatalf("summary %+v %+v", sum, sum.Progress)
	}
}

func TestCleanupLeftovers(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string][]byte{
		"a/.series.json.tmp-1234":   []byte("x"),
		"a/-/.第1話.old-abcd/001.jpg": []byte("x"),
		"a/-/第1話/001.jpg":           imageBytes(t, "jpg", 2, 2),
		"a/-/.第2話.cbz.tmp-abcd":     []byte("x"),
		"a/-/第3話/001.jpg":           imageBytes(t, "jpg", 2, 2),
		"a/-/.keep":                 []byte("x"),
	})
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, gone := range []string{"a/.series.json.tmp-1234", "a/-/.第1話.old-abcd", "a/-/.第2話.cbz.tmp-abcd"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s not removed", gone)
		}
	}
	for _, kept := range []string{"a/-/第3話/001.jpg", "a/-/.keep"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("%s removed", kept)
		}
	}
}

// A write stopped between moving the old chapter aside and putting the new one
// in its place leaves only hidden directories: the old one comes back.
func TestCleanupRestoresOld(t *testing.T) {
	dir := t.TempDir()
	page := imageBytes(t, "jpg", 2, 2)
	tree(t, dir, map[string][]byte{
		"a/-/.第1話.old-abcd/001.jpg": page,
		"a/-/.第1話.tmp-1234/001.jpg": []byte("new"),
	})
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := os.ReadFile(filepath.Join(dir, "a/-/第1話/001.jpg"))
	if err != nil || !bytes.Equal(got, page) {
		t.Fatalf("old chapter not restored: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "a/-"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("leftovers: %v %v", entries, err)
	}
	s, err := l.Series("a")
	if err != nil || len(s.Books) != 1 || len(s.Books[0].Units) != 1 {
		t.Fatalf("series %+v %v", s, err)
	}
}

func TestFindIspe(t *testing.T) {
	data := imageBytes(t, "avif", 0, 0)
	if w, h := findIspe(data, 0); w != 4 || h != 6 {
		t.Fatalf("got %dx%d", w, h)
	}
	if w, h := findIspe([]byte{0, 0, 0, 1, 'x'}, 0); w != 0 || h != 0 {
		t.Fatal("garbage should give 0x0")
	}
}
