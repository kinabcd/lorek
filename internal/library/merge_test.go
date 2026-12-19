package library

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func bookIDs(s *Series) []string {
	var out []string
	for _, b := range s.Books {
		out = append(out, b.ID)
	}
	return out
}

func TestMergeSeries(t *testing.T) {
	dir, l := sampleLibrary(t)
	if _, err := l.SaveProgress("小精灵是恶棍", ProgressUpdate{Book: "-", Unit: "第20话.cbz", Page: 3, Finished: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetFinished("範例小說", "第一卷", "第1章.md", true); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Link("範例漫畫2", "神的誕生篇", "home", "7", "", map[string]string{"c1": "第1話"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SaveOrder("範例漫畫2", Order{Units: map[string][]string{"神的誕生篇": {"第1話"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Follow("小精灵是恶棍", Follow{Source: "home", ID: "8"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "範例漫畫2", "cover.png"), imageBytes(t, "png", 2, 2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "範例漫畫2", "notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, from := range [][]string{nil, {"範例小說"}, {"小精灵是恶棍", "小精灵是恶棍"}, {"沒有"}} {
		if _, err := l.PlanMerge("範例小說", from); err == nil {
			t.Fatalf("PlanMerge %v: no error", from)
		}
	}
	plan, err := l.PlanMerge("範例小說", []string{"小精灵是恶棍", "範例漫畫2"})
	if err != nil {
		t.Fatal(err)
	}
	s, done, err := l.MergeSeries("範例小說", []string{"小精灵是恶棍", "範例漫畫2"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Books, done.Books) {
		t.Fatalf("plan %+v, done %+v", plan.Books, done.Books)
	}
	if got, want := bookIDs(s), []string{"第一卷", "第二卷", "小精灵是恶棍", "範例漫畫2 - 神的誕生篇"}; !slices.Equal(got, want) {
		t.Fatalf("books = %v, want %v", got, want)
	}
	if s.Type != KindMixed || s.BookType("第一卷") != KindNovel || s.BookType("小精灵是恶棍") != KindComic {
		t.Fatalf("types: %q %+v", s.Type, s.Books)
	}
	if _, u := s.FindUnit("小精灵是恶棍", "第20话.cbz"); u == nil || !u.Finished {
		t.Fatalf("moved unit = %+v", u)
	}
	if _, u := s.FindUnit("第一卷", "第1章.md"); u == nil || !u.Finished {
		t.Fatalf("own unit = %+v", u)
	}
	if p := s.Progress; p.Book != "小精灵是恶棍" || p.Unit != "第20话.cbz" || p.Page != 3 {
		t.Fatalf("progress = %+v", p)
	}
	b := s.FindBook("範例漫畫2 - 神的誕生篇")
	if b.Origin == nil || b.Origin.ID != "7" || b.Origin.Units["c1"] != "第1話" {
		t.Fatalf("origin = %+v", b.Origin)
	}
	if len(s.Follows) != 1 || s.Follows[0].ID != "8" {
		t.Fatalf("follows = %+v", s.Follows)
	}
	if !slices.Contains(s.Authors, "matoba") || !slices.Contains(s.Tags, "奇幻") {
		t.Fatalf("authors %v tags %v", s.Authors, s.Tags)
	}
	if s.cover != "cover.png" {
		t.Fatalf("cover = %q", s.cover)
	}
	if _, err := l.Chapter("範例小說", "小精灵是恶棍", "第20话.cbz"); err != nil {
		t.Fatalf("chapter: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "小精灵是恶棍")); !os.IsNotExist(err) {
		t.Fatalf("merged folder: %v", err)
	}
	if !slices.Equal(done.Left, []string{"範例漫畫2"}) {
		t.Fatalf("left = %v", done.Left)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "範例漫畫2", "notes.txt")); err != nil || string(data) != "keep" {
		t.Fatalf("kept file: %q %v", data, err)
	}
	for _, sum := range l.List() {
		if sum.ID == "小精灵是恶棍" {
			t.Fatal("merged series still listed")
		}
	}
}

func TestMergeNames(t *testing.T) {
	_, l := sampleLibrary(t)
	if _, err := l.CreateSeries("甲", KindNovel, EditableMeta{Name: "甲"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateBook("甲", "乙", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateSeries("乙", KindComic, EditableMeta{Name: "乙"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateSeries("丙", KindNovel, EditableMeta{Name: "丙"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateBook("丙", "上", ""); err != nil {
		t.Fatal(err)
	}
	s, _, err := l.MergeSeries("甲", []string{"乙", "丙"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := bookIDs(s), []string{"甲", "乙", "乙 (2)", "丙", "丙 - 上"}; !slices.Equal(got, want) {
		t.Fatalf("books = %v, want %v", got, want)
	}
	if s.BookType("乙 (2)") != KindComic || s.BookType("甲") != KindNovel {
		t.Fatalf("types = %+v", s.Books)
	}

	long := string(make([]rune, 0))
	for range 100 {
		long += "長"
	}
	id, err := fitName(long, " - 第一卷", " (2)")
	if err != nil || len(id) > MaxNameBytes || DecodeName(id)[len(DecodeName(id))-len(" - 第一卷 (2)"):] != " - 第一卷 (2)" {
		t.Fatalf("fitName = %q, %v", id, err)
	}
}
