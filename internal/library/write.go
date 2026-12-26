package library

import (
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kinabcd/lorek/internal/fsutil"
)

// Upload is one uploaded file.
type Upload struct {
	Name string // client file name
	R    io.Reader
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func exists(name string) error {
	return fmt.Errorf("%w: %s", ErrExists, name)
}

// encode wraps EncodeName with ErrInvalid.
func encode(display string) (string, error) {
	name, err := EncodeName(display)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return name, nil
}

// taken reports whether dir already holds name, ignoring case, as some file
// systems do.
func (l *Library) taken(dir, name string) bool {
	entries, err := l.readDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return true
		}
	}
	return false
}

// metaForWrite returns series.json to modify: the stored one, or one built
// from the displayed values when the series has none yet.
func metaForWrite(s *Series) Meta {
	if s.meta != nil {
		m := *s.meta
		m.Version = metaVersion
		if m.Type == KindUnknown && known(s.Type) {
			m.Type = s.Type
		}
		return m
	}
	m := Meta{
		Version:   metaVersion,
		Name:      s.Name,
		Authors:   s.Authors,
		Tags:      s.Tags,
		Status:    s.Status,
		Summary:   s.Summary,
		ViewMode:  s.ViewMode,
		Direction: s.Direction,
		CreatedAt: now(),
	}
	// The books keep the types they were found to have.
	switch {
	case known(s.Type):
		m.Type = s.Type
	case s.Type == KindMixed:
		m.BookTypes = map[string]Kind{}
		for _, b := range s.Books {
			if known(b.Type) {
				m.BookTypes[b.ID] = b.Type
			}
		}
	}
	return m
}

// setBookType records that book bid is of type k in m.
func setBookType(m *Meta, bid string, k Kind) {
	m.BookTypes = maps.Clone(m.BookTypes)
	if k == m.Type || !known(k) {
		delete(m.BookTypes, bid)
	} else {
		if m.BookTypes == nil {
			m.BookTypes = map[string]Kind{}
		}
		m.BookTypes[bid] = k
	}
	if len(m.BookTypes) == 0 {
		m.BookTypes = nil
	}
}

func (l *Library) writeMeta(sid string, m Meta) error {
	m.UpdatedAt = now()
	if m.Order.empty() {
		m.Order = nil
	}
	return writeJSON(l.root, join(sid, seriesFile), m)
}

func (l *Library) writeProgress(sid string, p Progress) error {
	p.Version = metaVersion
	if p.Finished == nil {
		p.Finished = map[string][]string{}
	}
	return writeJSON(l.root, join(sid, progressFile), p)
}

// done refreshes the index after a write and returns the new series.
func (l *Library) done(sid string) (*Series, error) {
	return l.Series(sid)
}

// ---- series ----

// CreateSeries creates a series folder with series.json and a "-" book.
func (l *Library) CreateSeries(folder string, kind Kind, e EditableMeta) (*Series, error) {
	if kind != KindNovel && kind != KindComic {
		return nil, invalid("unknown type %q", kind)
	}
	sid, err := encode(folder)
	if err != nil {
		return nil, err
	}
	if err := e.normalize(kind); err != nil {
		return nil, invalid("%v", err)
	}
	unlock := l.lock(sid)
	defer unlock()
	if l.taken(".", sid) {
		return nil, exists(folder)
	}
	if err := l.root.Mkdir(sid, 0o755); err != nil {
		return nil, err
	}
	if err := l.root.Mkdir(join(sid, "-"), 0o755); err != nil {
		return nil, err
	}
	m := Meta{
		Version: metaVersion, Type: kind, Name: e.Name, Authors: e.Authors, Tags: e.Tags,
		Status: e.Status, Summary: e.Summary, ViewMode: e.ViewMode, Direction: e.Direction,
		CreatedAt: now(),
	}
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// RenameSeries renames the series folder and returns the new series.
func (l *Library) RenameSeries(sid, folder string) (*Series, error) {
	if _, err := l.readSeries(sid); err != nil {
		return nil, err
	}
	nid, err := encode(folder)
	if err != nil {
		return nil, err
	}
	if nid == sid {
		return l.done(sid)
	}
	unlock := l.lock(sid)
	defer unlock()
	unlock2 := l.lock(nid)
	defer unlock2()
	if !strings.EqualFold(nid, sid) && l.taken(".", nid) {
		return nil, exists(folder)
	}
	if err := l.root.Rename(sid, nid); err != nil {
		return nil, err
	}
	l.pages.forget(sid)
	l.Refresh(sid)
	return l.done(nid)
}

// DeleteSeries deletes the whole series folder.
func (l *Library) DeleteSeries(sid string) error {
	if _, err := l.readSeries(sid); err != nil {
		return err
	}
	unlock := l.lock(sid)
	defer unlock()
	if err := l.root.RemoveAll(sid); err != nil {
		return err
	}
	l.pages.forget(sid)
	l.Refresh(sid)
	return nil
}

// SaveMeta writes the editable fields of series.json.
func (l *Library) SaveMeta(sid string, e EditableMeta) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	if err := e.normalize(s.Type); err != nil {
		return nil, invalid("%v", err)
	}
	m := metaForWrite(s)
	m.Name, m.Authors, m.Tags, m.Status, m.Summary = e.Name, e.Authors, e.Tags, e.Status, e.Summary
	m.ViewMode, m.Direction = e.ViewMode, e.Direction
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// SaveOrder writes the manual order of books and units.
func (l *Library) SaveOrder(sid string, o Order) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	m := metaForWrite(s)
	m.Order = &o
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}

