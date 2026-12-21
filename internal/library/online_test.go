package library

import (
	"bytes"
	"slices"
	"testing"
	"time"
)

func idsOf(b Book) []string {
	out := make([]string, len(b.Units))
	for i, u := range b.Units {
		out[i] = u.ID
	}
	return out
}

func TestOnlineUnits(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.CreateSeries("線上", KindComic, EditableMeta{Name: "線上"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Link(s.ID, "-", "home", "42", "", nil); err != nil {
		t.Fatal(err)
	}
	chapters := []OriginChapter{{ID: "c1", Title: "第1話"}, {ID: "c2", Title: "第2話"}, {ID: "c3", Title: "第3話"}, {ID: "c4", Title: "第4話"}}
	if s, err = l.SetCatalog(s.ID, "-", chapters); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{"~c1", "~c2", "~c3", "~c4"}) {
		t.Fatalf("all online: %v", got)
	}
	if s.Books[0].Units[1].Mode != ModeOnline || s.Books[0].Units[1].Title != "第2話" {
		t.Fatalf("online unit %+v", s.Books[0].Units[1])
	}
	if b, u := s.firstUnit(); u != nil {
		t.Fatalf("first file unit of a book of online units: %v %v", b, u)
	}

	// Reading an online unit, then downloading it: the download takes its
	// place in the progress, and in the order.
	if _, err := l.SaveProgress(s.ID, ProgressUpdate{Book: "-", Unit: "~c3", Page: 2, Finished: true}); err != nil {
		t.Fatal(err)
	}
	if s, err = l.SaveOrder(s.ID, Order{Units: map[string][]string{"-": {"~c3", "~c1", "~c2", "~c4"}}}); err != nil {
		t.Fatal(err)
	}
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	s, uid, err := l.ImportChapter(s.ID, "-", "第3話", "c3", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{uid, "~c1", "~c2", "~c4"}) {
		t.Fatalf("after download: %v", got)
	}
	if p := s.Progress; p.Unit != uid || !p.isFinished("-", uid) || p.isFinished("-", "~c3") {
		t.Fatalf("progress after download: %+v", p)
	}

	// Hiding takes a chapter out; shown again, it goes after the chapter
	// before it in the source.
	if s, err = l.SetHidden(s.ID, "-", []string{"c2"}, true); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{uid, "~c1", "~c4"}) {
		t.Fatalf("hidden: %v", got)
	}
	if s, err = l.SetHidden(s.ID, "-", []string{"c2"}, false); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{uid, "~c1", "~c2", "~c4"}) {
		t.Fatalf("shown again: %v", got)
	}

	// A chapter added later goes after the one before it.
	chapters = slices.Insert(chapters, 3, OriginChapter{ID: "c3b", Title: "第3.5話"})
	if s, err = l.SetCatalog(s.ID, "-", chapters); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{uid, "~c3b", "~c1", "~c2", "~c4"}) {
		t.Fatalf("new chapter: %v", got)
	}
	if s.summary().Units != 5 {
		t.Fatalf("summary units %d", s.summary().Units)
	}

	// The progress kept online goes in and out.
	if s, err = l.ImportOnlineProgress(s.ID, "-", []string{"c1", "c3"}, &OnlinePosition{Chapter: "c4", Page: 5, UpdatedAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if p := s.Progress; p.Unit != "~c4" || p.Page != 5 || !p.isFinished("-", "~c1") || !p.isFinished("-", uid) {
		t.Fatalf("imported %+v", p)
	}
	finished, at := s.OnlineProgress("-")
	slices.Sort(finished)
	if !slices.Equal(finished, []string{"c1", "c3"}) || at == nil || at.Chapter != "c4" || at.Page != 5 {
		t.Fatalf("exported %v %+v", finished, at)
	}

	// Unlinking drops the online units and their progress; the download
	// stays read.
	if s, err = l.Unlink(s.ID, "-"); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{uid}) {
		t.Fatalf("unlinked: %v", got)
	}
	if p := s.Progress; p.Unit != "" || p.isFinished("-", "~c1") || !p.isFinished("-", uid) {
		t.Fatalf("progress after unlink %+v", p)
	}
}

// A cbz is mapped to an online chapter by hand: it takes the chapter's
// place and progress, and unmapped, the chapter is online again.
func TestMapChapter(t *testing.T) {
	_, l := sampleLibrary(t)
	s, err := l.CreateSeries("對應", KindComic, EditableMeta{Name: "對應"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Link(s.ID, "-", "home", "42", "", nil); err != nil {
		t.Fatal(err)
	}
	chapters := []OriginChapter{{ID: "c1", Title: "第1話"}, {ID: "c2", Title: "第2話"}, {ID: "c3", Title: "第3話"}}
	if _, err = l.SetCatalog(s.ID, "-", chapters); err != nil {
		t.Fatal(err)
	}
	// Downloaded from another source: a chapter ID not in the list.
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	s, uid, err := l.ImportChapter(s.ID, "-", "第二話", "elsewhere", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{"~c1", "~c2", "~c3", uid}) {
		t.Fatalf("before: %v", got)
	}
	if _, err := l.SaveProgress(s.ID, ProgressUpdate{Book: "-", Unit: "~c2", Finished: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetHidden(s.ID, "-", []string{"c2"}, true); err != nil {
		t.Fatal(err)
	}

	if s, err = l.MapChapter(s.ID, "-", uid, "c2"); err != nil {
		t.Fatal(err)
	}
	o := s.Books[0].Origin
	if got := idsOf(s.Books[0]); !slices.Equal(got, []string{"~c1", uid, "~c3"}) {
		t.Fatalf("mapped: %v", got)
	}
	if len(o.Units) != 1 || o.Units["c2"] != uid || o.IsHidden("c2") || !s.Progress.isFinished("-", uid) {
		t.Fatalf("mapped origin %+v progress %+v", o, s.Progress)
	}
	if _, err := l.MapChapter(s.ID, "-", "~c1", "c3"); err == nil {
		t.Fatal("an online unit mapped")
	}
	if _, err := l.MapChapter(s.ID, "-", uid, "nope"); err == nil {
		t.Fatal("mapped to a chapter not in the list")
	}

	if s, err = l.MapChapter(s.ID, "-", uid, ""); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(s.Books[0]); len(got) != 4 || !slices.Contains(got, "~c2") || s.Books[0].Origin.Units != nil {
		t.Fatalf("unmapped: %v %+v", got, s.Books[0].Origin)
	}
}
