package library

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportChapter(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.CreateSeries("線上", KindComic, EditableMeta{Name: "線上"})
	if err != nil {
		t.Fatal(err)
	}
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	if _, _, err := l.ImportChapter(s.ID, "-", "第1話", "c1", bytes.NewReader(cbz)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("without origin: %v", err)
	}
	if _, err := l.SetUpdateMode(s.ID, "-", UpdateOff); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SetUpdateMode without origin: %v", err)
	}
	if _, err := l.Link(s.ID, "-", "home", "42", "", nil); err != nil {
		t.Fatal(err)
	}
	if sid, bid := l.FindOrigin("home", "42"); sid != s.ID || bid != "-" {
		t.Fatalf("FindOrigin = %q %q", sid, bid)
	}
	if sid, _ := l.FindOrigin("home", "43"); sid != "" {
		t.Fatalf("FindOrigin other = %q", sid)
	}
	if ser, err := l.SetUpdateMode(s.ID, "-", UpdateOff); err != nil || !ser.Books[0].Origin.NoAutoUpdate {
		t.Fatalf("SetUpdateMode off: %v", err)
	}
	// Linking again keeps the setting.
	if ser, err := l.Link(s.ID, "-", "home", "42", "", nil); err != nil || !ser.Books[0].Origin.NoAutoUpdate {
		t.Fatalf("Link again: %v", err)
	}
	if ser, err := l.SetUpdateMode(s.ID, "-", UpdateDownload); err != nil || ser.Books[0].Origin.NoAutoUpdate {
		t.Fatalf("SetUpdateMode on: %v", err)
	}
	_, u1, err := l.ImportChapter(s.ID, "-", "第1話", "c1", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	// A second chapter with the same title gets a suffix.
	s, u2, err := l.ImportChapter(s.ID, "-", "第1話", "c2", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	if u1 != "第1話.cbz" || u2 != "第1話 (2).cbz" {
		t.Fatalf("units %q %q", u1, u2)
	}
	if _, u, ok := s.OriginUnit("-", "c2"); !ok || u != u2 {
		t.Fatalf("OriginUnit = %q %v", u, ok)
	}
	if _, _, ok := s.OriginUnit("-", "c3"); ok {
		t.Fatal("unknown chapter found")
	}
	// Deleting a unit makes it count as not downloaded.
	if _, err := l.DeleteUnit(s.ID, "-", u1, KindComic); err != nil {
		t.Fatal(err)
	}
	s, _ = l.Series(s.ID)
	if _, _, ok := s.OriginUnit("-", "c1"); ok {
		t.Fatal("deleted unit still found")
	}
	if _, _, err := l.ImportChapter(s.ID, "-", "壞檔", "c9", bytes.NewReader([]byte("nope"))); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad cbz: %v", err)
	}
	if s, err = l.Unlink(s.ID, "-"); err != nil || s.Books[0].Origin != nil {
		t.Fatalf("Unlink: %v", err)
	}
}