var coverTypes = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
	"image/avif": "avif",
	"image/gif":  "gif",
}

// SetCover replaces the cover with an image of the given content type.
func (l *Library) SetCover(sid, contentType string, r io.Reader) (*Series, error) {
	ext, ok := coverTypes[strings.TrimSpace(strings.Split(contentType, ";")[0])]
	if !ok {
		return nil, invalid("unsupported cover type %q", contentType)
	}
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.readSeries(sid); err != nil {
		return nil, err
	}
	name := "cover." + ext
	if err := fsutil.WriteFileIn(l.root, join(sid, name), 0o644, func(w io.Writer) error {
		_, err := io.Copy(w, r)
		return err
	}); err != nil {
		return nil, err
	}
	l.removeCovers(sid, name)
	return l.done(sid)
}

// DeleteCover removes every cover.* file.
func (l *Library) DeleteCover(sid string) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.readSeries(sid); err != nil {
		return nil, err
	}
	l.removeCovers(sid, "")
	return l.done(sid)
}

func (l *Library) removeCovers(sid, keep string) {
	entries, _ := l.readDir(sid)
	for _, e := range entries {
		lower := strings.ToLower(e.Name())
		if e.Name() == keep || !strings.HasPrefix(lower, "cover.") {
			continue
		}
		if slices.Contains(coverExts, strings.TrimPrefix(lower, "cover.")) {
			l.root.Remove(join(sid, e.Name()))
		}
	}
}

// ProgressUpdate is the reading position reported by a reader.
type ProgressUpdate struct {
	Book     string  `json:"book"`
	Unit     string  `json:"unit"`
	Page     int     `json:"page"`
	Position float64 `json:"position"`
	// Finished marks the unit as read, for example when the reader reached
	// its end or moved on to the next unit.
	Finished bool `json:"finished"`
}

// SaveProgress records the reading position.
func (l *Library) SaveProgress(sid string, u ProgressUpdate) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	if b, unit := s.FindUnit(u.Book, u.Unit); (b == nil || unit == nil) && !s.isOnlineChapter(u.Book, u.Unit) {
		return nil, invalid("unknown unit")
	}
	p := Progress{}
	if s.Progress != nil {
		p = *s.Progress
	}
	p.Book, p.Unit, p.Page = u.Book, u.Unit, max(u.Page, 0)
	p.Position = min(max(u.Position, 0), 1)
	p.UpdatedAt = now()
	if u.Finished {
		p.setFinished(u.Book, u.Unit, true)
	}
	if err := l.writeProgress(sid, p); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// SetFinished marks a unit read or unread.
func (l *Library) SetFinished(sid, bid, uid string, finished bool) (*Series, error) {
	return l.SetUnitsFinished(sid, bid, []string{uid}, finished)
}

