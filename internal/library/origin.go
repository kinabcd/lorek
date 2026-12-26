package library

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/kinabcd/lorek/internal/fsutil"
)

// Origin links a book to a series of an online source: the chapters downloaded
// from there go into that book.
type Origin struct {
	Source string `json:"source"` // config source ID
	ID     string `json:"id"`     // series ID in that source
	// Book is the book of the remote series whose chapters go here, for
	// series of several books such as novels; "" takes every chapter.
	Book string `json:"book,omitempty"`
	// Units maps a remote chapter ID to the unit downloaded from it: its ID,
	// or "<book>/<unit>" when it was moved to another book of the series. A
	// chapter not downloaded is here only when its online unit was moved so.
	Units map[string]string `json:"units,omitempty"`
	// NoAutoUpdate leaves the book out of the automatic check for new
	// chapters.
	NoAutoUpdate bool `json:"noAutoUpdate,omitempty"`
	// NoAutoDownload has that check only update Chapters, not download.
	NoAutoDownload bool `json:"noAutoDownload,omitempty"`
	// Hidden lists remote chapters not wanted in the book: the series page
	// does not offer them, and automatic updates and "download all" skip
	// them. Downloading one anyway takes it off the list.
	Hidden []string `json:"hidden,omitempty"`
	// Chapters is the chapter list of the remote book, in the order of the
	// source, as last fetched: those not downloaded are online units.
	Chapters []OriginChapter `json:"chapters,omitempty"`
}

// IsHidden reports whether remote chapter id is hidden from the book.
func (o *Origin) IsHidden(id string) bool {
	return o != nil && slices.Contains(o.Hidden, id)
}

// Follow links a series to an online series: a volume that appears there later
// becomes a new book, linked to it, and all its chapters are downloaded,
// unless told not to. The books are linked one by one with Origin.
type Follow struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	// NoAutoUpdate stops looking for new volumes.
	NoAutoUpdate bool `json:"noAutoUpdate,omitempty"`
	// NoAutoDownload leaves the chapters of new volumes online.
	NoAutoDownload bool `json:"noAutoDownload,omitempty"`
}

// migrateFollow moves the single follow of older series.json files to
// Follows.
func (m *Meta) migrateFollow() {
	if m.Follow == nil {
		return
	}
	f := *m.Follow
	m.Follow = nil
	m.Follows = addFollow(slices.Clone(m.Follows), f)
}

// addFollow adds f to list, or when list has the same remote series, keeps
// the update mode of the two that does more.
func addFollow(list []Follow, f Follow) []Follow {
	for i := range list {
		if list[i].Source == f.Source && list[i].ID == f.ID {
			a, b := list[i].UpdateMode(), f.UpdateMode()
			switch {
			case a == UpdateDownload || b == UpdateDownload:
				a = UpdateDownload
			case a == UpdateCatalog || b == UpdateCatalog:
				a = UpdateCatalog
			}
			list[i].SetUpdateMode(a)
			return list
		}
	}
	return append(list, f)
}

// OriginRef is the part of a book origin shown on the bookshelf.
type OriginRef struct {
	Book       string `json:"book"`
	Source     string `json:"source"`
	ID         string `json:"id"`
	RemoteBook string `json:"remoteBook,omitempty"`
}

// migrateOrigin moves the series-wide origin of older series.json files to
// the book its units are in.
func (m *Meta) migrateOrigin(books []string) {
	o := m.Origin
	if o == nil {
		return
	}
	m.Origin = nil
	count := map[string]int{}
	for _, ref := range o.Units {
		if b, _, ok := strings.Cut(ref, "/"); ok {
			count[b]++
		}
	}
	book := ""
	for _, b := range books {
		if book == "" || count[b] > count[book] {
			book = b
		}
	}
	if count[book] == 0 {
		switch {
		case slices.Contains(books, "-"):
			book = "-"
		case len(books) > 0:
			book = books[len(books)-1]
		default:
			return
		}
	}
	if m.Origins[book] != nil {
		return
	}
	units := map[string]string{}
	for ch, ref := range o.Units {
		if b, u, ok := strings.Cut(ref, "/"); ok && b == book {
			units[ch] = u
		}
	}
	m.Origins = maps.Clone(m.Origins)
	if m.Origins == nil {
		m.Origins = map[string]*Origin{}
	}
	m.Origins[book] = &Origin{Source: o.Source, ID: o.ID, Units: units, NoAutoUpdate: o.NoAutoUpdate, NoAutoDownload: o.NoAutoDownload}
}

