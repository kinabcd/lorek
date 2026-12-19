// Package local is the source backed by the contents directory.
package local

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

const pageSize = 50

type Source struct {
	lib *library.Library
}

var _ source.Source = (*Source)(nil)

func New(lib *library.Library) *Source {
	return &Source{lib: lib}
}

func (s *Source) Info() source.Info {
	return source.Info{ID: "local", Name: "本機書架"}
}

// Search matches the query against names, authors and tags, ignoring case.
// page starts at 0.
func (s *Source) Search(ctx context.Context, query string, page int) ([]source.SeriesSummary, bool, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	var hits []source.SeriesSummary
	for _, sum := range s.lib.List() {
		if sum.Type == library.KindUnknown {
			continue
		}
		if q != "" && !matches(sum, q) {
			continue
		}
		hits = append(hits, summary(sum))
	}
	start := min(max(page, 0)*pageSize, len(hits))
	end := min(start+pageSize, len(hits))
	return hits[start:end], end < len(hits), nil
}

func matches(sum library.Summary, q string) bool {
	if strings.Contains(strings.ToLower(sum.Name), q) {
		return true
	}
	for _, list := range [][]string{sum.Authors, sum.Tags} {
		for _, v := range list {
			if strings.Contains(strings.ToLower(v), q) {
				return true
			}
		}
	}
	return false
}

func summary(sum library.Summary) source.SeriesSummary {
	return source.SeriesSummary{
		ID: sum.ID, Kind: source.Kind(sum.Type), Name: sum.Name,
		Authors: sum.Authors, Tags: sum.Tags, Status: sum.Status,
	}
}

func (s *Source) Series(ctx context.Context, id string) (*source.SeriesDetail, error) {
	ser, err := s.lib.Series(id)
	if err != nil {
		return nil, convert(err)
	}
	d := &source.SeriesDetail{
		SeriesSummary: source.SeriesSummary{
			ID: ser.ID, Kind: source.Kind(ser.Type), Name: ser.Name,
			Authors: ser.Authors, Tags: ser.Tags, Status: ser.Status,
		},
		Summary: ser.Summary,
		Books:   []source.Book{},
	}
	for _, b := range ser.Books {
		book := source.Book{ID: b.ID, Title: b.Title, Units: []source.Unit{}}
		for _, u := range b.Units {
			if u.Mode == library.ModeOnline {
				continue // read through its own source
			}
			book.Units = append(book.Units, source.Unit{ID: u.ID, Title: u.Title})
		}
		d.Books = append(d.Books, book)
	}
	return d, nil
}

func (s *Source) Cover(ctx context.Context, id string) (io.ReadCloser, string, error) {
	pf, err := s.lib.OpenCover(id)
	if err != nil {
		return nil, "", convert(err)
	}
	return pf, pf.ContentType, nil
}

func (s *Source) Article(ctx context.Context, sid, bid, uid string) (string, error) {
	if err := s.kind(sid, library.KindNovel); err != nil {
		return "", err
	}
	a, err := s.lib.Article(sid, bid, uid)
	if err != nil {
		return "", convert(err)
	}
	return a.Markdown, nil
}

func (s *Source) Pages(ctx context.Context, sid, bid, uid string) ([]source.Page, error) {
	if err := s.kind(sid, library.KindComic); err != nil {
		return nil, err
	}
	c, err := s.lib.Chapter(sid, bid, uid)
	if err != nil {
		return nil, convert(err)
	}
	pages := make([]source.Page, len(c.Pages))
	for i, p := range c.Pages {
		pages[i] = source.Page{Name: p.Name, W: p.W, H: p.H}
	}
	return pages, nil
}

func (s *Source) OpenPage(ctx context.Context, sid, bid, uid string, index int) (io.ReadCloser, string, error) {
	if err := s.kind(sid, library.KindComic); err != nil {
		return nil, "", err
	}
	pf, err := s.lib.OpenPage(sid, bid, uid, index)
	if err != nil {
		return nil, "", convert(err)
	}
	return pf, pf.ContentType, nil
}

// kind checks the series type from the index, so a novel unit is never read
// as a comic or the other way round. In a series of both, the library tells
// the units apart by their files.
func (s *Source) kind(sid string, want library.Kind) error {
	for _, sum := range s.lib.List() {
		if sum.ID == sid {
			if sum.Type != want && sum.Type != library.KindMixed {
				return source.ErrWrongKind
			}
			return nil
		}
	}
	return source.ErrNotFound
}

func convert(err error) error {
	switch {
	case errors.Is(err, library.ErrNotFound):
		return source.ErrNotFound
	case errors.Is(err, library.ErrWrongKind):
		return source.ErrWrongKind
	}
	return err
}