// SetUnitsFinished marks units of book bid as read, or as not read: all of
// them, or none when one is not there.
func (l *Library) SetUnitsFinished(sid, bid string, uids []string, finished bool) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	for _, uid := range uids {
		if b, unit := s.FindUnit(bid, uid); (b == nil || unit == nil) && !s.isOnlineChapter(bid, uid) {
			return nil, ErrNotFound
		}
	}
	p := Progress{}
	if s.Progress != nil {
		p = *s.Progress
	}
	for _, uid := range uids {
		p.setFinished(bid, uid, finished)
	}
	if err := l.writeProgress(sid, p); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// SetBookFinished marks every unit of book bid as read, or as not read,
// the chapters online not downloaded included.
func (l *Library) SetBookFinished(sid, bid string, finished bool) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	b := s.FindBook(bid)
	if b == nil {
		return nil, ErrNotFound
	}
	p := Progress{}
	if s.Progress != nil {
		p = *s.Progress
	}
	for _, u := range b.Units {
		p.setFinished(bid, u.ID, finished)
	}
	if err := l.writeProgress(sid, p); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// ---- books ----

// CreateBook adds a book of type kind, also next to a "-" book. An empty
// kind is that of the series, which must then be novel or comic.
func (l *Library) CreateBook(sid, title string, kind Kind) (*Series, error) {
	bid, err := encode(title)
	if err != nil {
		return nil, err
	}
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	if kind == KindUnknown {
		kind = s.Type
	}
	if !known(kind) {
		return nil, invalid("unknown book type %q", kind)
	}
	if l.taken(sid, bid) {
		return nil, exists(title)
	}
	// An empty book keeps its type only in series.json.
	m := metaForWrite(s)
	write := false
	if m.Type == KindUnknown {
		m.Type, write = kind, true
	}
	if kind != m.Type || m.BookTypes[bid] != "" {
		setBookType(&m, bid, kind)
		write = true
	}
	if write {
		if err := l.writeMeta(sid, m); err != nil {
			return nil, err
		}
	}
	if err := l.root.Mkdir(join(sid, bid), 0o755); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// RenameBook renames a book and updates order and progress.
func (l *Library) RenameBook(sid, bid, title string) (*Series, error) {
	nid, err := encode(title)
	if err != nil {
		return nil, err
	}
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	if s.FindBook(bid) == nil {
		return nil, ErrNotFound
	}
	if nid == bid {
		return l.done(sid)
	}
	if !strings.EqualFold(nid, bid) && l.taken(sid, nid) {
		return nil, exists(title)
	}
	if err := l.root.Rename(join(sid, bid), join(sid, nid)); err != nil {
		return nil, err
	}
	l.pages.forget(join(sid, bid))
	if s.meta != nil && (s.meta.Order != nil || len(s.meta.Origins) > 0 || s.meta.BookTypes[bid] != "") {
		m := metaForWrite(s)
		if k, ok := m.BookTypes[bid]; ok {
			setBookType(&m, bid, m.Type)
			setBookType(&m, nid, k)
		}
		if m.Order != nil {
			o := *m.Order
			o.Books = replaceAll(o.Books, bid, nid)
			if units, ok := o.Units[bid]; ok {
				o.Units = cloneMap(o.Units)
				delete(o.Units, bid)
				o.Units[nid] = units
			}
			m.Order = &o
		}
		m.Origins = renameRefs(m.Origins, map[string]string{bid: nid})
		if org, ok := m.Origins[bid]; ok {
			delete(m.Origins, bid)
			m.Origins[nid] = org
		}
		if err := l.writeMeta(sid, m); err != nil {
			return nil, err
		}
	}
	if p := s.Progress; p != nil {
		np := *p
		if np.Book == bid {
			np.Book = nid
		}
		if f, ok := np.Finished[bid]; ok {
			np.Finished = cloneMap(np.Finished)
			delete(np.Finished, bid)
			np.Finished[nid] = f
		}
		if err := l.writeProgress(sid, np); err != nil {
			return nil, err
		}
	}
	return l.done(sid)
}

// DeleteBook deletes a book and all its units.
func (l *Library) DeleteBook(sid, bid string) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	if s.FindBook(bid) == nil {
		return nil, ErrNotFound
	}
	if err := l.root.RemoveAll(join(sid, bid)); err != nil {
		return nil, err
	}
	l.pages.forget(join(sid, bid))
	if s.meta != nil && (len(s.meta.Origins) > 0 || s.meta.BookTypes[bid] != "") {
		m := metaForWrite(s)
		m.Origins = renameRefs(m.Origins, map[string]string{bid: ""})
		delete(m.Origins, bid)
		setBookType(&m, bid, m.Type)
		if err := l.writeMeta(sid, m); err != nil {
			return nil, err
		}
	}
	return l.done(sid)
}

