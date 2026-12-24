package library

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func readMetaFile(t *testing.T, dir, sid string) Meta {
	t.Helper()
	var m Meta
	data, err := os.ReadFile(filepath.Join(dir, sid, seriesFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func readProgressFile(t *testing.T, dir, sid string) Progress {
	t.Helper()
	var p Progress
	data, err := os.ReadFile(filepath.Join(dir, sid, progressFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCreateRenameDeleteSeries(t *testing.T) {
	dir, l := sampleLibrary(t)
	s, err := l.CreateSeries("Re:Zero", KindNovel, EditableMeta{Name: "Re:Zero", Authors: []string{" 長月達平 ", "", "長月達平"}})
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "Re%3AZero" || s.Name != "Re:Zero" || len(s.Books) != 1 || s.Books[0].ID != "-" {
		t.Fatalf("created %+v", s)
	}
	m := readMetaFile(t, dir, "Re%3AZero")
	if m.Type != KindNovel || !slices.Equal(m.Authors, []string{"長月達平"}) || m.Status != StatusOngoing || m.CreatedAt.IsZero() {
		t.Fatalf("meta %+v", m)
	}
	if _, err := l.CreateSeries("re:zero", KindNovel, EditableMeta{Name: "x"}); !errors.Is(err, ErrExists) {
		t.Fatalf("case-insensitive duplicate: %v", err)
	}
	if _, err := l.CreateSeries("x", "manga", EditableMeta{Name: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad type: %v", err)
	}
	s, err = l.RenameSeries("Re%3AZero", "Re/Zero")
	if err != nil || s.ID != "Re%2FZero" {
		t.Fatalf("rename %+v %v", s, err)
	}
	if _, err := l.Series("Re%3AZero"); !errors.Is(err, ErrNotFound) {
		t.Fatal("old id still there")
	}
	if err := l.DeleteSeries("Re%2FZero"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Re%2FZero")); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
	if err := l.DeleteSeries("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestSaveMetaFreezesComicInfo(t *testing.T) {
	dir, l := sampleLibrary(t)
	s, err := l.SaveMeta("小精灵是恶棍", EditableMeta{Name: "小精靈", Authors: []string{"매사"}, Status: StatusCompleted, ViewMode: "webtoon", Direction: "rtl"})
	if err != nil {
		t.Fatal(err)
	}
	if s.MetaSource != "series.json" || s.Name != "小精靈" || s.ViewMode != "webtoon" || s.Direction != "rtl" {
		t.Fatalf("%+v", s)
	}
	m := readMetaFile(t, dir, "小精灵是恶棍")
	if m.Type != KindComic || len(m.Tags) != 0 || m.Status != StatusCompleted {
		t.Fatalf("meta %+v", m)
	}
	if _, err := l.SaveMeta("小精灵是恶棍", EditableMeta{Name: " "}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	if _, err := l.SaveMeta("小精灵是恶棍", EditableMeta{Name: "x", ViewMode: "scroll"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad view mode: %v", err)
	}
	// novels drop comic-only fields
	s, err = l.SaveMeta("範例小說", EditableMeta{Name: "n", ViewMode: "webtoon"})
	if err != nil || s.ViewMode != "" {
		t.Fatalf("novel %+v %v", s, err)
	}
	// A series of no known type is saved too, and gets its type from what is
	// put in later.
	s, err = l.SaveMeta("空系列", EditableMeta{Name: "x", ViewMode: "webtoon"})
	if err != nil || s.Name != "x" || s.Type != KindUnknown || s.ViewMode != "" || s.MetaSource != "series.json" {
		t.Fatalf("no type: %+v %v", s, err)
	}
	tree(t, dir, map[string][]byte{"空系列/第一卷/1.md": []byte("text")})
	l.Refresh("空系列")
	if s, err = l.Series("空系列"); err != nil || s.Name != "x" || s.Type != KindNovel {
		t.Fatalf("type found later: %+v %v", s, err)
	}
}

// The empty books of a series of no known type can be put in order too.
func TestSaveOrderNoType(t *testing.T) {
	dir, l := sampleLibrary(t)
	for _, b := range []string{"甲", "乙"} {
		if err := os.MkdirAll(filepath.Join(dir, "空系列", b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range [][]string{{"甲", "乙"}, {"乙", "甲"}} {
		s, err := l.SaveOrder("空系列", Order{Books: want})
		if err != nil || s.Type != KindUnknown || len(s.Books) != 2 || s.Books[0].ID != want[0] || s.Books[1].ID != want[1] {
			t.Fatalf("order %v: %+v %v", want, s, err)
		}
	}
}

func TestSetCover(t *testing.T) {
	dir, l := sampleLibrary(t)
	tree(t, dir, map[string][]byte{"範例小說/cover.jpg": []byte("old")})
	png := imageBytes(t, "png", 2, 2)
	s, err := l.SetCover("範例小說", "image/png", bytes.NewReader(png))
	if err != nil || !s.HasCover {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "範例小說/cover.jpg")); !os.IsNotExist(err) {
		t.Fatal("old cover kept")
	}
	if _, err := l.SetCover("範例小說", "text/plain", strings.NewReader("x")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad type: %v", err)
	}
	s, err = l.DeleteCover("範例小說")
	if err != nil || s.HasCover {
		t.Fatalf("delete %+v %v", s, err)
	}
}

func TestProgress(t *testing.T) {
	dir, l := sampleLibrary(t)
	s, err := l.SaveProgress("範例小說", ProgressUpdate{Book: "第一卷", Unit: "第2章.md", Position: 1.5, Finished: true})
	if err != nil {
		t.Fatal(err)
	}
	p := readProgressFile(t, dir, "範例小說")
	if p.Unit != "第2章.md" || p.Position != 1 || !p.isFinished("第一卷", "第2章.md") || p.UpdatedAt.IsZero() {
		t.Fatalf("progress %+v", p)
	}
	if !s.Books[0].Units[1].Finished {
		t.Fatal("finished flag")
	}
	if _, err := l.SaveProgress("範例小說", ProgressUpdate{Book: "第一卷", Unit: "nope.md"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown unit: %v", err)
	}
	if _, err := l.SetFinished("範例小說", "第一卷", "第2章.md", false); err != nil {
		t.Fatal(err)
	}
	if p := readProgressFile(t, dir, "範例小說"); p.isFinished("第一卷", "第2章.md") || p.Unit != "第2章.md" {
		t.Fatalf("unfinish %+v", p)
	}

	// A whole book at once.
	s, err = l.SetBookFinished("範例小說", "第一卷", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range s.FindBook("第一卷").Units {
		if !u.Finished {
			t.Fatalf("%s not finished", u.ID)
		}
	}
	if s, err = l.SetBookFinished("範例小說", "第一卷", false); err != nil || slices.ContainsFunc(s.FindBook("第一卷").Units, func(u Unit) bool { return u.Finished }) {
		t.Fatalf("unfinish the book: %v", err)
	}
	if _, err := l.SetBookFinished("範例小說", "nope", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown book: %v", err)
	}
}

func TestBooks(t *testing.T) {
	dir, l := sampleLibrary(t)
	// A book can be added next to a lone "-".
	if s, err := l.CreateBook("小精灵是恶棍", "第二部", ""); err != nil || len(s.Books) != 2 || s.FindBook("-") == nil {
		t.Fatalf("next to a lone '-': %v", err)
	}
	if _, err := l.SaveOrder("範例小說", Order{Books: []string{"第二卷", "第一卷"}, Units: map[string][]string{"第一卷": {"第2章.md"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SaveProgress("範例小說", ProgressUpdate{Book: "第一卷", Unit: "第1章.md", Finished: true}); err != nil {
		t.Fatal(err)
	}
	s, err := l.RenameBook("範例小說", "第一卷", "第1卷")
	if err != nil {
		t.Fatal(err)
	}
	if s.Books[1].ID != "第1卷" || unitIDs(s.Books[1])[0] != "第2章.md" {
		t.Fatalf("books %+v", s.Books)
	}
	m := readMetaFile(t, dir, "範例小說")
	if !slices.Equal(m.Order.Books, []string{"第二卷", "第1卷"}) || m.Order.Units["第1卷"] == nil {
		t.Fatalf("order %+v", m.Order)
	}
	p := readProgressFile(t, dir, "範例小說")
	if p.Book != "第1卷" || !p.isFinished("第1卷", "第1章.md") {
		t.Fatalf("progress %+v", p)
	}
	if _, err := l.CreateBook("範例小說", "第二卷", ""); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	s, err = l.CreateBook("範例小說", "外傳", "")
	if err != nil || s.FindBook("外傳") == nil {
		t.Fatalf("create %v", err)
	}
	s, err = l.DeleteBook("範例小說", "外傳")
	if err != nil || s.FindBook("外傳") != nil {
		t.Fatalf("delete %v", err)
	}
}

func TestArticles(t *testing.T) {
	dir, l := sampleLibrary(t)
	s, uid, err := l.CreateArticle("範例小說", "第二卷", "第2章 是/否？", "內容")
	if err != nil || uid != "第2章 是%2F否？.md" || len(s.Books[1].Units) != 2 {
		t.Fatalf("create %q %v", uid, err)
	}
	if _, _, err := l.CreateArticle("範例小說", "第二卷", "第2章 是/否？", ""); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate %v", err)
	}
	if _, _, err := l.CreateArticle("小精灵是恶棍", "-", "x", ""); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("wrong kind %v", err)
	}

	a, _ := l.Article("範例小說", "第二卷", uid)
	if _, err := l.SaveArticle("範例小說", "第二卷", uid, "新", `"stale"`); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale etag %v", err)
	}
	a2, err := l.SaveArticle("範例小說", "第二卷", uid, "新內容", a.ETag)
	if err != nil || a2.Markdown != "新內容" || a2.ETag == a.ETag {
		t.Fatalf("save %+v %v", a2, err)
	}

	s, err = l.ImportArticles("範例小說", "第二卷", []Upload{
		{Name: "外傳.txt", R: strings.NewReader("\uFEFF文字")},
		{Name: "C:\\dir\\附錄.md", R: strings.NewReader("附錄")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "範例小說/第二卷/外傳.md")); string(got) != "文字" {
		t.Fatalf("txt import %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "範例小說/第二卷/附錄.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ImportArticles("範例小說", "第二卷", []Upload{{Name: "big5.txt", R: bytes.NewReader([]byte{0xa4, 0xa4})}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-utf8 %v", err)
	}
	if _, err := l.ImportArticles("範例小說", "第二卷", []Upload{{Name: "x.doc", R: strings.NewReader("")}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad ext %v", err)
	}

	// move to another book with a new title, keeping progress
	if _, err := l.SaveProgress("範例小說", ProgressUpdate{Book: "第二卷", Unit: "外傳.md", Finished: true}); err != nil {
		t.Fatal(err)
	}
	s, nid, err := l.MoveUnit("範例小說", "第二卷", "外傳.md", "第一卷", "番外", KindNovel)
	if err != nil || nid != "番外.md" || s.FindBook("第一卷") == nil {
		t.Fatalf("move %q %v", nid, err)
	}
	p := readProgressFile(t, dir, "範例小說")
	if p.Book != "第一卷" || p.Unit != "番外.md" || !p.isFinished("第一卷", "番外.md") || p.isFinished("第二卷", "外傳.md") {
		t.Fatalf("progress %+v", p)
	}
	if _, err := l.DeleteUnit("範例小說", "第一卷", "番外.md", KindNovel); err != nil {
		t.Fatal(err)
	}

	rel, err := l.UploadAsset("範例小說", "第一卷", Upload{Name: "a.png", R: bytes.NewReader(imageBytes(t, "png", 1, 1))})
	if err != nil || rel != "images/a-2.png" {
		t.Fatalf("asset %q %v", rel, err)
	}
}

func TestAddCBZ(t *testing.T) {
	dir, l := sampleLibrary(t)
	good := cbzBytes(t, zipEntry{name: "1.jpg", data: imageBytes(t, "jpg", 2, 2)})
	s, err := l.AddCBZ("小精灵是恶棍", "-", []Upload{{Name: "第22话.cbz", R: bytes.NewReader(good)}})
	if err != nil || len(s.Books[0].Units) != 3 {
		t.Fatalf("add %v", err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"x.cbz", []byte("not a zip")},
		{"y.cbz", cbzBytes(t, zipEntry{name: "a.txt", data: []byte("x")})},
		{"z.cbz", cbzBytes(t, zipEntry{name: "../1.jpg", data: imageBytes(t, "jpg", 1, 1)})},
		{"w.zip", good},
		{"第22话.cbz", good},
	} {
		if _, err := l.AddCBZ("小精灵是恶棍", "-", []Upload{{Name: tc.name, R: bytes.NewReader(tc.data)}}); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "小精灵是恶棍/-"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("leftover %s", e.Name())
		}
	}
}

func TestAddImageChapter(t *testing.T) {
	_, l := sampleLibrary(t)
	s, uid, err := l.AddImageChapter("範例漫畫2", "神的誕生篇", "第2話", []Upload{
		{Name: "z.PNG", R: bytes.NewReader(imageBytes(t, "png", 2, 3))},
		{Name: "a.jpg", R: bytes.NewReader(imageBytes(t, "jpg", 2, 4))},
	})
	if err != nil || uid != "第2話" || len(s.Books[0].Units) != 2 {
		t.Fatalf("%q %v", uid, err)
	}
	c, _ := l.Chapter("範例漫畫2", "神的誕生篇", "第2話")
	if len(c.Pages) != 2 || c.Pages[0].Name != "001.png" || c.Pages[1].Name != "002.jpg" {
		t.Fatalf("pages %+v", c.Pages)
	}
	if _, _, err := l.AddImageChapter("範例漫畫2", "神的誕生篇", "第3話", []Upload{{Name: "a.txt", R: strings.NewReader("")}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-image %v", err)
	}
}

func TestEditPagesDir(t *testing.T) {
	dir, l := sampleLibrary(t)
	c, _ := l.Chapter("範例漫畫2", "神的誕生篇", "第1話")
	newPage := imageBytes(t, "png", 7, 9)
	plan := []PlanItem{{Keep: "010.gif"}, {Upload: "f1"}, {Keep: "001.jpg"}}
	if _, err := l.EditPages("範例漫畫2", "神的誕生篇", "第1話", `"old"`, plan, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale %v", err)
	}
	c2, err := l.EditPages("範例漫畫2", "神的誕生篇", "第1話", c.ETag, plan, map[string]Upload{"f1": {Name: "new.png", R: bytes.NewReader(newPage)}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{{"001.gif", 10, 10}, {"002.png", 7, 9}, {"003.jpg", 10, 14}}
	if !slices.Equal(c2.Pages, want) {
		t.Fatalf("pages %+v", c2.Pages)
	}
	if _, err := os.Stat(filepath.Join(dir, "範例漫畫2/神的誕生篇/第1話/ComicInfo.xml")); err != nil {
		t.Fatal("ComicInfo.xml lost")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "範例漫畫2/神的誕生篇"))
	if len(entries) != 1 {
		t.Fatalf("leftovers %v", entries)
	}
	for _, bad := range [][]PlanItem{
		nil,
		{{Keep: "nope.jpg"}},
		{{Keep: "001.gif"}, {Keep: "001.gif"}},
		{{Upload: "missing"}},
		{{Keep: "001.gif", Upload: "f1"}},
	} {
		if _, err := l.EditPages("範例漫畫2", "神的誕生篇", "第1話", "*", bad, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestEditPagesCBZ(t *testing.T) {
	dir, l := sampleLibrary(t)
	c, _ := l.Chapter("小精灵是恶棍", "-", "第20话.cbz")
	plan := []PlanItem{{Keep: "002.jpg"}, {Upload: "u"}}
	c2, err := l.EditPages("小精灵是恶棍", "-", "第20话.cbz", c.ETag, plan, map[string]Upload{"u": {Name: "x.webp", R: bytes.NewReader(imageBytes(t, "webp", 0, 0))}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Page{{"001.jpg", 8, 40}, {"002.webp", 4, 6}}
	if !slices.Equal(c2.Pages, want) || c2.ETag == c.ETag {
		t.Fatalf("pages %+v", c2.Pages)
	}
	z, err := zip.OpenReader(filepath.Join(dir, "小精灵是恶棍/-/第20话.cbz"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"001.jpg", "002.webp", "ComicInfo.xml"}) {
		t.Fatalf("entries %v", names)
	}
	r, _ := z.File[0].Open()
	data, _ := io.ReadAll(r)
	if w, h := imageSize(bytes.NewReader(data), "a.jpg"); w != 8 || h != 40 {
		t.Fatal("kept page corrupted")
	}
	// the series metadata still comes from the kept ComicInfo.xml
	s, _ := l.Series("小精灵是恶棍")
	if s.MetaSource != "comicinfo" {
		t.Fatalf("source %q", s.MetaSource)
	}
}

func TestEvents(t *testing.T) {
	_, l := sampleLibrary(t)
	ch, cancel := l.Subscribe()
	defer cancel()
	if _, err := l.CreateSeries("新系列", KindComic, EditableMeta{Name: "新系列"}); err != nil {
		t.Fatal(err)
	}
	if ev := <-ch; ev.ID != "新系列" || ev.Op != "create" {
		t.Fatalf("event %+v", ev)
	}
	// re-reading an unchanged series publishes nothing
	l.Refresh("新系列")
	select {
	case ev := <-ch:
		t.Fatalf("unexpected %+v", ev)
	default:
	}
	if err := l.DeleteSeries("新系列"); err != nil {
		t.Fatal(err)
	}
	if ev := <-ch; ev.Op != "delete" {
		t.Fatalf("event %+v", ev)
	}
}

func TestWatch(t *testing.T) {
	dir, l := sampleLibrary(t)
	ch, cancel := l.Subscribe()
	defer cancel()
	ctx, stop := context.WithCancel(context.Background())
	watching := make(chan struct{})
	go func() {
		l.Watch(ctx)
		close(watching)
	}()
	defer func() {
		stop()
		<-watching
	}()
	time.Sleep(100 * time.Millisecond)

	// wait waits for all the given events, in any order
	wait := func(want ...Event) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for len(want) > 0 {
			select {
			case ev := <-ch:
				want = slices.DeleteFunc(want, func(w Event) bool { return w == ev })
			case <-timeout:
				t.Fatalf("missing events %+v", want)
			}
		}
	}
	tree(t, dir, map[string][]byte{"外部系列/第一卷/第1章.md": []byte("x")})
	wait(Event{"外部系列", "create"})
	// a new unit inside a book of the new series is noticed as well
	tree(t, dir, map[string][]byte{"外部系列/第一卷/第2章.md": []byte("y")})
	wait(Event{"外部系列", "update"})
	s, _ := l.Series("外部系列")
	if len(s.Books[0].Units) != 2 {
		t.Fatalf("units %+v", s.Books)
	}
	if err := os.Rename(filepath.Join(dir, "外部系列"), filepath.Join(dir, "改名系列")); err != nil {
		t.Fatal(err)
	}
	wait(Event{"外部系列", "delete"}, Event{"改名系列", "create"})
}

// Several units are marked at once, or none when one is not there.
func TestSetUnitsFinished(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.SetUnitsFinished("範例小說", "第一卷", []string{"第1章.md", "第10章.md"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Progress; !p.isFinished("第一卷", "第1章.md") || !p.isFinished("第一卷", "第10章.md") || p.isFinished("第一卷", "第2章.md") {
		t.Fatalf("finished %+v", p.Finished)
	}
	if _, err := l.SetUnitsFinished("範例小說", "第一卷", []string{"第2章.md", "nope.md"}, true); err == nil {
		t.Fatal("marked a unit not there")
	}
	s, _ = l.Series("範例小說")
	if s.Progress.isFinished("第一卷", "第2章.md") {
		t.Fatal("marked part of a failed request")
	}
}