// Origins lists the books linked to online sources.
func (s *Series) Origins() []OriginRef {
	var out []OriginRef
	for _, b := range s.Books {
		if o := b.Origin; o != nil {
			out = append(out, OriginRef{b.ID, o.Source, o.ID, o.Book})
		}
	}
	return out
}

// unitAt reads value ref of the Units of book bid: the book and ID of the
// unit.
func unitAt(bid, ref string) (book, uid string) {
	if b, u, ok := strings.Cut(ref, "/"); ok {
		return b, u
	}
	return bid, ref
}

// refTo is the value in the Units of book bid for unit uid of book.
func refTo(bid, book, uid string) string {
	if book == bid {
		return uid
	}
	return book + "/" + uid
}

// OriginUnit returns the unit downloaded for a remote chapter of book bid,
// when it still exists, and the book it is in, which is another one when it
// was moved there.
func (s *Series) OriginUnit(bid, chapter string) (book, uid string, ok bool) {
	b := s.FindBook(bid)
	if b == nil || b.Origin == nil {
		return "", "", false
	}
	ref, ok := b.Origin.Units[chapter]
	if !ok {
		return "", "", false
	}
	book, uid = unitAt(bid, ref)
	_, u := s.FindUnit(book, uid)
	return book, uid, u != nil && uid != OnlineUnit(chapter)
}

// FindOrigin returns the series linked to a remote series and its first
// book linked there, or "" when there is none. bid is "" for a series that
// follows the remote series without a linked book yet.
func (l *Library) FindOrigin(source, id string) (sid, bid string) {
	for _, sum := range l.List() {
		for _, o := range sum.Origins {
			if o.Source == source && o.ID == id {
				return sum.ID, o.Book
			}
		}
		for _, f := range sum.Follows {
			if f.Source == source && f.ID == id {
				return sum.ID, ""
			}
		}
	}
	return "", ""
}

// Follow makes series sid follow a remote series too. Following one it
// already follows sets its update mode.
func (l *Library) Follow(sid string, f Follow) (*Series, error) {
	return l.changeFollows(sid, func(list []Follow) ([]Follow, error) {
		for i := range list {
			if list[i].Source == f.Source && list[i].ID == f.ID {
				list[i] = f
				return list, nil
			}
		}
		return append(list, f), nil
	})
}

// Unfollow stops series sid from following remote series id of source.
func (l *Library) Unfollow(sid, source, id string) (*Series, error) {
	return l.changeFollows(sid, func(list []Follow) ([]Follow, error) {
		out := slices.DeleteFunc(list, func(f Follow) bool { return f.Source == source && f.ID == id })
		if len(out) == len(list) {
			return nil, ErrNotFound
		}
		return out, nil
	})
}

// SetFollowUpdate sets what is done about new volumes of remote series id
// of source.
func (l *Library) SetFollowUpdate(sid, source, id string, mode UpdateMode) (*Series, error) {
	if !mode.Valid() {
		return nil, invalid("update mode %q", mode)
	}
	return l.changeFollows(sid, func(list []Follow) ([]Follow, error) {
		for i := range list {
			if list[i].Source == source && list[i].ID == id {
				list[i].SetUpdateMode(mode)
				return list, nil
			}
		}
		return nil, ErrNotFound
	})
}

func (l *Library) changeFollows(sid string, change func(list []Follow) ([]Follow, error)) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	m := metaForWrite(s)
	list, err := change(slices.Clone(m.Follows))
	if err != nil {
		return nil, err
	}
	if m.Follows = list; len(list) == 0 {
		m.Follows = nil
	}
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// OriginBook returns the book linked to book rbook of a remote series, or
// nil.
func (s *Series) OriginBook(source, id, rbook string) *Book {
	for i := range s.Books {
		if o := s.Books[i].Origin; o != nil && o.Source == source && o.ID == id && (o.Book == "" || o.Book == rbook) {
			return &s.Books[i]
		}
	}
	return nil
}

