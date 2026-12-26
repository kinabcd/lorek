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

// A unit moved to the book its chapter is listed in now, as when the source
// moved it there, stands for the chapter there too.
func TestMoveKeepsChapter(t *testing.T) {
	_, l := sampleLibrary(t)
	s, _ := l.CreateSeries("兩組", KindComic, EditableMeta{Name: "兩組"})
	for _, b := range []string{"甲", "乙", "丙"} {
		if _, err := l.CreateBook(s.ID, b, ""); err != nil {
			t.Fatal(err)
		}
	}
	l.Link(s.ID, "甲", "home", "42", "a", nil)
	l.Link(s.ID, "乙", "home", "42", "b", nil)
	l.Link(s.ID, "丙", "other", "42", "", nil)
	list := func(ids ...string) (out []OriginChapter) {
		for _, id := range ids {
			out = append(out, OriginChapter{ID: id, Title: id})
		}
		return out
	}
	l.SetCatalog(s.ID, "甲", list("c1"))
	l.SetCatalog(s.ID, "乙", list("c2", "c3", "c4"))
	l.SetCatalog(s.ID, "丙", list("c4"))
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	for _, ch := range []string{"c3", "c4"} {
		if _, _, err := l.ImportChapter(s.ID, "甲", "z"+ch, ch, bytes.NewReader(cbz)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.SaveProgress(s.ID, ProgressUpdate{Book: "乙", Unit: "~c3", Finished: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SaveOrder(s.ID, Order{Books: []string{"甲", "乙", "丙"}, Units: map[string][]string{"乙": {"~c4", "~c3"}}}); err != nil {
		t.Fatal(err)
	}
	s, nid, err := l.MoveUnit(s.ID, "甲", "zc3.cbz", "乙", "", KindComic)
	if err != nil {
		t.Fatal(err)
	}
	b := s.FindBook("乙")
	if got := idsOf(*b); b.Origin.Units["c3"] != nid || len(got) != 3 || slices.Contains(got, "~c3") || got[len(got)-1] != nid {
		t.Fatalf("moved: %v %v", got, b.Origin.Units)
	}
	if p := s.Progress; !p.isFinished("乙", nid) || p.isFinished("乙", "~c3") || p.Unit != nid {
		t.Fatalf("progress %+v", p)
	}
	if len(s.FindBook("甲").Origin.Units) != 1 {
		t.Fatalf("still in the old book: %v", s.FindBook("甲").Origin.Units)
	}
	// The same ID at another source is another chapter.
	if s, _, err = l.MoveUnit(s.ID, "甲", "zc4.cbz", "丙", "", KindComic); err != nil {
		t.Fatal(err)
	}
	if b := s.FindBook("丙"); len(b.Origin.Units) != 0 || len(b.Units) != 2 {
		t.Fatalf("linked to another source: %+v", b)
	}
	if o := s.FindBook("甲").Origin; o.Units["c4"] != "丙/zc4.cbz" {
		t.Fatalf("chapter of the old book: %v", o.Units)
	}
}

// A unit moved to a book without its chapter still stands for it: the old
// book does not list the chapter as online, through renames and merges, until
// the unit or its book is deleted or the unit is unmapped.
func TestMoveOutKeepsChapter(t *testing.T) {
	_, l := sampleLibrary(t)
	s, _ := l.CreateSeries("單", KindComic, EditableMeta{Name: "單"})
	for _, b := range []string{"甲", "乙"} {
		if _, err := l.CreateBook(s.ID, b, ""); err != nil {
			t.Fatal(err)
		}
	}
	l.Link(s.ID, "甲", "home", "42", "", nil)
	l.SetCatalog(s.ID, "甲", []OriginChapter{{ID: "c1", Title: "1"}, {ID: "c2", Title: "2"}, {ID: "c3", Title: "3"}})
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	_, uid, err := l.ImportChapter(s.ID, "甲", "二", "c2", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetFinished(s.ID, "甲", uid, true); err != nil {
		t.Fatal(err)
	}
	move := func(bid, uid, to, title string) {
		t.Helper()
		if _, _, err := l.MoveUnit(s.ID, bid, uid, to, title, KindComic); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sid, bid, ref string, online ...string) *Series {
		t.Helper()
		s, err := l.Series(sid)
		if err != nil {
			t.Fatal(err)
		}
		b := s.FindBook(bid)
		var got []string
		for _, u := range b.Units {
			if u.Mode == ModeOnline {
				got = append(got, u.ID)
			}
		}
		if b.Origin.Units["c2"] != ref || !slices.Equal(got, online) {
			t.Fatalf("units %v, online %v", b.Origin.Units, got)
		}
		return s
	}
	move("甲", uid, "乙", "")
	s = check(s.ID, "甲", "乙/二.cbz", "~c1", "~c3")
	if finished, at := s.OnlineProgress("甲"); !slices.Equal(finished, []string{"c2"}) || at != nil {
		t.Fatalf("online progress %v %v", finished, at)
	}
	if got := s.OriginChapters("乙", "二.cbz"); !slices.Equal(got, []ChapterRef{{"甲", "c2"}}) {
		t.Fatalf("chapters %v", got)
	}
	move("乙", "二.cbz", "", "貳")
	check(s.ID, "甲", "乙/貳.cbz", "~c1", "~c3")
	if _, err := l.RenameBook(s.ID, "乙", "丁"); err != nil {
		t.Fatal(err)
	}
	check(s.ID, "甲", "丁/貳.cbz", "~c1", "~c3")
	move("丁", "貳.cbz", "甲", "")
	check(s.ID, "甲", "貳.cbz", "~c1", "~c3")

	// Unmapped from the book it is in now, and moved out again.
	move("甲", "貳.cbz", "丁", "")
	if _, err := l.MapChapter(s.ID, "丁", "貳.cbz", ""); err != nil {
		t.Fatal(err)
	}
	check(s.ID, "甲", "", "~c1", "~c2", "~c3")
	move("丁", "貳.cbz", "甲", "")
	if _, err := l.MapChapter(s.ID, "甲", "貳.cbz", "c2"); err != nil {
		t.Fatal(err)
	}
	move("甲", "貳.cbz", "丁", "")

	// Merged, both books get new names.
	big, _ := l.CreateSeries("大", KindComic, EditableMeta{Name: "大"})
	if _, _, err := l.MergeSeries(big.ID, []string{s.ID}); err != nil {
		t.Fatal(err)
	}
	s = check(big.ID, "單 - 甲", "單 - 丁/貳.cbz", "~c1", "~c3")

	if _, err := l.DeleteBook(s.ID, "單 - 丁"); err != nil {
		t.Fatal(err)
	}
	check(s.ID, "單 - 甲", "", "~c1", "~c2", "~c3")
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

// An online unit moved to another book is listed, read, hidden and
// downloaded there, and goes when its chapter does.
func TestMoveOnlineUnit(t *testing.T) {
	_, l := sampleLibrary(t)
	s, _ := l.CreateSeries("雲", KindComic, EditableMeta{Name: "雲"})
	for _, b := range []string{"甲", "乙", "丙"} {
		if _, err := l.CreateBook(s.ID, b, ""); err != nil {
			t.Fatal(err)
		}
	}
	list := func(ids ...string) (out []OriginChapter) {
		for _, id := range ids {
			out = append(out, OriginChapter{ID: id, Title: id})
		}
		return out
	}
	l.Link(s.ID, "甲", "home", "42", "", nil)
	l.Link(s.ID, "丙", "other", "1", "", nil)
	l.SetCatalog(s.ID, "甲", list("c1", "c2", "c3", "c4"))
	l.SetCatalog(s.ID, "丙", list("c1"))
	cbz := cbzBytes(t, zipEntry{name: "001.png", data: imageBytes(t, "png", 4, 6)})
	if _, err := l.AddCBZ(s.ID, "乙", []Upload{{Name: "z.cbz", R: bytes.NewReader(cbz)}}); err != nil {
		t.Fatal(err)
	}
	want := func(bid string, ids ...string) *Series {
		t.Helper()
		s, err := l.Series(s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := idsOf(*s.FindBook(bid)); !slices.Equal(got, ids) {
			t.Fatalf("%s has %v, want %v", bid, got, ids)
		}
		return s
	}
	move := func(bid, uid, to string) {
		t.Helper()
		if _, nid, err := l.MoveUnit(s.ID, bid, uid, to, "", KindComic); err != nil || nid != uid {
			t.Fatalf("move %s: %q %v", uid, nid, err)
		}
	}
	if _, err := l.SaveProgress(s.ID, ProgressUpdate{Book: "甲", Unit: "~c2", Finished: true}); err != nil {
		t.Fatal(err)
	}
	move("甲", "~c2", "乙")
	move("甲", "~c3", "乙")
	want("甲", "~c1", "~c4")
	got := want("乙", "z.cbz", "~c2", "~c3")
	if p := got.Progress; p.Book != "乙" || p.Unit != "~c2" || !got.FindBook("乙").Units[1].Finished || p.isFinished("甲", "~c2") {
		t.Fatalf("progress %+v", p)
	}
	if _, _, ok := got.OriginUnit("甲", "c2"); ok {
		t.Fatal("counted as downloaded")
	}
	if finished, at := got.OnlineProgress("甲"); !slices.Equal(finished, []string{"c2"}) || at == nil || at.Chapter != "c2" {
		t.Fatalf("online progress %v %v", finished, at)
	}
	// 丙 has a chapter of the same ID from another source.
	if _, _, err := l.MoveUnit(s.ID, "甲", "~c1", "丙", "", KindComic); err == nil {
		t.Fatal("moved next to another chapter with its ID")
	}
	want("甲", "~c1", "~c4")

	// Downloaded, it takes its place there.
	_, uid, err := l.ImportChapter(s.ID, "甲", "二", "c2", bytes.NewReader(cbz))
	if err != nil {
		t.Fatal(err)
	}
	got = want("乙", "z.cbz", uid, "~c3")
	if o := got.FindBook("甲").Origin; o.Units["c2"] != "乙/"+uid || !got.FindBook("乙").Units[1].Finished {
		t.Fatalf("downloaded: %v", o.Units)
	}
	// A file there can stand for one moved there.
	if _, err := l.MapChapter(s.ID, "乙", "z.cbz", "c3"); err != nil {
		t.Fatal(err)
	}
	want("乙", "z.cbz", uid)
	if _, err := l.MapChapter(s.ID, "乙", "z.cbz", ""); err != nil {
		t.Fatal(err)
	}
	want("甲", "~c1", "~c3", "~c4")

	// Hidden and shown, back and forth.
	move("甲", "~c3", "乙")
	if _, err := l.SetHidden(s.ID, "甲", []string{"c3"}, true); err != nil {
		t.Fatal(err)
	}
	want("乙", "z.cbz", uid)
	if _, err := l.SetHidden(s.ID, "甲", []string{"c3"}, false); err != nil {
		t.Fatal(err)
	}
	want("乙", "z.cbz", uid, "~c3")
	move("乙", "~c3", "甲")
	if s := want("甲", "~c1", "~c4", "~c3"); s.FindBook("甲").Origin.Units["c3"] != "" {
		t.Fatalf("back: %v", s.FindBook("甲").Origin.Units)
	}

	// It goes with its chapter, and back when the book does.
	move("甲", "~c3", "乙")
	l.SetCatalog(s.ID, "甲", list("c1", "c2", "c4"))
	want("乙", "z.cbz", uid)
	l.SetCatalog(s.ID, "甲", list("c1", "c2", "c3", "c4"))
	want("乙", "z.cbz", uid, "~c3")
	if _, err := l.RenameBook(s.ID, "乙", "丁"); err != nil {
		t.Fatal(err)
	}
	want("丁", "z.cbz", uid, "~c3")
	move("甲", "~c4", "丁")
	if _, err := l.SetFinished(s.ID, "丁", "~c4", true); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DeleteBook(s.ID, "丁"); err != nil {
		t.Fatal(err)
	}
	if got := idsOf(*want("丙", "~c1").FindBook("甲")); len(got) != 4 {
		t.Fatalf("after deleting the book: %v", got)
	}

	// Unlinking the book of the chapters takes them from the others, with
	// their progress; those moved into it stay.
	l.SetCatalog(s.ID, "丙", list("d1"))
	move("丙", "~d1", "甲")
	move("甲", "~c1", "丙")
	l.SetFinished(s.ID, "丙", "~c1", true)
	l.SetFinished(s.ID, "甲", "~d1", true)
	if _, err := l.Unlink(s.ID, "甲"); err != nil {
		t.Fatal(err)
	}
	want("丙")
	if s := want("甲", "~d1"); s.Progress.isFinished("丙", "~c1") || !s.Progress.isFinished("甲", "~d1") {
		t.Fatalf("progress after unlinking %+v", s.Progress)
	}
}
