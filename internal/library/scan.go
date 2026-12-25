package library

import (
	"archive/zip"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"
)

// Unit modes.
const (
	ModeMarkdown = "md"
	ModeCBZ      = "cbz"
	ModeDir      = "dir"
)

// Series is the full view of one series, as GET /api/series/{sid} gives it.
type Series struct {
	ID           string    `json:"id"`
	Type         Kind      `json:"type"`
	Name         string    `json:"name"`
	Authors      []string  `json:"authors"`
	Tags         []string  `json:"tags"`
	Status       string    `json:"status"`
	Summary      string    `json:"summary"`
	ViewMode     string    `json:"viewMode"`
	Direction    string    `json:"direction"`
	MetaSource   string    `json:"metaSource"` // series.json, comicinfo, default
	HasCover     bool      `json:"hasCover"`
	CoverVersion string    `json:"coverVersion"`
	Books        []Book    `json:"books"`
	Follows      []Follow  `json:"follows"`
	Progress     *Progress `json:"progress"`
	ModTime      time.Time `json:"updatedAt"`

	cover string // cover file name, "" when none
	meta  *Meta  // series.json as stored, nil when absent
}

type Book struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Type is novel or comic; unknown for an empty book of a series of
	// unknown type.
	Type  Kind   `json:"type"`
	Units []Unit `json:"units"`
	// Origin is the online source the book downloads from.
	Origin *Origin `json:"origin,omitempty"`
}

type Unit struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Mode     string `json:"mode"`
	Finished bool   `json:"finished"`
}

// Summary is one series in the bookshelf list.
type Summary struct {
	ID           string           `json:"id"`
	Type         Kind             `json:"type"`
	Name         string           `json:"name"`
	Authors      []string         `json:"authors"`
	Tags         []string         `json:"tags"`
	Status       string           `json:"status"`
	HasCover     bool             `json:"hasCover"`
	CoverVersion string           `json:"coverVersion"`
	Books        int              `json:"books"`
	Units        int              `json:"units"`
	Progress     *ProgressSummary `json:"progress"`
	Origins      []OriginRef      `json:"origins,omitempty"`
	Follows      []Follow         `json:"follows,omitempty"`
	ModTime      time.Time        `json:"updatedAt"`
}