// changeOrigin changes the origin of book bid of a series under the
// series lock; change gets a copy, or nil, and returns the new origin.
func (l *Library) changeOrigin(sid, bid string, change func(o *Origin) (*Origin, error)) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.bookOf(sid, bid, "")
	if err != nil {
		return nil, err
	}
	m := metaForWrite(s)
	var cur *Origin
	if o := m.Origins[bid]; o != nil {
		c := *o
		c.Units = maps.Clone(o.Units)
		c.Hidden = slices.Clone(o.Hidden)
		cur = &c
	}
	next, err := change(cur)
	if err != nil {
		return nil, err
	}
	m.Origins = maps.Clone(m.Origins)
	if next == nil {
		delete(m.Origins, bid)
	} else {
		if m.Origins == nil {
			m.Origins = map[string]*Origin{}
		}
		m.Origins[bid] = next
	}
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// Link points book bid to book rbook of a remote series ("" for all its
// chapters), with units mapping the chapter IDs there to units of the book.
// The update mode is kept, and so are the hidden chapters when
// the book stays linked to the same remote series.
func (l *Library) Link(sid, bid, source, id, rbook string, units map[string]string) (*Series, error) {
	return l.changeOrigin(sid, bid, func(o *Origin) (*Origin, error) {
		n := &Origin{Source: source, ID: id, Book: rbook, Units: maps.Clone(units)}
		if o != nil {
			n.setUpdateMode(o.UpdateMode())
			if o.Source == source && o.ID == id && o.Book == rbook {
				n.Hidden, n.Chapters = o.Hidden, o.Chapters
			}
		}
		return n, nil
	})
}

// SetHidden hides remote chapters from book bid, or shows them again. A
// hidden chapter leaves the manual order: shown again, it goes back after
// the chapter before it.
func (l *Library) SetHidden(sid, bid string, chapters []string, hidden bool) (*Series, error) {
	if hidden {
		s, err := l.Series(sid)
		if err != nil {
			return nil, err
		}
		if err := l.changeMeta(sid, func(m *Meta) {
			for _, ch := range chapters {
				dropFromOrder(m, s.onlineBook(bid, ch), []string{OnlineUnit(ch)})
			}
		}); err != nil {
			return nil, err
		}
	}
	return l.changeOrigin(sid, bid, func(o *Origin) (*Origin, error) {
		if o == nil {
			return nil, invalid("book has no origin")
		}
		for _, ch := range chapters {
			i := slices.Index(o.Hidden, ch)
			switch {
			case hidden && i < 0 && ch != "":
				o.Hidden = append(o.Hidden, ch)
			case !hidden && i >= 0:
				o.Hidden = slices.Delete(o.Hidden, i, i+1)
			}
		}
		if len(o.Hidden) == 0 {
			o.Hidden = nil
		}
		return o, nil
	})
}

// ChapterRef is a remote chapter of the online book that Book is linked to.
type ChapterRef struct {
	Book    string
	Chapter string
}

// OriginChapters lists the remote chapters that unit uid of book bid was
// downloaded from, those of other books it was moved from included.
func (s *Series) OriginChapters(bid, uid string) []ChapterRef {
	var out []ChapterRef
	for _, b := range s.Books {
		if b.Origin == nil {
			continue
		}
		for _, ch := range slices.Sorted(maps.Keys(b.Origin.Units)) {
			if b.Origin.Units[ch] == refTo(b.ID, bid, uid) {
				out = append(out, ChapterRef{b.ID, ch})
			}
		}
	}
	return out
}

// downloaded records that remote chapter went into unit uid of origin o:
// a copy of o, with the chapter no longer hidden.
func downloaded(o *Origin, chapter, uid string) *Origin {
	n := *o
	n.Units = maps.Clone(o.Units)
	if n.Units == nil {
		n.Units = map[string]string{}
	}
	n.Units[chapter] = uid
	n.Hidden = slices.DeleteFunc(slices.Clone(o.Hidden), func(x string) bool { return x == chapter })
	if len(n.Hidden) == 0 {
		n.Hidden = nil
	}
	return &n
}

