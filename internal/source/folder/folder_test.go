package folder

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/kinabcd/lorek/pkg/source"
)

func write(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeZip(t *testing.T, p string, files map[string]string) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for n, d := range files {
		w, _ := z.Create(n)
		io.WriteString(w, d)
	}
	z.Close()
	f.Close()
}

func TestFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "漫畫1", "章節10", "2.jpg"), "p2")
	write(t, filepath.Join(dir, "漫畫1", "章節10", "10.jpg"), "p10")
	write(t, filepath.Join(dir, "漫畫1", "章節2", "1.png"), "a")
	writeZip(t, filepath.Join(dir, "漫畫1", "章節3.cbz"), map[string]string{
		"b.jpg": "zb", "a.jpg": "za", "__MACOSX/x.jpg": "no",
		"ComicInfo.xml": "<ComicInfo><Writer>甲</Writer><Genre>冒險, 奇幻</Genre></ComicInfo>",
	})
	write(t, filepath.Join(dir, "漫畫2", "c1", "1.jpg"), "x")
	write(t, filepath.Join(dir, ".hidden", "c1", "1.jpg"), "x")
	write(t, filepath.Join(dir, "readme.txt"), "x")

	s, err := New("f", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()

	items, more, err := s.Browse(ctx, source.BrowseRequest{Mode: source.BrowseLibrary, Page: 1})
	if err != nil || more || len(items) != 2 || items[0].Name != "漫畫1" || items[1].Name != "漫畫2" {
		t.Fatalf("browse = %+v %v %v", items, more, err)
	}

	for _, it := range items {
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(it.ID) {
			t.Fatalf("ID %q is not usable as a file name", it.ID)
		}
	}
	sid := items[0].ID
	d, err := s.Series(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	uid := map[string]string{}
	for _, u := range d.Books[0].Units {
		titles = append(titles, u.Title)
		uid[u.Title] = u.ID
	}
	if len(titles) != 3 || titles[0] != "章節2" || titles[1] != "章節3" || titles[2] != "章節10" {
		t.Fatalf("units = %v", titles)
	}
	if len(d.Authors) != 1 || d.Authors[0] != "甲" || len(d.Tags) != 2 {
		t.Fatalf("meta = %v %v", d.Authors, d.Tags)
	}

	read := func(title string, i int) string {
		uid := uid[title]
		rc, _, err := s.OpenPage(ctx, sid, "-", uid, i)
		if err != nil {
			t.Fatal(uid, i, err)
		}
		defer rc.Close()
		b, _ := io.ReadAll(rc)
		return string(b)
	}
	if got := read("章節10", 0) + read("章節10", 1) + read("章節3", 0) + read("章節3", 1); got != "p2p10zazb" {
		t.Fatalf("pages = %q", got)
	}
	if p, _ := s.Pages(ctx, sid, "-", uid["章節3"]); len(p) != 2 {
		t.Fatalf("zip pages = %v", p)
	}
	for _, bad := range [][2]string{{"..", "x"}, {sid, ".."}, {sid, "章節2"}, {idOf(".hidden"), idOf("c1")}} {
		if _, err := s.Pages(ctx, bad[0], "-", bad[1]); !errors.Is(err, source.ErrNotFound) {
			t.Errorf("Pages(%q, %q) = %v, want not found", bad[0], bad[1], err)
		}
	}
	if rc, _, err := s.Cover(ctx, sid); err != nil {
		t.Fatal(err)
	} else {
		rc.Close()
	}
}