// ---- units ----

func (l *Library) bookOf(sid, bid string, kind Kind) (*Series, error) {
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	b := s.FindBook(bid)
	if b == nil {
		return nil, ErrNotFound
	}
	if kind != "" && b.Type != kind {
		return nil, ErrWrongKind
	}
	return s, nil
}

// CreateArticle adds a novel unit.
func (l *Library) CreateArticle(sid, bid, title, markdown string) (*Series, string, error) {
	base, err := encode(title)
	if err != nil {
		return nil, "", err
	}
	uid := base + ".md"
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.bookOf(sid, bid, KindNovel); err != nil {
		return nil, "", err
	}
	if l.taken(join(sid, bid), uid) {
		return nil, "", exists(title)
	}
	if err := l.writeText(join(sid, bid, uid), markdown); err != nil {
		return nil, "", err
	}
	s, err := l.done(sid)
	return s, uid, err
}

// ImportArticles adds .md/.txt uploads as novel units. The contents must be
// UTF-8; a BOM is removed.
func (l *Library) ImportArticles(sid, bid string, files []Upload) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.bookOf(sid, bid, KindNovel); err != nil {
		return nil, err
	}
	type item struct{ uid, text string }
	var items []item
	for _, f := range files {
		name := path.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		ext := strings.ToLower(path.Ext(name))
		if ext != ".md" && ext != ".txt" {
			return nil, invalid("%s: only .md and .txt files can be imported", name)
		}
		base, err := encode(strings.TrimSuffix(name, path.Ext(name)))
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(f.R)
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(data) {
			return nil, invalid("%s: not UTF-8", name)
		}
		uid := base + ".md"
		if l.taken(join(sid, bid), uid) || slices.ContainsFunc(items, func(it item) bool { return strings.EqualFold(it.uid, uid) }) {
			return nil, exists(name)
		}
		items = append(items, item{uid, strings.TrimPrefix(string(data), "\uFEFF")})
	}
	for _, it := range items {
		if err := l.writeText(join(sid, bid, it.uid), it.text); err != nil {
			return nil, err
		}
	}
	return l.done(sid)
}