// Unlink removes the online source of book bid. Its online units go, with
// their place in the manual order and their progress.
func (l *Library) Unlink(sid, bid string) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.bookOf(sid, bid, "")
	if err != nil {
		return nil, err
	}
	m := metaForWrite(s)
	if m.Origins[bid] == nil {
		return s, nil
	}
	m.Origins = maps.Clone(m.Origins)
	delete(m.Origins, bid)
	p := s.Progress
	for _, b := range s.Books {
		// The online units of the book, wherever they are; those moved into
		// it from another book stay.
		goes := func(uid string) bool {
			if !isOnline(uid) {
				return false
			}
			from, _ := s.OnlineSource(b.ID, uid)
			return from == nil && b.ID == bid || from != nil && from.ID == bid
		}
		if m.Order != nil {
			dropFromOrder(&m, b.ID, slices.DeleteFunc(slices.Clone(m.Order.Units[b.ID]), func(x string) bool { return !goes(x) }))
		}
		if n := dropProgress(p, b.ID, goes); n != nil {
			p = n
		}
	}
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	if p != s.Progress {
		if err := l.writeProgress(sid, *p); err != nil {
			return nil, err
		}
	}
	return l.done(sid)
}

// SetUpdateMode sets what is done about new chapters of book bid.
func (l *Library) SetUpdateMode(sid, bid string, mode UpdateMode) (*Series, error) {
	if !mode.Valid() {
		return nil, invalid("update mode %q", mode)
	}
	return l.changeOrigin(sid, bid, func(o *Origin) (*Origin, error) {
		if o == nil {
			return nil, invalid("book has no origin")
		}
		o.setUpdateMode(mode)
		return o, nil
	})
}

// ImportChapter adds the cbz read from r to comic book bid, which must be
// linked to a source. The unit is named after title, with " (2)", " (3)"…
// added when the name is taken, and recorded under the remote chapter ID. It
// goes into the book the online unit of the chapter was moved to, if any.
func (l *Library) ImportChapter(sid, bid, title, chapter string, r io.Reader) (*Series, string, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.bookOf(sid, bid, KindComic)
	if err != nil {
		return nil, "", err
	}
	if s.FindBook(bid).Origin == nil {
		return nil, "", invalid("book has no origin")
	}
	to := s.onlineBook(bid, chapter)
	book := join(sid, to)
	uid := ""
	for i := 1; uid == ""; i++ {
		name := title
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", title, i)
		}
		base, err := encode(name)
		if err != nil {
			return nil, "", err
		}
		if !l.taken(book, base+".cbz") {
			uid = base + ".cbz"
		}
	}
	tmp := join(book, fsutil.TempName(uid))
	if err := l.copyTo(tmp, r); err != nil {
		return nil, "", err
	}
	if err := l.checkCBZ(tmp); err != nil {
		l.root.Remove(tmp)
		return nil, "", invalid("%s: %v", title, err)
	}
	if err := l.root.Rename(tmp, join(book, uid)); err != nil {
		l.root.Remove(tmp)
		return nil, "", err
	}
	s, err = l.readSeries(sid)
	if err != nil {
		return nil, "", err
	}
	m := metaForWrite(s)
	if o := m.Origins[bid]; o != nil {
		m.Origins = maps.Clone(m.Origins)
		m.Origins[bid] = downloaded(o, chapter, refTo(bid, to, uid))
		if err := l.adopt(sid, &m, s.Progress, to, chapter, uid); err != nil {
			return nil, "", err
		}
		if err := l.writeMeta(sid, m); err != nil {
			return nil, "", err
		}
	}
	s, err = l.done(sid)
	return s, uid, err
}

// adopt makes unit uid, just downloaded from remote chapter ch, take the
// place of the chapter's online unit: in the manual order of meta m, and in
// the reading progress p, which is written.
func (l *Library) adopt(sid string, m *Meta, p *Progress, bid, ch, uid string) error {
	if n := renameUnit(m, p, bid, OnlineUnit(ch), uid); n != nil {
		return l.writeProgress(sid, *n)
	}
	return nil
}

// changeMeta changes series.json under the series lock.
func (l *Library) changeMeta(sid string, change func(m *Meta)) error {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return err
	}
	m := metaForWrite(s)
	change(&m)
	return l.writeMeta(sid, m)
}

// ArticleImage is an image of a downloaded article: Ref is how the markdown
// refers to it, Ext its extension such as ".jpg".
type ArticleImage struct {
	Ref  string
	Ext  string
	Data []byte
}

