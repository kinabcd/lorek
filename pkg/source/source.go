// Package source defines the read-only interface shared by every place
// series can come from (spec §7): the local contents directory and online
// sources such as Suwayomi servers (spec §8).
package source

import (
	"context"
	"errors"
	"io"
	"time"
)

type Kind string

const (
	KindNovel Kind = "novel"
	KindComic Kind = "comic"
)

// ErrWrongKind is returned by Article for a comic and by the page methods
// for a novel.
var ErrWrongKind = errors.New("wrong series type")

// ErrInvalid is returned for a request the source cannot serve, such as an
// unknown browse mode.
var ErrInvalid = errors.New("invalid request")

// ErrNotFound is returned when a series, book, unit or page does not exist.
var ErrNotFound = errors.New("not found")

type Info struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

type SeriesSummary struct {
	ID      string   `json:"id"`
	Kind    Kind     `json:"type"`
	Name    string   `json:"name"`
	Authors []string `json:"authors"`
	Tags    []string `json:"tags"`
	Status  string   `json:"status"` // "ongoing" | "completed"
}

type SeriesDetail struct {
	SeriesSummary
	Summary string `json:"summary"`
	// URL is the page of the series on its original site, when known.
	URL   string `json:"url,omitempty"`
	Books []Book `json:"books"`
}

type Book struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Units []Unit `json:"units"`
}

type Unit struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Online sources may also give these.
	Number   float64   `json:"number,omitempty"`
	Group    string    `json:"group,omitempty"` // scanlator
	Uploaded time.Time `json:"uploaded,omitzero"`
}

type Page struct {
	Name string `json:"name"`
	W    int    `json:"w"` // 0 when unknown
	H    int    `json:"h"`
}

// Source is a read-only provider of novels and comics.
type Source interface {
	Info() Info
	Series(ctx context.Context, seriesID string) (*SeriesDetail, error)
	// Cover returns the cover image and its content type.
	Cover(ctx context.Context, seriesID string) (io.ReadCloser, string, error)
	Article(ctx context.Context, seriesID, bookID, unitID string) (markdown string, err error)
	Pages(ctx context.Context, seriesID, bookID, unitID string) ([]Page, error)
	// OpenPage returns page index of a chapter and its content type.
	OpenPage(ctx context.Context, seriesID, bookID, unitID string, index int) (io.ReadCloser, string, error)
}

// Catalog is a place to browse inside an online source, such as one of the
// sites a Suwayomi server has extensions for.
type Catalog struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Lang   string `json:"lang"`
	NSFW   bool   `json:"nsfw"`
	Latest bool   `json:"latest"` // supports BrowseLatest
}

// Category is a shelf of the source's own library.
type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type BrowseMode string

const (
	BrowseLibrary BrowseMode = "library" // the source's own library
	BrowsePopular BrowseMode = "popular"
	BrowseLatest  BrowseMode = "latest"
	BrowseSearch  BrowseMode = "search"
)

type BrowseRequest struct {
	Mode     BrowseMode
	Catalog  string // for popular, latest and search
	Category string // for library; "" for all
	Query    string
	Page     int // starts at 1
}

// Item is one browse result.
type Item struct {
	SeriesSummary
	InLibrary  bool     `json:"inLibrary"`  // in the source's own library
	Categories []string `json:"categories"` // library category IDs
}

// Online is a source on another server. A series has one or more books
// (volumes); comics usually have a single book "-". Unit IDs are unique
// within a series, across its books.
type Online interface {
	Source
	Catalogs(ctx context.Context) ([]Catalog, []Category, error)
	Browse(ctx context.Context, req BrowseRequest) (items []Item, hasMore bool, err error)
	// Refresh fetches the series and its chapter list from the original site
	// again.
	Refresh(ctx context.Context, seriesID string) error
	// Asset returns a file that the markdown of a unit refers to with a
	// relative path, such as an illustration, and its content type.
	Asset(ctx context.Context, seriesID, bookID, unitID, path string) (io.ReadCloser, string, error)
}

// OnlineBook is the book of a series of an online source that has only one,
// as comics usually do.
const OnlineBook = "-"

// RemoteError is a failure on the other side of an online source: the site
// or server it reads from, or the plugin process serving it.
type RemoteError struct {
	Msg string
}

func (e *RemoteError) Error() string { return e.Msg }

// IsRemote reports whether err is a RemoteError.
func IsRemote(err error) bool {
	var e *RemoteError
	return errors.As(err, &e)
}

type backgroundKey struct{}

// WithBackground marks requests made with ctx as background work, such as
// downloads and automatic updates, which a source may serve more slowly
// than what a person is reading.
func WithBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

// IsBackground reports whether ctx is marked by WithBackground.
func IsBackground(ctx context.Context) bool {
	b, _ := ctx.Value(backgroundKey{}).(bool)
	return b
}
