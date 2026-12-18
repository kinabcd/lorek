package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

func setup(t *testing.T) *Source {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"小說/第一卷/第1章.md":    "內容",
		"小說/series.json":   `{"version":1,"type":"novel","name":"小說","authors":["甜咖啡"],"tags":["青春"],"status":"completed"}`,
		"漫畫/-/第1話/001.gif": "GIF89a\x02\x00\x03\x00\x00\x00\x00;",
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	return New(lib)
}

func TestLocalSource(t *testing.T) {
	s := setup(t)
	ctx := context.Background()

	items, more, err := s.Search(ctx, "甜咖", 0)
	if err != nil || more || len(items) != 1 || items[0].ID != "小說" || items[0].Status != "completed" {
		t.Fatalf("search %+v %v %v", items, more, err)
	}
	if items, _, _ := s.Search(ctx, "", 0); len(items) != 2 {
		t.Fatalf("all %+v", items)
	}

	d, err := s.Series(ctx, "小說")
	if err != nil || len(d.Books) != 1 || d.Books[0].Units[0].Title != "第1章" {
		t.Fatalf("series %+v %v", d, err)
	}
	md, err := s.Article(ctx, "小說", "第一卷", "第1章.md")
	if err != nil || md != "內容" {
		t.Fatalf("article %q %v", md, err)
	}
	if _, err := s.Article(ctx, "漫畫", "-", "第1話"); !errors.Is(err, source.ErrWrongKind) {
		t.Fatalf("comic as novel: %v", err)
	}
	pages, err := s.Pages(ctx, "漫畫", "-", "第1話")
	if err != nil || len(pages) != 1 || pages[0].W != 2 || pages[0].H != 3 {
		t.Fatalf("pages %+v %v", pages, err)
	}
	rc, ct, err := s.OpenPage(ctx, "漫畫", "-", "第1話", 0)
	if err != nil || ct != "image/gif" {
		t.Fatalf("page %v %v", ct, err)
	}
	io.Copy(io.Discard, rc)
	rc.Close()
	if _, err := s.Pages(ctx, "小說", "第一卷", "第1章.md"); !errors.Is(err, source.ErrWrongKind) {
		t.Fatalf("novel as comic: %v", err)
	}
	if _, err := s.Series(ctx, "nope"); !errors.Is(err, source.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	rc, _, err = s.Cover(ctx, "漫畫")
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
}