// ImportArticle adds a downloaded article to novel book bid, which must be
// linked to a source. The unit is named and placed like ImportChapter does
// it; the images go under images/ and the markdown is changed to
// refer to them there. catalog, when given, is the chapter IDs of the
// remote book in the order of the source: the units downloaded from it are
// then ordered so, keeping an order changed by hand (see catalogOrder).
func (l *Library) ImportArticle(sid, bid, title, chapter, markdown string, images []ArticleImage, catalog []string) (*Series, string, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.bookOf(sid, bid, KindNovel)
	if err != nil {
		return nil, "", err
	}
	if s.FindBook(bid).Origin == nil {
		return nil, "", invalid("book has no origin")
	}
	to := s.onlineBook(bid, chapter)
	book := join(sid, to)
	uid := ""
	for i := 1; uid == ""; i++ {
		name := title
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", title, i)
		}
		base, err := encode(name)
		if err != nil {
			return nil, "", err
		}
		if !l.taken(book, base+".md") {
			uid = base + ".md"
		}
	}
	if len(images) > 0 {
		dir := join(book, "images")
		if err := l.root.MkdirAll(dir, 0o755); err != nil {
			return nil, "", err
		}
		// Markdown link targets cannot hold spaces and the like.
		safe := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
				return r
			}
			return '_'
		}, strings.TrimSuffix(uid, ".md"))
		n := 1
		for _, img := range images {
			if imageType("x"+img.Ext) == "" {
				return nil, "", invalid("%s: not an image", img.Ref)
			}
			file := ""
			for ; file == "" || l.taken(dir, file); n++ {
				file = fmt.Sprintf("%s-%03d%s", safe, n, img.Ext)
			}
			if err := fsutil.WriteFileIn(l.root, join(dir, file), 0o644, func(w io.Writer) error {
				_, err := w.Write(img.Data)
				return err
			}); err != nil {
				return nil, "", err
			}
			markdown = strings.ReplaceAll(markdown, "]("+img.Ref+")", "](images/"+file+")")
			markdown = strings.ReplaceAll(markdown, "]("+img.Ref+" ", "](images/"+file+" ")
		}
	}
	if err := l.writeText(join(book, uid), markdown); err != nil {
		return nil, "", err
	}
	m := metaForWrite(s)
	if o := m.Origins[bid]; o != nil {
		n := downloaded(o, chapter, refTo(bid, to, uid))
		m.Origins = maps.Clone(m.Origins)
		m.Origins[bid] = n
		if err := l.adopt(sid, &m, s.Progress, to, chapter, uid); err != nil {
			return nil, "", err
		}
		if len(catalog) > 0 && to == bid {
			own := maps.Clone(n.Units)
			maps.DeleteFunc(own, func(_, ref string) bool { return strings.Contains(ref, "/") })
			m.Order = catalogOrder(m.Order, bid, own, catalog, chapter)
		}
		if err := l.writeMeta(sid, m); err != nil {
			return nil, "", err
		}
	}
	s, err = l.done(sid)
	return s, uid, err
}

// catalogOrder returns order after chapter of the source became a unit of
// book bid (units maps the chapter IDs of the book to its units; catalog
// lists the chapters in the order of the source). A book without an order
// gets one in the order of the source: by name 後記 would come before 第1話.
// A book with one keeps it, as it may have been changed by hand: the new unit
// goes after the unit of the chapter before it in the source, or before that
// of the chapter after it, or else last.
func catalogOrder(order *Order, bid string, units map[string]string, catalog []string, chapter string) *Order {
	o := Order{Units: map[string][]string{}}
	if order != nil {
		o.Books = order.Books
		maps.Copy(o.Units, order.Units)
	}
	list := slices.Clone(o.Units[bid])
	defer func() { o.Units[bid] = list }()
	if len(list) == 0 {
		for _, ch := range catalog {
			if u := units[ch]; u != "" && !slices.Contains(list, u) {
				list = append(list, u)
			}
		}
		return &o
	}
	uid := units[chapter]
	if uid == "" || slices.Contains(list, uid) {
		return &o
	}
	at := slices.Index(catalog, chapter)
	if at < 0 {
		list = append(list, uid)
		return &o
	}
	for k := at - 1; k >= 0; k-- {
		if i := slices.Index(list, units[catalog[k]]); units[catalog[k]] != "" && i >= 0 {
			list = slices.Insert(list, i+1, uid)
			return &o
		}
	}
	for _, ch := range catalog[at+1:] {
		if i := slices.Index(list, units[ch]); units[ch] != "" && i >= 0 {
			list = slices.Insert(list, i, uid)
			return &o
		}
	}
	list = append(list, uid)
	return &o
}

