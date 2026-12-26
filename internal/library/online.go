package library

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Online units: the chapters of the online series a book is linked to that
// are neither downloaded nor hidden are units of the book too, or of another
// one of the series they were moved to, with ID OnlinePrefix + the chapter ID
// and mode ModeOnline. They are read through
// the source, ordered with the other units, and their reading progress is
// kept in progress.json like theirs; a download turns one into a file unit
// in its place.

const (
	ModeOnline   = "online"
	OnlinePrefix = "~"
)

// OriginChapter is a chapter of the online series a book is linked to, as
// last fetched.
type OriginChapter struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Uploaded time.Time `json:"uploaded,omitzero"`
}

// OnlineUnit is the unit ID of remote chapter ch.
func OnlineUnit(ch string) string {
	return OnlinePrefix + ch
}

// OnlineChapter returns the remote chapter of online unit uid.
func OnlineChapter(uid string) (string, bool) {
	ch, ok := strings.CutPrefix(uid, OnlinePrefix)
	return ch, ok && ch != ""
}

// onlineBook returns the book the online unit of remote chapter ch of book
// bid belongs in: bid, or the one it was moved to while that can hold it.
func (s *Series) onlineBook(bid, ch string) string {
	b := s.FindBook(bid)
	if b == nil || b.Origin == nil {
		return bid
	}
	to, uid := unitAt(bid, b.Origin.Units[ch])
	if to == bid || uid != OnlineUnit(ch) || !s.holdsOnline(b, to, ch) {
		return bid
	}
	return to
}

// holdsOnline reports whether book to can hold the online unit of chapter ch
// of book from: no other chapter has its ID there.
func (s *Series) holdsOnline(from *Book, to, ch string) bool {
	t := s.FindBook(to)
	if t == nil || t.Type != from.Type || t.Origin != nil && t.Origin.lists(ch) {
		return false
	}
	for i := range s.Books {
		o := &s.Books[i]
		if o.ID == from.ID {
			return true // the first of them has it
		}
		if o.Origin != nil && o.Origin.Units[ch] == to+"/"+OnlineUnit(ch) && o.Origin.lists(ch) {
			return false
		}
	}
	return true
}

// OnlineSource returns the book whose linked online book has the chapter of
// online unit uid of book bid, and the chapter: bid itself, or the book the
// unit was moved from. It is nil when there is none. The unit may be hidden,
// or downloaded since.
func (s *Series) OnlineSource(bid, uid string) (*Book, string) {
	ch, ok := OnlineChapter(uid)
	b := s.FindBook(bid)
	if !ok || b == nil {
		return nil, ""
	}
	if b.Origin != nil && b.Origin.lists(ch) {
		return b, ch
	}
	for i := range s.Books {
		x := &s.Books[i]
		if x.Origin != nil && x.Origin.lists(ch) && x.Origin.Units[ch] == refTo(x.ID, bid, uid) {
			return x, ch
		}
	}
	return nil, ""
}