type ProgressSummary struct {
	Book      string    `json:"book"`
	Unit      string    `json:"unit"`
	BookTitle string    `json:"bookTitle"`
	UnitTitle string    `json:"unitTitle"`
	Page      int       `json:"page"`
	Finished  int       `json:"finished"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (s *Series) summary() Summary {
	sum := Summary{
		ID:           s.ID,
		Type:         s.Type,
		Name:         s.Name,
		Authors:      s.Authors,
		Tags:         s.Tags,
		Status:       s.Status,
		HasCover:     s.HasCover,
		CoverVersion: s.CoverVersion,
		Books:        len(s.Books),
		ModTime:      s.ModTime,
	}
	sum.Origins = s.Origins()
	sum.Follows = s.Follows
	finished := 0
	for _, b := range s.Books {
		sum.Units += len(b.Units)
		for _, u := range b.Units {
			if u.Finished {
				finished++
			}
		}
	}
	if p := s.Progress; p != nil && (p.Unit != "" || finished > 0) {
		ps := &ProgressSummary{
			Book:      p.Book,
			Unit:      p.Unit,
			BookTitle: DecodeName(p.Book),
			UnitTitle: s.unitTitle(p.Book, p.Unit),
			Page:      p.Page,
			Finished:  finished,
			UpdatedAt: p.UpdatedAt,
		}
		sum.Progress = ps
	}
	return sum
}

// unitTitle is the title of a unit, also of one no longer there.
func (s *Series) unitTitle(bid, uid string) string {
	if _, u := s.FindUnit(bid, uid); u != nil {
		return u.Title
	}
	return UnitTitle(uid)
}

// FindUnit returns the book and unit, or nil.
func (s *Series) FindUnit(bid, uid string) (*Book, *Unit) {
	for i := range s.Books {
		b := &s.Books[i]
		if b.ID != bid {
			continue
		}
		for j := range b.Units {
			if b.Units[j].ID == uid {
				return b, &b.Units[j]
			}
		}
	}
	return nil, nil
}

// BookType returns the type of book bid, or unknown when there is none.
func (s *Series) BookType(bid string) Kind {
	if b := s.FindBook(bid); b != nil {
		return b.Type
	}
	return KindUnknown
}

// HasType reports whether the series has a book of type k, or is of type k.
func (s *Series) HasType(k Kind) bool {
	return s.Type == k || s.Type == KindMixed && (k == KindNovel || k == KindComic)
}

// FollowOf returns how the series follows remote series id of source, or
// nil when it does not.
func (s *Series) FollowOf(source, id string) *Follow {
	for i := range s.Follows {
		if f := &s.Follows[i]; f.Source == source && f.ID == id {
			return f
		}
	}
	return nil
}

func (s *Series) FindBook(bid string) *Book {
	for i := range s.Books {
		if s.Books[i].ID == bid {
			return &s.Books[i]
		}
	}
	return nil
}

// UnitRef points at a unit, used for previous/next links.
type UnitRef struct {
	Book      string `json:"book"`
	Unit      string `json:"unit"`
	Title     string `json:"title"`
	BookTitle string `json:"bookTitle"`
	// Type is that of the book: the next unit of a series of novel and comic
	// books may need the other reader.
	Type Kind `json:"type"`
}

// Neighbors returns the units before and after (bid, uid) across books.
func (s *Series) Neighbors(bid, uid string) (prev, next *UnitRef) {
	var flat []UnitRef
	at := -1
	for _, b := range s.Books {
		for _, u := range b.Units {
			if b.ID == bid && u.ID == uid {
				at = len(flat)
			}
			flat = append(flat, UnitRef{Book: b.ID, Unit: u.ID, Title: u.Title, BookTitle: b.Title, Type: b.Type})
		}
	}
	if at < 0 {
		return nil, nil
	}
	if at > 0 {
		prev = &flat[at-1]
	}
	if at+1 < len(flat) {
		next = &flat[at+1]
	}
	return prev, next
}

// Series reads one series from disk and refreshes its index entry.
func (l *Library) Series(id string) (*Series, error) {
	s, err := l.readSeries(id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	l.update(id, s)
	if s == nil {
		return nil, ErrNotFound
	}
	return s, nil
}

type rawBook struct {
	id   string
	md   []string
	cbz  []string
	dirs []string
}

func (l *Library) readSeries(id string) (*Series, error) {
	if !validID(id) || hidden(id) {
		return nil, ErrNotFound
	}
	fi, err := l.root.Stat(id)
	if err != nil || !fi.IsDir() {
		return nil, ErrNotFound
	}
	entries, err := l.readDir(id)
	if err != nil {
		return nil, err
	}
	s := &Series{ID: id, ModTime: fi.ModTime()}

	var meta Meta
	if ok, err := readJSON(l.root, join(id, seriesFile), &meta); err != nil {
		slog.Warn("ignore invalid series.json", "series", id, "err", err)
	} else if ok {
		meta.migrateFollow()
		s.meta = &meta
	}
	var progress Progress
	if ok, err := readJSON(l.root, join(id, progressFile), &progress); err != nil {
		slog.Warn("ignore invalid progress.json", "series", id, "err", err)
	} else if ok {
		s.Progress = &progress
	}

	var books []rawBook
	coverRank := len(coverExts)
	for _, e := range entries {
		name := e.Name()
		if hidden(name) {
			continue
		}
		rel := join(id, name)
		if l.isDir(rel, e) {
			b, err := l.readBook(rel, name)
			if err != nil {
				return nil, err
			}
			books = append(books, b)
			continue
		}
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "cover.") && l.isFile(rel, e) {
			if i := slices.Index(coverExts, strings.TrimPrefix(lower, "cover.")); i >= 0 && i < coverRank {
				coverRank = i
				s.cover = name
			}
		}
	}

	kinds := bookKinds(s.meta, books)
	s.Type = seriesKind(s.meta, kinds)
	var order *Order
	if s.meta != nil {
		order = s.meta.Order
	}
	bookIDs := make([]string, len(books))
	byID := map[string]rawBook{}
	for i, b := range books {
		bookIDs[i] = b.id
		byID[b.id] = b
	}
	var orderBooks []string
	if order != nil {
		orderBooks = order.Books
	}
	for _, bid := range applyOrder(bookIDs, orderBooks) {
		rb := byID[bid]
		book := Book{ID: bid, Title: DecodeName(bid), Type: kinds[bid], Units: []Unit{}}
		var unitIDs []string
		modes := map[string]string{}
		switch book.Type {
		case KindNovel:
			for _, u := range rb.md {
				unitIDs = append(unitIDs, u)
				modes[u] = ModeMarkdown
			}
		case KindComic:
			for _, u := range rb.cbz {
				unitIDs = append(unitIDs, u)
				modes[u] = ModeCBZ
			}
			for _, u := range rb.dirs {
				unitIDs = append(unitIDs, u)
				modes[u] = ModeDir
			}
		}
		var orderUnits []string
		if order != nil {
			orderUnits = order.Units[bid]
		}
		for _, uid := range applyOrder(unitIDs, orderUnits) {
			book.Units = append(book.Units, Unit{
				ID:       uid,
				Title:    UnitTitle(uid),
				Mode:     modes[uid],
				Finished: s.Progress.isFinished(bid, uid),
			})
		}
		s.Books = append(s.Books, book)
	}
	if s.Books == nil {
		s.Books = []Book{}
	}
	s.Follows = []Follow{}

	if s.meta != nil && s.meta.Origin != nil {
		ids := make([]string, len(s.Books))
		for i, b := range s.Books {
			ids[i] = b.ID
		}
		s.meta.migrateOrigin(ids)
	}
	s.applyMeta(l)
	s.addOnlineUnits(order)
	switch {
	case s.cover != "":
		s.HasCover = true
		if cfi, err := l.root.Stat(join(id, s.cover)); err == nil {
			s.CoverVersion = fmt.Sprintf("c%x", cfi.ModTime().UnixNano())
		}
	case s.HasType(KindComic):
		if b, u := s.firstUnit(); u != nil {
			s.HasCover = true
			s.CoverVersion = "p-" + b.ID + "/" + u.ID
		}
	}
	return s, nil
}

func (l *Library) readBook(rel, id string) (rawBook, error) {
	b := rawBook{id: id}
	entries, err := l.readDir(rel)
	if err != nil {
		return b, err
	}
	for _, e := range entries {
		name := e.Name()
		if hidden(name) {
			continue
		}
		child := join(rel, name)
		lower := strings.ToLower(name)
		switch {
		case l.isDir(child, e):
			b.dirs = append(b.dirs, name)
		case strings.HasSuffix(lower, ".md") && len(name) > 3:
			b.md = append(b.md, name)
		case strings.HasSuffix(lower, ".cbz") && len(name) > 4:
			b.cbz = append(b.cbz, name)
		}
	}
	return b, nil
}

// bookKinds tells the type of each book: the one series.json gives it, else
// the one series.json gives the series, else the one its contents show.
// Markdown wins over directories because novel books may hold an images/
// directory, which alone does not make a comic. A book whose type is still
// unknown gets that of the other books when they are all of one type.
func bookKinds(meta *Meta, books []rawBook) map[string]Kind {
	out := map[string]Kind{}
	seen := map[Kind]bool{}
	for _, b := range books {
		k := KindUnknown
		switch {
		case meta != nil && known(meta.BookTypes[b.id]):
			k = meta.BookTypes[b.id]
		case meta != nil && known(meta.Type):
			k = meta.Type
		case len(b.md) > 0:
			k = KindNovel
		case len(b.cbz) > 0 || slices.ContainsFunc(b.dirs, func(d string) bool { return !strings.EqualFold(d, "images") }):
			k = KindComic
		}
		out[b.id] = k
		seen[k] = true
	}
	if seen[KindUnknown] && seen[KindNovel] != seen[KindComic] {
		fill := KindNovel
		if seen[KindComic] {
			fill = KindComic
		}
		for id, k := range out {
			if k == KindUnknown {
				out[id] = fill
			}
		}
	}
	return out
}

// seriesKind is the type of a series of books of the given types: theirs
// when they share one, mixed when they do not, and with no book of known
// type the one series.json gives.
func seriesKind(meta *Meta, kinds map[string]Kind) Kind {
	novel, comic := false, false
	for _, k := range kinds {
		novel = novel || k == KindNovel
		comic = comic || k == KindComic
	}
	switch {
	case novel && comic:
		return KindMixed
	case novel:
		return KindNovel
	case comic:
		return KindComic
	case meta != nil && known(meta.Type):
		return meta.Type
	}
	return KindUnknown
}

// known reports whether k is the type of a book.
func known(k Kind) bool {
	return k == KindNovel || k == KindComic
}

// applyOrder sorts names naturally, then moves the ones listed in order to
// the front in that order.
func applyOrder(names, order []string) []string {
	names = slices.Clone(names)
	SortNatural(names)
	if len(order) == 0 {
		return names
	}
	out := make([]string, 0, len(names))
	used := map[string]bool{}
	for _, o := range order {
		if !used[o] && slices.Contains(names, o) {
			out = append(out, o)
			used[o] = true
		}
	}
	for _, n := range names {
		if !used[n] {
			out = append(out, n)
		}
	}
	return out
}

// firstUnit returns the first unit of a comic book that is a file, or nil.
func (s *Series) firstUnit() (*Book, *Unit) {
	for i := range s.Books {
		if s.Books[i].Type != KindComic {
			continue
		}
		for j := range s.Books[i].Units {
			if s.Books[i].Units[j].Mode != ModeOnline {
				return &s.Books[i], &s.Books[i].Units[j]
			}
		}
	}
	return nil, nil
}

// applyMeta fills the displayed metadata from series.json; without one, from
// the ComicInfo.xml of a comic; what is still empty gets the defaults.
func (s *Series) applyMeta(l *Library) {
	s.Name = DecodeName(s.ID)
	s.Authors, s.Tags = []string{}, []string{}
	s.Status = StatusOngoing
	s.MetaSource = "default"
	if m := s.meta; m != nil {
		s.MetaSource = seriesFile
		for i := range s.Books {
			s.Books[i].Origin = m.Origins[s.Books[i].ID]
		}
		s.Follows = append([]Follow{}, m.Follows...)
		if strings.TrimSpace(m.Name) != "" {
			s.Name = m.Name
		}
		s.Authors = cleanList(m.Authors)
		s.Tags = cleanList(m.Tags)
		if m.Status == StatusCompleted {
			s.Status = StatusCompleted
		}
		s.Summary = m.Summary
		if s.HasType(KindComic) {
			s.ViewMode, s.Direction = m.ViewMode, m.Direction
		}
		return
	}
	if !s.HasType(KindComic) {
		return
	}
	b, u := s.firstUnit()
	if u == nil {
		return
	}
	ci, err := l.readComicInfo(join(s.ID, b.ID, u.ID), u.Mode)
	if err != nil || ci == nil {
		return
	}
	s.MetaSource = "comicinfo"
	s.Authors = splitPeople(ci.Writer)
	s.Tags = splitPeople(ci.Genre)
	if strings.EqualFold(strings.TrimSpace(ci.Status), "completed") {
		s.Status = StatusCompleted
	}
	s.Summary = strings.TrimSpace(ci.Summary)
}

// readComicInfo reads ComicInfo.xml from a chapter directory or cbz. It
// returns nil when the chapter has none.
func (l *Library) readComicInfo(rel, mode string) (*comicInfoXML, error) {
	switch mode {
	case ModeDir:
		f, err := l.root.Open(join(rel, comicInfo))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		defer f.Close()
		return parseComicInfo(f)
	case ModeCBZ:
		z, closer, err := l.openZip(rel)
		if err != nil {
			return nil, err
		}
		defer closer()
		for _, zf := range z.File {
			if strings.EqualFold(path.Clean(zf.Name), comicInfo) {
				return parseZipComicInfo(zf)
			}
		}
	}
	return nil, nil
}

func parseZipComicInfo(zf *zip.File) (*comicInfoXML, error) {
	r, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return parseComicInfo(r)
}