func (l *Library) writeText(rel, text string) error {
	return fsutil.WriteFileIn(l.root, rel, 0o644, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

// SaveArticle overwrites a novel unit. ifMatch must equal the current ETag,
// or be "*" to overwrite unconditionally.
func (l *Library) SaveArticle(sid, bid, uid, markdown, ifMatch string) (*Article, error) {
	unlock := l.lock(sid)
	defer unlock()
	rel, _, fi, err := l.unitPath(sid, bid, uid, KindNovel)
	if err != nil {
		return nil, err
	}
	if ifMatch != "*" && ifMatch != fileETag(fi) {
		return nil, ErrConflict
	}
	if err := l.writeText(rel, markdown); err != nil {
		return nil, err
	}
	l.Refresh(sid)
	return l.Article(sid, bid, uid)
}

// MoveUnit renames a unit and/or moves it to another book of the same
// series; an online unit can only be moved. It returns the new unit ID.
func (l *Library) MoveUnit(sid, bid, uid, toBook, title string, kind Kind) (*Series, string, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, "", err
	}
	if toBook == "" {
		toBook = bid
	}
	if b, u := s.FindUnit(bid, uid); u != nil && u.Mode == ModeOnline {
		if b.Type != kind || s.FindBook(toBook) != nil && s.BookType(toBook) != kind {
			return nil, "", ErrWrongKind
		}
		if title != "" && title != u.Title {
			return nil, "", invalid("線上章節不能改名")
		}
		s, err := l.moveOnline(s, bid, uid, toBook)
		return s, uid, err
	}
	rel, mode, _, err := l.unitPath(sid, bid, uid, kind)
	if err != nil {
		return nil, "", err
	}
	if s.FindBook(toBook) == nil {
		return nil, "", ErrNotFound
	}
	if s.BookType(toBook) != s.BookType(bid) {
		return nil, "", ErrWrongKind
	}
	if title == "" {
		title = UnitTitle(uid)
	}
	base, err := encode(title)
	if err != nil {
		return nil, "", err
	}
	nid := base
	switch mode {
	case ModeMarkdown:
		nid += ".md"
	case ModeCBZ:
		nid += ".cbz"
	}
	if toBook == bid && nid == uid {
		s, err := l.done(sid)
		return s, uid, err
	}
	if !(toBook == bid && strings.EqualFold(nid, uid)) && l.taken(join(sid, toBook), nid) {
		return nil, "", exists(title)
	}
	if err := l.root.Rename(rel, join(sid, toBook, nid)); err != nil {
		return nil, "", err
	}
	l.pages.forget(rel)
	if s.meta != nil {
		m := metaForWrite(s)
		var chapters []string
		if toBook != bid {
			chapters = s.chaptersIn(bid, uid, toBook)
		}
		changed := originsAfterMove(&m, bid, uid, toBook, nid, chapters)
		if m.Order != nil && len(m.Order.Units) > 0 {
			o := *m.Order
			o.Units = cloneMap(o.Units)
			if toBook == bid {
				o.Units[bid] = replaceAll(o.Units[bid], uid, nid)
			} else {
				o.Units[bid] = slices.DeleteFunc(slices.Clone(o.Units[bid]), func(x string) bool { return x == uid })
				if len(o.Units[toBook]) > 0 {
					o.Units[toBook] = s.orderWith(toBook, o.Units[toBook], chapters, nid)
				}
			}
			m.Order = &o
			changed = true
		}
		if changed {
			if err := l.writeMeta(sid, m); err != nil {
				return nil, "", err
			}
		}
	}
	if p := moveUnitProgress(s.Progress, bid, uid, toBook, nid); p != nil {
		np := *p
		// What was read of the chapters as online units counts for nid.
		if s.meta != nil && toBook != bid {
			for _, ch := range s.chaptersIn(bid, uid, toBook) {
				if n := renameUnit(&Meta{}, &np, toBook, OnlineUnit(ch), nid); n != nil {
					np = *n
				}
			}
		}
		if err := l.writeProgress(sid, np); err != nil {
			return nil, "", err
		}
	}
	s, err = l.done(sid)
	return s, nid, err
}

// DeleteUnit deletes a unit.
func (l *Library) DeleteUnit(sid, bid, uid string, kind Kind) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	rel, _, _, err := l.unitPath(sid, bid, uid, kind)
	if err != nil {
		return nil, err
	}
	if err := l.root.RemoveAll(rel); err != nil {
		return nil, err
	}
	l.pages.forget(rel)
	return l.done(sid)
}

// UploadAsset stores an image under <book>/images/ and returns its path
// relative to the book, for use in Markdown.
func (l *Library) UploadAsset(sid, bid string, f Upload) (string, error) {
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.bookOf(sid, bid, KindNovel); err != nil {
		return "", err
	}
	name := path.Base(strings.ReplaceAll(f.Name, "\\", "/"))
	if imageType(name) == "" {
		return "", invalid("%s: not an image", name)
	}
	ext := path.Ext(name)
	base, err := encode(strings.TrimSuffix(name, ext))
	if err != nil {
		return "", err
	}
	dir := join(sid, bid, "images")
	if err := l.root.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	file := base + ext
	for i := 2; l.taken(dir, file); i++ {
		file = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
	if err := fsutil.WriteFileIn(l.root, join(dir, file), 0o644, func(w io.Writer) error {
		_, err := io.Copy(w, f.R)
		return err
	}); err != nil {
		return "", err
	}
	return "images/" + file, nil
}

func replaceAll(list []string, old, new string) []string {
	out := slices.Clone(list)
	for i, v := range out {
		if v == old {
			out[i] = new
		}
	}
	return out
}

func cloneMap(m map[string][]string) map[string][]string {
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}