func TestBookOrigins(t *testing.T) {
	_, l := sampleLibrary(t)
	s, _ := l.CreateSeries("多本", KindComic, EditableMeta{Name: "多本"})
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	if _, err := l.RenameBook(s.ID, "-", "本篇"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateBook(s.ID, "外傳", ""); err != nil {
		t.Fatal(err)
	}
	l.Link(s.ID, "本篇", "home", "1", "", nil)
	l.Link(s.ID, "外傳", "nas", "2", "", nil)
	l.ImportChapter(s.ID, "本篇", "第1話", "a1", bytes.NewReader(cbz))
	s, _, err := l.ImportChapter(s.ID, "外傳", "第1話", "b1", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Origins(); len(got) != 2 {
		t.Fatalf("origins %+v", got)
	}
	if sid, bid := l.FindOrigin("nas", "2"); sid != s.ID || bid != "外傳" {
		t.Fatalf("FindOrigin = %q %q", sid, bid)
	}

	// Renaming a book or a unit keeps the link.
	if _, err := l.RenameBook(s.ID, "外傳", "外傳集"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.MoveUnit(s.ID, "外傳集", "第1話.cbz", "", "外傳 第1話", KindComic); err != nil {
		t.Fatal(err)
	}
	s, _ = l.Series(s.ID)
	if _, u, ok := s.OriginUnit("外傳集", "b1"); !ok || u != "外傳 第1話.cbz" {
		t.Fatalf("after renames: %q %v", u, ok)
	}
	// Moved to another book, a unit still counts for its chapter.
	if _, _, err := l.MoveUnit(s.ID, "外傳集", "外傳 第1話.cbz", "本篇", "", KindComic); err != nil {
		t.Fatal(err)
	}
	s, _ = l.Series(s.ID)
	if b, u, ok := s.OriginUnit("外傳集", "b1"); !ok || b != "本篇" || u != "外傳 第1話.cbz" {
		t.Fatalf("after a move: %q %q %v", b, u, ok)
	}
	// Deleting a book removes its link.
	if _, err := l.DeleteBook(s.ID, "外傳集"); err != nil {
		t.Fatal(err)
	}
	if sid, _ := l.FindOrigin("nas", "2"); sid != "" {
		t.Fatal("link of a deleted book kept")
	}
}

func TestMigrateOrigin(t *testing.T) {
	dir, l := sampleLibrary(t)
	s, _ := l.CreateSeries("舊格式", KindComic, EditableMeta{Name: "舊格式"})
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	os.WriteFile(filepath.Join(dir, s.ID, "-", "第1話.cbz"), cbz, 0o644)
	old := `{"version":1,"type":"comic","name":"舊格式","authors":[],"tags":[],"status":"ongoing","summary":"",
		"origin":{"source":"home","id":"7","units":{"11":"-/第1話.cbz"},"noAutoUpdate":true}}`
	os.WriteFile(filepath.Join(dir, s.ID, "series.json"), []byte(old), 0o644)
	l.Refresh(s.ID)
	s, err := l.Series(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	o := s.Books[0].Origin
	if o == nil || o.Source != "home" || o.Units["11"] != "第1話.cbz" || !o.NoAutoUpdate {
		t.Fatalf("migrated %+v", o)
	}
	// The next write stores the new form.
	if _, err := l.SetUpdateMode(s.ID, "-", UpdateDownload); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, s.ID, "series.json"))
	if bytes.Contains(data, []byte(`"origin"`)) || !bytes.Contains(data, []byte(`"origins"`)) {
		t.Fatalf("series.json %s", data)
	}
}

func TestImportArticle(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.CreateSeries("線上小說", KindNovel, EditableMeta{Name: "線上小說"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateBook(s.ID, "第一卷", ""); err != nil {
		t.Fatal(err)
	}
	md := "# 序\n\n![](img.example/a.jpg)\n\n文字\n\n![](img.example/a.jpg)\n"
	imgs := []ArticleImage{{Ref: "img.example/a.jpg", Ext: ".jpg", Data: imageBytes(t, "jpeg", 2, 2)}}
	if _, _, err := l.ImportArticle(s.ID, "第一卷", "序", "v1", md, imgs, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("without origin: %v", err)
	}
	if _, err := l.Link(s.ID, "第一卷", "home", "9", "v1", nil); err != nil {
		t.Fatal(err)
	}
	ser, uid, err := l.ImportArticle(s.ID, "第一卷", "序", "c1", md, imgs, nil)
	if err != nil || uid != "序.md" {
		t.Fatalf("ImportArticle = %q, %v", uid, err)
	}
	if b := ser.OriginBook("home", "9", "v1"); b == nil || b.ID != "第一卷" {
		t.Fatalf("OriginBook = %+v", b)
	}
	if b := ser.OriginBook("home", "9", "v2"); b != nil {
		t.Fatalf("OriginBook other book = %+v", b)
	}
	if _, u, ok := ser.OriginUnit("第一卷", "c1"); !ok || u != uid {
		t.Fatalf("OriginUnit = %q %v", u, ok)
	}
	a, err := l.Article(s.ID, "第一卷", uid)
	if err != nil {
		t.Fatal(err)
	}
	want := "# 序\n\n![](images/序-001.jpg)\n\n文字\n\n![](images/序-001.jpg)\n"
	if a.Markdown != want {
		t.Fatalf("markdown = %q", a.Markdown)
	}
	pf, err := l.OpenAsset(s.ID, "第一卷", "images/序-001.jpg")
	if err != nil {
		t.Fatal(err)
	}
	pf.Close()
	// The same title again gets another unit and other image names.
	_, uid2, err := l.ImportArticle(s.ID, "第一卷", "序", "c2", md, imgs, nil)
	if err != nil || uid2 != "序 (2).md" {
		t.Fatalf("again = %q, %v", uid2, err)
	}
	if a, _ := l.Article(s.ID, "第一卷", uid2); !strings.Contains(a.Markdown, "images/序__2_-001.jpg") {
		t.Fatalf("second markdown = %q", a.Markdown)
	}
}

func TestFollow(t *testing.T) {
	dir, l := sampleLibrary(t)
	s, err := l.CreateSeries("追蹤", KindNovel, EditableMeta{Name: "追蹤"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetFollowUpdate(s.ID, "home", "9", UpdateOff); !errors.Is(err, ErrNotFound) {
		t.Fatalf("auto without follow: %v", err)
	}
	if ser, err := l.Follow(s.ID, Follow{Source: "home", ID: "9"}); err != nil || len(ser.Follows) != 1 || ser.Follows[0].ID != "9" {
		t.Fatalf("Follow = %+v, %v", ser, err)
	}
	if ser, err := l.Follow(s.ID, Follow{Source: "away", ID: "3", NoAutoUpdate: true}); err != nil || len(ser.Follows) != 2 {
		t.Fatalf("second Follow = %+v, %v", ser, err)
	}
	if sid, bid := l.FindOrigin("away", "3"); sid != s.ID || bid != "" {
		t.Fatalf("FindOrigin = %q %q", sid, bid)
	}
	if ser, err := l.SetFollowUpdate(s.ID, "home", "9", UpdateOff); err != nil || !ser.FollowOf("home", "9").NoAutoUpdate || !ser.FollowOf("away", "3").NoAutoUpdate {
		t.Fatalf("auto off: %+v %v", ser, err)
	}
	if ser, err := l.Unfollow(s.ID, "home", "9"); err != nil || len(ser.Follows) != 1 || ser.FollowOf("away", "3") == nil {
		t.Fatalf("unfollow: %+v %v", ser, err)
	}
	if sid, _ := l.FindOrigin("home", "9"); sid != "" {
		t.Fatalf("FindOrigin after unfollow = %q", sid)
	}
	if _, err := l.Unfollow(s.ID, "home", "9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unfollow twice: %v", err)
	}

	// The single follow of older files is read as one of the list.
	old := `{"version":1,"type":"novel","name":"舊","follow":{"source":"home","id":"1","noAutoUpdate":true}}`
	if err := os.MkdirAll(filepath.Join(dir, "舊"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "舊", "series.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	ser, err := l.Follow("舊", Follow{Source: "home", ID: "2"})
	if err != nil || len(ser.Follows) != 2 || ser.Follows[0].ID != "1" || !ser.Follows[0].NoAutoUpdate {
		t.Fatalf("old follow = %+v, %v", ser, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "舊", "series.json"))
	if strings.Contains(string(data), `"follow"`) {
		t.Fatalf("old field written back: %s", data)
	}
}

func TestCatalogOrder(t *testing.T) {
	units := map[string]string{"c4": "後記.md", "c1": "插圖.md", "c2": "第1話.md"}
	catalog := []string{"c1", "c2", "c3", "c4", "c5"}
	join := func(o *Order) string { return strings.Join(o.Units["b"], ",") }

	// The first time, in the order of the source.
	o := catalogOrder(nil, "b", units, catalog, "c4")
	if got := join(o); got != "插圖.md,第1話.md,後記.md" {
		t.Errorf("new order: %s", got)
	}

	// An order changed by hand stays; a new unit goes after the one before
	// it in the source.
	old := &Order{Books: []string{"b", "a"}, Units: map[string][]string{"a": {"x.md"}, "b": {"第1話.md", "自己寫的.md", "插圖.md", "後記.md"}}}
	units["c3"] = "第2話.md"
	o = catalogOrder(old, "b", units, catalog, "c3")
	if got := join(o); got != "第1話.md,第2話.md,自己寫的.md,插圖.md,後記.md" {
		t.Errorf("after the chapter before it: %s", got)
	}
	if strings.Join(o.Units["a"], ",") != "x.md" || strings.Join(o.Books, ",") != "b,a" || len(old.Units["b"]) != 4 {
		t.Errorf("other order changed: %+v, old %+v", o, old)
	}
	// Before the one after it when none before it is there.
	units["c0"] = "序.md"
	o = catalogOrder(old, "b", units, append([]string{"c0"}, catalog...), "c0")
	if got := join(o); got != "第1話.md,自己寫的.md,序.md,插圖.md,後記.md" {
		t.Errorf("before the chapter after it: %s", got)
	}
	// Last when the source does not list it; unchanged when already there.
	units["zz"] = "外傳.md"
	if got := join(catalogOrder(old, "b", units, catalog, "zz")); got != "第1話.md,自己寫的.md,插圖.md,後記.md,外傳.md" {
		t.Errorf("not in the catalog: %s", got)
	}
	if got := join(catalogOrder(old, "b", units, catalog, "c4")); got != "第1話.md,自己寫的.md,插圖.md,後記.md" {
		t.Errorf("unit already ordered: %s", got)
	}
}