// lists reports whether the online book has chapter ch, as last fetched.
func (o *Origin) lists(ch string) bool {
	return slices.ContainsFunc(o.Chapters, func(c OriginChapter) bool { return c.ID == ch })
}

// chaptersIn returns the remote chapters unit uid of book bid stands for that
// it can stand for in book toBook as well: those in the chapter list of the
// online book toBook is linked to, of the same online series, without a unit
// there. The source may have moved a chapter to another of its books.
func (s *Series) chaptersIn(bid, uid, toBook string) []string {
	to := s.FindBook(toBook)
	if to == nil || to.Origin == nil {
		return nil
	}
	var out []string
	for _, r := range s.OriginChapters(bid, uid) {
		if _, _, taken := s.OriginUnit(toBook, r.Chapter); !taken && s.FindBook(r.Book).Origin.sameSeries(to.Origin) &&
			to.Origin.lists(r.Chapter) && !slices.Contains(out, r.Chapter) {
			out = append(out, r.Chapter)
		}
	}
	return out
}

func (o *Origin) sameSeries(p *Origin) bool {
	return o.Source == p.Source && o.ID == p.ID
}

// orderWith is the manual order list of book bid with unit nid added: in the
// place its online units for chapters are shown at, or else at the end.
func (s *Series) orderWith(bid string, list, chapters []string, nid string) []string {
	if len(chapters) > 0 {
		var shown []string
		put := false
		for _, u := range s.FindBook(bid).Units {
			if ch, ok := OnlineChapter(u.ID); !ok || !slices.Contains(chapters, ch) {
				shown = append(shown, u.ID)
			} else if !put {
				shown, put = append(shown, nid), true
			}
		}
		if put {
			return shown
		}
	}
	return append(slices.Clone(list), nid)
}

// originsAfterMove updates the origins of meta m after unit uid of book bid
// became nid in book toBook, and reports whether they changed. The unit goes
// on standing for its remote chapters, in the books they are chapters of.
// Those in chapters (see chaptersIn) are given to toBook, and leave a book
// that does not list them any more.
func originsAfterMove(m *Meta, bid, uid, toBook, nid string, chapters []string) bool {
	changed := false
	origins := maps.Clone(m.Origins)
	for id, o := range m.Origins {
		n := *o
		n.Units = maps.Clone(o.Units)
		own := false
		for ch, ref := range o.Units {
			if ref != refTo(id, bid, uid) {
				continue
			}
			own = true
			if slices.Contains(chapters, ch) && o.sameSeries(m.Origins[toBook]) && !o.lists(ch) {
				delete(n.Units, ch)
			} else {
				n.Units[ch] = refTo(id, toBook, nid)
			}
		}
		if own {
			origins[id] = &n
			changed = true
		}
	}
	for _, ch := range chapters {
		origins[toBook] = downloaded(origins[toBook], ch, nid)
		changed = true
	}
	if changed {
		m.Origins = origins
	}
	return changed
}

// renameRefs returns origins with their units in other books following those
// books to their new names; units in a book renamed to "" are dropped.
func renameRefs(origins map[string]*Origin, names map[string]string) map[string]*Origin {
	out := maps.Clone(origins)
	for id, o := range origins {
		n := *o
		n.Units = maps.Clone(o.Units)
		changed := false
		for ch, ref := range o.Units {
			book, uid, ok := strings.Cut(ref, "/")
			if !ok {
				continue
			}
			to, ok := names[book]
			if !ok || to == book {
				continue
			}
			changed = true
			if to == "" {
				delete(n.Units, ch)
			} else {
				n.Units[ch] = to + "/" + uid
			}
		}
		if changed {
			out[id] = &n
		}
	}
	return out
}