// addOnlineUnits puts the online units into the books linked to a source,
// or those they were moved to. Those listed in the manual order go where it
// says; the others go after the unit of the chapter before them in the
// source, or first when there is none, and in another book last.
func (s *Series) addOnlineUnits(order *Order) {
	own, moved := make([]map[string]Unit, len(s.Books)), map[string][]Unit{}
	for i := range s.Books {
		b := &s.Books[i]
		o := b.Origin
		if o == nil {
			continue
		}
		local := map[string]bool{}
		for _, u := range b.Units {
			local[u.ID] = true
		}
		own[i] = map[string]Unit{}
		for _, ch := range o.Chapters {
			if o.IsHidden(ch.ID) {
				continue
			}
			to := b.ID
			if ref := o.Units[ch.ID]; ref != "" {
				if local[ref] {
					continue // downloaded
				}
				if _, _, ok := s.OriginUnit(b.ID, ch.ID); ok {
					continue // downloaded, and moved to another book
				}
				to = s.onlineBook(b.ID, ch.ID)
			}
			u := Unit{ID: OnlineUnit(ch.ID), Title: ch.Title, Mode: ModeOnline}
			u.Finished = s.Progress.isFinished(to, u.ID)
			if to == b.ID {
				own[i][u.ID] = u
			} else {
				moved[to] = append(moved[to], u)
			}
		}
	}
	for i := range s.Books {
		b := &s.Books[i]
		local := map[string]Unit{}
		for _, u := range b.Units {
			local[u.ID] = u
		}
		online := map[string]Unit{}
		for id, u := range own[i] {
			if local[id].ID == "" {
				online[id] = u
			}
		}
		for _, u := range moved[b.ID] {
			if local[u.ID].ID == "" {
				online[u.ID] = u
			}
		}
		if len(online) == 0 {
			continue
		}
		var orderUnits []string
		if order != nil {
			orderUnits = order.Units[b.ID]
		}
		names := make([]string, 0, len(b.Units)+len(online))
		for _, u := range b.Units {
			names = append(names, u.ID)
		}
		for _, id := range orderUnits {
			if _, ok := online[id]; ok && !slices.Contains(names, id) {
				names = append(names, id)
			}
		}
		list := applyOrder(names, orderUnits)
		if o := b.Origin; o != nil {
			// unitOf is the unit standing for a chapter in the list, or "".
			unitOf := func(ch string) string {
				if uid := o.Units[ch]; uid != "" {
					if _, ok := local[uid]; ok {
						return uid
					}
				}
				if id := OnlineUnit(ch); slices.Contains(list, id) {
					return id
				}
				return ""
			}
			anchor := ""
			for _, ch := range o.Chapters {
				id := OnlineUnit(ch.ID)
				if _, ok := online[id]; ok && !slices.Contains(list, id) {
					at := 0
					if anchor != "" {
						at = slices.Index(list, anchor) + 1
					}
					list = slices.Insert(list, at, id)
				}
				if u := unitOf(ch.ID); u != "" {
					anchor = u
				}
			}
		}
		for _, u := range moved[b.ID] {
			if _, ok := online[u.ID]; ok && !slices.Contains(list, u.ID) {
				list = append(list, u.ID)
			}
		}
		units := make([]Unit, 0, len(list))
		for _, id := range list {
			if u, ok := local[id]; ok {
				units = append(units, u)
			} else {
				units = append(units, online[id])
			}
		}
		b.Units = units
	}
}

// isOnlineChapter reports whether uid is an online unit of book bid, hidden
// or not: progress may be kept for a hidden one read from the source.
func (s *Series) isOnlineChapter(bid, uid string) bool {
	b, _ := s.OnlineSource(bid, uid)
	return b != nil
}

// moveOnline moves online unit uid of book bid of series s to the end of book
// toBook. It is a chapter of the online book it came from still: a download
// goes to toBook.
func (l *Library) moveOnline(s *Series, bid, uid, toBook string) (*Series, error) {
	if toBook == bid {
		return l.done(s.ID)
	}
	from, ch := s.OnlineSource(bid, uid)
	to := s.FindBook(toBook)
	if from == nil || to == nil {
		return nil, ErrNotFound
	}
	if _, u := s.FindUnit(toBook, uid); u != nil || toBook != from.ID && !s.holdsOnline(from, toBook, ch) {
		return nil, invalid("「%s」已有相同編號的線上章節", to.Title)
	}
	m := metaForWrite(s)
	n := *from.Origin
	n.Units = maps.Clone(n.Units)
	if n.Units == nil {
		n.Units = map[string]string{}
	}
	if toBook == from.ID {
		delete(n.Units, ch)
	} else {
		n.Units[ch] = refTo(from.ID, toBook, uid)
	}
	m.Origins = maps.Clone(m.Origins)
	m.Origins[from.ID] = &n
	dropFromOrder(&m, bid, []string{uid})
	// The order is written down, so that the download keeps the place.
	o := Order{}
	if m.Order != nil {
		o = *m.Order
	}
	o.Units = cloneMap(o.Units)
	list := make([]string, 0, len(to.Units)+1)
	for _, u := range to.Units {
		list = append(list, u.ID)
	}
	o.Units[toBook] = append(list, uid)
	m.Order = &o
	if err := l.writeMeta(s.ID, m); err != nil {
		return nil, err
	}
	if p := moveUnitProgress(s.Progress, bid, uid, toBook, uid); p != nil {
		if err := l.writeProgress(s.ID, *p); err != nil {
			return nil, err
		}
	}
	return l.done(s.ID)
}

// moveUnitProgress returns progress p, which may be nil, after unit uid of
// book bid became nid in book toBook.
func moveUnitProgress(p *Progress, bid, uid, toBook, nid string) *Progress {
	if p == nil {
		return nil
	}
	n := *p
	if n.Book == bid && n.Unit == uid {
		n.Book, n.Unit = toBook, nid
	}
	if p.isFinished(bid, uid) {
		n.Finished = cloneMap(n.Finished)
		n.setFinished(bid, uid, false)
		n.setFinished(toBook, nid, true)
	}
	return &n
}

