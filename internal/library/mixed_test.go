package library

import (
	"errors"
	"testing"
)

func TestMixedBooks(t *testing.T) {
	dir, l := sampleLibrary(t)
	// A folder of novel and comic books, with no series.json.
	tree(t, dir, map[string][]byte{
		"混合/小說/第1章.md":       []byte("文字"),
		"混合/小說/images/a.png": imageBytes(t, "png", 3, 5),
		"混合/漫畫/第1話/001.jpg":  imageBytes(t, "jpg", 8, 8),
		"混合/插圖/images/b.png": imageBytes(t, "png", 3, 5),
		"混合/漫畫二/第1話.cbz":     cbzBytes(t, zipEntry{name: "001.jpg", data: imageBytes(t, "jpg", 8, 8)}),
	})
	s, err := l.Series("混合")
	if err != nil {
		t.Fatal(err)
	}
	if s.Type != KindMixed {
		t.Fatalf("type = %q", s.Type)
	}
	want := map[string]Kind{"小說": KindNovel, "漫畫": KindComic, "漫畫二": KindComic, "插圖": KindUnknown}
	for _, b := range s.Books {
		if b.Type != want[b.ID] {
			t.Errorf("book %s type = %q, want %q", b.ID, b.Type, want[b.ID])
		}
	}
	if !s.HasCover || s.CoverVersion != "p-漫畫/第1話" {
		t.Fatalf("cover = %v %q", s.HasCover, s.CoverVersion)
	}
	if _, err := l.OpenCover("混合"); err != nil {
		t.Fatalf("cover: %v", err)
	}
	if _, err := l.Article("混合", "小說", "第1章.md"); err != nil {
		t.Fatalf("article: %v", err)
	}
	if _, err := l.Chapter("混合", "漫畫", "第1話"); err != nil {
		t.Fatalf("chapter: %v", err)
	}
	// Units move only between books of one type.
	if _, _, err := l.MoveUnit("混合", "漫畫", "第1話", "小說", "", KindComic); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("move to a novel book: %v", err)
	}
	if _, err := l.ImportArticles("混合", "漫畫", []Upload{{Name: "a.md"}}); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("article into a comic book: %v", err)
	}
	// Writing series.json keeps the types found.
	if s, err = l.SaveMeta("混合", EditableMeta{Name: "混合", ViewMode: "webtoon"}); err != nil || s.ViewMode != "webtoon" {
		t.Fatalf("SaveMeta = %+v, %v", s, err)
	}
	if s.Type != KindMixed || s.BookType("漫畫") != KindComic || s.BookType("小說") != KindNovel {
		t.Fatalf("types after SaveMeta: %+v", s.Books)
	}

	// A comic book added to a novel series makes it mixed; renamed, the
	// book keeps its type.
	if s, err = l.CreateBook("範例小說", "漫畫版", KindComic); err != nil || s.Type != KindMixed || s.BookType("漫畫版") != KindComic {
		t.Fatalf("CreateBook = %+v, %v", s, err)
	}
	if s, err = l.CreateBook("範例小說", "外傳", KindNovel); err != nil || s.BookType("外傳") != KindNovel {
		t.Fatalf("CreateBook of a novel book = %+v, %v", s, err)
	}
	if _, err = l.CreateBook("混合", "又一本", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateBook without a type in a mixed series: %v", err)
	}
	if s, err = l.RenameBook("範例小說", "漫畫版", "畫本"); err != nil || s.BookType("畫本") != KindComic {
		t.Fatalf("RenameBook = %+v, %v", s, err)
	}
	if s, err = l.DeleteBook("範例小說", "畫本"); err != nil || s.Type != KindNovel || s.meta.BookTypes != nil {
		t.Fatalf("DeleteBook = %+v, %v", s, err)
	}
}
