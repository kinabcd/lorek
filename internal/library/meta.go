package library

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kinabcd/lorek/internal/fsutil"
)

type Kind string

const (
	KindUnknown Kind = ""
	KindNovel   Kind = "novel"
	KindComic   Kind = "comic"
	// KindMixed is a series with both novel and comic books; a book is
	// never mixed.
	KindMixed Kind = "mixed"
)

const (
	StatusOngoing   = "ongoing"
	StatusCompleted = "completed"
)

const (
	seriesFile   = "series.json"
	progressFile = "progress.json"
	comicInfo    = "ComicInfo.xml"
	metaVersion  = 1
)

// coverExts lists the cover file extensions in lookup order.
var coverExts = []string{"jpg", "jpeg", "png", "webp", "avif", "gif"}

// Meta is series.json, in the folder of a series: what is known of the
// series besides its files.
type Meta struct {
	Version int `json:"version"`
	// Type is the type of the books not listed in BookTypes.
	Type Kind `json:"type"`
	// BookTypes is the type of books unlike Type, by book ID.
	BookTypes map[string]Kind `json:"bookTypes,omitempty"`
	Name      string          `json:"name"`
	Authors   []string        `json:"authors"`
	Tags      []string        `json:"tags"`
	Status    string          `json:"status"`
	Summary   string          `json:"summary"`
	ViewMode  string          `json:"viewMode,omitempty"`
	Direction string          `json:"direction,omitempty"`
	Order     *Order          `json:"order,omitempty"`
	// Origins links books to online sources, by book ID.
	Origins map[string]*Origin `json:"origins,omitempty"`
	// Follows links the whole series to online series, for the volumes they
	// add later.
	Follows []Follow `json:"follows,omitempty"`
	// Follow is the single follow of older files, moved to Follows when
	// read.
	Follow *Follow `json:"follow,omitempty"`
	// Origin is the series-wide link of older files, moved to Origins
	// when read.
	Origin    *Origin   `json:"origin,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
}

// Order is the manual ordering of books, and of units by book ID. What it
// does not list comes after, in natural order.
type Order struct {
	Books []string            `json:"books,omitempty"`
	Units map[string][]string `json:"units,omitempty"`
}

func (o *Order) empty() bool {
	if o == nil {
		return true
	}
	for _, u := range o.Units {
		if len(u) > 0 {
			return false
		}
	}
	return len(o.Books) == 0
}

// EditableMeta is the part of series.json the UI edits.
type EditableMeta struct {
	Name      string   `json:"name"`
	Authors   []string `json:"authors"`
	Tags      []string `json:"tags"`
	Status    string   `json:"status"`
	Summary   string   `json:"summary"`
	ViewMode  string   `json:"viewMode,omitempty"`
	Direction string   `json:"direction,omitempty"`
}

func (e *EditableMeta) normalize(kind Kind) error {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		return errors.New("name is empty")
	}
	e.Authors = cleanList(e.Authors)
	e.Tags = cleanList(e.Tags)
	e.Summary = strings.TrimSpace(e.Summary)
	switch e.Status {
	case StatusOngoing, StatusCompleted:
	case "":
		e.Status = StatusOngoing
	default:
		return fmt.Errorf("unknown status %q", e.Status)
	}
	if kind != KindComic && kind != KindMixed {
		e.ViewMode, e.Direction = "", ""
		return nil
	}
	switch e.ViewMode {
	case "", "single", "webtoon":
	default:
		return fmt.Errorf("unknown viewMode %q", e.ViewMode)
	}
	switch e.Direction {
	case "", "ltr", "rtl":
	default:
		return fmt.Errorf("unknown direction %q", e.Direction)
	}
	return nil
}

// cleanList trims the items, drops empty ones and duplicates, keeping order.
func cleanList(items []string) []string {
	out := []string{}
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it != "" && !slices.Contains(out, it) {
			out = append(out, it)
		}
	}
	return out
}

// Progress is progress.json, in the folder of a series: where the reader
// is, and the units finished by book ID.
type Progress struct {
	Version   int                 `json:"version"`
	Book      string              `json:"book"`
	Unit      string              `json:"unit"`
	Page      int                 `json:"page"`
	Position  float64             `json:"position"`
	UpdatedAt time.Time           `json:"updatedAt,omitzero"`
	Finished  map[string][]string `json:"finished"`
}

func (p *Progress) isFinished(book, unit string) bool {
	return p != nil && slices.Contains(p.Finished[book], unit)
}

func (p *Progress) setFinished(book, unit string, finished bool) {
	if p.Finished == nil {
		p.Finished = map[string][]string{}
	}
	list := p.Finished[book]
	i := slices.Index(list, unit)
	switch {
	case finished && i < 0:
		p.Finished[book] = append(list, unit)
	case !finished && i >= 0:
		list = slices.Delete(list, i, i+1)
		if len(list) == 0 {
			delete(p.Finished, book)
		} else {
			p.Finished[book] = list
		}
	}
}

// readJSON reads name inside root into v. It returns false when the file
// does not exist or is empty.
func readJSON(root *os.Root, name string, v any) (bool, error) {
	data, err := root.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return false, nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("parse %s: %w", name, err)
	}
	return true, nil
}

func writeJSON(root *os.Root, name string, v any) error {
	return fsutil.WriteJSONIn(root, name, v)
}

// comicInfoXML holds the ComicInfo.xml fields used for a comic without
// series.json.
type comicInfoXML struct {
	Series  string `xml:"Series"`
	Writer  string `xml:"Writer"`
	Genre   string `xml:"Genre"`
	Summary string `xml:"Summary"`
	// ty:PublishingStatusTachiyomi; the namespace prefix is ignored
	Status string `xml:"PublishingStatusTachiyomi"`
}

func parseComicInfo(r io.Reader) (*comicInfoXML, error) {
	var ci comicInfoXML
	dec := xml.NewDecoder(io.LimitReader(r, 1<<20))
	dec.Strict = false
	if err := dec.Decode(&ci); err != nil {
		return nil, err
	}
	return &ci, nil
}

// splitPeople splits "매사, 앙우" or "甲、乙" into names.
func splitPeople(s string) []string {
	return cleanList(strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '、' || r == '，' || r == ';'
	}))
}