// SetCatalog records the chapters of the online series book bid is linked
// to. Nothing is written when they did not change.
func (l *Library) SetCatalog(sid, bid string, chapters []OriginChapter) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	m := metaForWrite(s)
	o := m.Origins[bid]
	if o == nil {
		return nil, invalid("book has no origin")
	}
	if slices.EqualFunc(o.Chapters, chapters, func(a, b OriginChapter) bool {
		return a.ID == b.ID && a.Title == b.Title && a.Uploaded.Equal(b.Uploaded)
	}) {
		return s, nil
	}
	n := *o
	n.Chapters = slices.Clone(chapters)
	m.Origins = maps.Clone(m.Origins)
	m.Origins[bid] = &n
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// renameUnit makes the manual order and progress of book bid refer to unit
// to where they referred to from, as when a download takes the place of an
// online unit. It returns the progress to write, or nil when unchanged.
func renameUnit(m *Meta, p *Progress, bid, from, to string) *Progress {
	if m.Order != nil {
		if i := slices.Index(m.Order.Units[bid], from); i >= 0 {
			o := *m.Order
			o.Units = maps.Clone(o.Units)
			list := slices.Clone(o.Units[bid])
			if slices.Contains(list, to) {
				list = slices.Delete(list, i, i+1)
			} else {
				list[i] = to
			}
			o.Units[bid] = list
			m.Order = &o
		}
	}
	if p == nil {
		return nil
	}
	changed := false
	n := *p
	if n.Book == bid && n.Unit == from {
		n.Unit = to
		changed = true
	}
	if slices.Contains(n.Finished[bid], from) {
		n.Finished = maps.Clone(n.Finished)
		list := slices.DeleteFunc(slices.Clone(n.Finished[bid]), func(x string) bool { return x == from })
		if !slices.Contains(list, to) {
			list = append(list, to)
		}
		n.Finished[bid] = list
		changed = true
	}
	if !changed {
		return nil
	}
	return &n
}

// dropFromOrder takes units out of the manual order of book bid.
func dropFromOrder(m *Meta, bid string, ids []string) {
	if m.Order == nil || len(m.Order.Units[bid]) == 0 {
		return
	}
	list := slices.DeleteFunc(slices.Clone(m.Order.Units[bid]), func(x string) bool { return slices.Contains(ids, x) })
	o := *m.Order
	o.Units = maps.Clone(o.Units)
	o.Units[bid] = list
	m.Order = &o
}

// OnlinePosition is a reading position in a remote chapter.
type OnlinePosition struct {
	Chapter   string
	Page      int
	Position  float64
	UpdatedAt time.Time
}

// ImportOnlineProgress takes in what was read of the remote chapters of
// book bid before it was linked: those finished, and where the reader was
// when that is newer than the progress of the series.
func (l *Library) ImportOnlineProgress(sid, bid string, finished []string, at *OnlinePosition) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	b := s.FindBook(bid)
	if b == nil || b.Origin == nil {
		return nil, invalid("book has no origin")
	}
	p := Progress{}
	if s.Progress != nil {
		p = *s.Progress
		p.Finished = maps.Clone(p.Finished)
	}
	for _, ch := range finished {
		book, uid := s.ChapterUnit(bid, ch)
		p.setFinished(book, uid, true)
	}
	if at != nil && (p.Unit == "" || at.UpdatedAt.After(p.UpdatedAt)) {
		p.Book, p.Unit = s.ChapterUnit(bid, at.Chapter)
		p.Page, p.Position, p.UpdatedAt = at.Page, at.Position, at.UpdatedAt
	}
	if err := l.writeProgress(sid, p); err != nil {
		return nil, err
	}
	return l.done(sid)
}

// OnlineProgress returns what was read of the remote chapters of book bid:
// the chapters finished, and the reading position when it is in one of
// them.
func (s *Series) OnlineProgress(bid string) (finished []string, at *OnlinePosition) {
	b := s.FindBook(bid)
	if b == nil || b.Origin == nil || s.Progress == nil {
		return nil, nil
	}
	o := b.Origin
	chapterOf := func(book, uid string) string {
		if ch, ok := OnlineChapter(uid); ok && book == bid {
			return ch
		}
		for ch, ref := range o.Units {
			if ref == refTo(bid, book, uid) {
				return ch
			}
		}
		return ""
	}
	p := s.Progress
	for _, uid := range p.Finished[bid] {
		if from, _ := s.OnlineSource(bid, uid); from != nil && from.ID != bid {
			continue // moved here from another book
		}
		if ch := chapterOf(bid, uid); ch != "" {
			finished = append(finished, ch)
		}
	}
	for _, ch := range slices.Sorted(maps.Keys(o.Units)) {
		if book, uid := unitAt(bid, o.Units[ch]); book != bid && p.isFinished(book, uid) {
			finished = append(finished, ch)
		}
	}
	from, _ := s.OnlineSource(p.Book, p.Unit)
	if ch := chapterOf(p.Book, p.Unit); ch != "" && (from == nil || from.ID == bid) {
		at = &OnlinePosition{Chapter: ch, Page: p.Page, Position: p.Position, UpdatedAt: p.UpdatedAt}
	}
	return finished, at
}

// ChapterUnit returns the unit standing for remote chapter ch of book bid,
// and its book: the one downloaded from it, or else its online unit.
func (s *Series) ChapterUnit(bid, ch string) (book, uid string) {
	if book, uid, ok := s.OriginUnit(bid, ch); ok {
		return book, uid
	}
	return s.onlineBook(bid, ch), OnlineUnit(ch)
}

// UnitNow returns the unit that unit uid of book bid is now, and its book,
// when uid is an online unit downloaded or moved since.
func (s *Series) UnitNow(bid, uid string) (book, unit string) {
	if _, u := s.FindUnit(bid, uid); u != nil {
		return bid, uid
	}
	from, ch := s.OnlineSource(bid, uid)
	if from != nil {
		return s.ChapterUnit(from.ID, ch)
	}
	if ch, ok := OnlineChapter(uid); ok {
		for _, b := range s.Books {
			if book, unit, ok := s.OriginUnit(b.ID, ch); ok && (book == bid || b.ID == bid) {
				return book, unit
			}
		}
	}
	return bid, uid
}

// dropProgress forgets the progress kept for the units of book bid that goes
// tells. It returns the progress to write, or nil when unchanged.
func dropProgress(p *Progress, bid string, goes func(uid string) bool) *Progress {
	if p == nil {
		return nil
	}
	n := *p
	changed := false
	if list := p.Finished[bid]; slices.ContainsFunc(list, goes) {
		n.Finished = maps.Clone(p.Finished)
		list = slices.DeleteFunc(slices.Clone(list), goes)
		if len(list) == 0 {
			delete(n.Finished, bid)
		} else {
			n.Finished[bid] = list
		}
		changed = true
	}
	if n.Book == bid && goes(n.Unit) {
		n.Book, n.Unit, n.Page, n.Position = "", "", 0, 0
		changed = true
	}
	if !changed {
		return nil
	}
	return &n
}

func isOnline(uid string) bool {
	_, ok := OnlineChapter(uid)
	return ok
}

// MapChapter makes unit uid of book bid stand for remote chapter ch, of the
// online book bid is linked to or with its online unit moved to bid, as if
// it had been downloaded from there: the chapter's online unit goes, its
// place in the manual order and its progress passing to uid, and the
// chapter is no longer hidden. The chapters uid stood for before are
// online again, in other books too. With ch "", uid stands for no chapter
// any more.
func (l *Library) MapChapter(sid, bid, uid, ch string) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	_, u := s.FindUnit(bid, uid)
	if u == nil || u.Mode == ModeOnline {
		return nil, ErrNotFound
	}
	var from *Book
	if ch != "" {
		if from, _ = s.OnlineSource(bid, OnlineUnit(ch)); from == nil {
			return nil, invalid("線上來源沒有這一章")
		}
		if book, other, ok := s.OriginUnit(from.ID, ch); ok && (book != bid || other != uid) {
			_, ou := s.FindUnit(book, other)
			return nil, invalid("這一章已對應到「%s」", ou.Title)
		}
	}
	m := metaForWrite(s)
	m.Origins = maps.Clone(m.Origins)
	for id, o := range m.Origins {
		n := *o
		n.Units = maps.Clone(o.Units)
		maps.DeleteFunc(n.Units, func(_, ref string) bool { return ref == refTo(id, bid, uid) })
		if len(n.Units) == 0 {
			n.Units = nil
		}
		m.Origins[id] = &n
	}
	if ch != "" {
		m.Origins[from.ID] = downloaded(m.Origins[from.ID], ch, refTo(from.ID, bid, uid))
		if err := l.adopt(sid, &m, s.Progress, bid, ch, uid); err != nil {
			return nil, err
		}
	}
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}
