package library

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Online units: the chapters of the online series a book is linked to that
// are neither downloaded nor hidden are units of the book too, with ID
// OnlinePrefix + the chapter ID and mode ModeOnline. They are read through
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

// addOnlineUnits puts the online units into the books linked to a source.
// Those listed in the manual order go where it says; the others go after the
// unit of the chapter before them in the source, or first when there is none.
func (s *Series) addOnlineUnits(order *Order) {
	for i := range s.Books {
		b := &s.Books[i]
		o := b.Origin
		if o == nil || len(o.Chapters) == 0 {
			continue
		}
		local := map[string]Unit{}
		for _, u := range b.Units {
			local[u.ID] = u
		}
		online := map[string]Unit{}
		for _, ch := range o.Chapters {
			if uid := o.Units[ch.ID]; uid != "" {
				if _, ok := local[uid]; ok {
					continue // downloaded
				}
			}
			id := OnlineUnit(ch.ID)
			if o.IsHidden(ch.ID) || local[id].ID != "" {
				continue
			}
			online[id] = Unit{ID: id, Title: ch.Title, Mode: ModeOnline, Finished: s.Progress.isFinished(b.ID, id)}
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
	ch, ok := OnlineChapter(uid)
	b := s.FindBook(bid)
	if !ok || b == nil || b.Origin == nil {
		return false
	}
	return slices.ContainsFunc(b.Origin.Chapters, func(c OriginChapter) bool { return c.ID == ch })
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
	unitOf := func(ch string) string {
		if uid, ok := s.OriginUnit(bid, ch); ok {
			return uid
		}
		return OnlineUnit(ch)
	}
	p := Progress{}
	if s.Progress != nil {
		p = *s.Progress
		p.Finished = maps.Clone(p.Finished)
	}
	for _, ch := range finished {
		p.setFinished(bid, unitOf(ch), true)
	}
	if at != nil && (p.Unit == "" || at.UpdatedAt.After(p.UpdatedAt)) {
		p.Book, p.Unit, p.Page, p.Position, p.UpdatedAt = bid, unitOf(at.Chapter), at.Page, at.Position, at.UpdatedAt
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
	chapterOf := func(uid string) string {
		if ch, ok := OnlineChapter(uid); ok {
			return ch
		}
		for ch, u := range o.Units {
			if u == uid {
				return ch
			}
		}
		return ""
	}
	p := s.Progress
	for _, uid := range p.Finished[bid] {
		if ch := chapterOf(uid); ch != "" {
			finished = append(finished, ch)
		}
	}
	if p.Book == bid {
		if ch := chapterOf(p.Unit); ch != "" {
			at = &OnlinePosition{Chapter: ch, Page: p.Page, Position: p.Position, UpdatedAt: p.UpdatedAt}
		}
	}
	return finished, at
}

// ChapterUnit returns the unit of book bid standing for remote chapter ch:
// the one downloaded from it, or else its online unit.
func (s *Series) ChapterUnit(bid, ch string) string {
	if uid, ok := s.OriginUnit(bid, ch); ok {
		return uid
	}
	return OnlineUnit(ch)
}

// dropOnlineProgress forgets the progress kept for online units of book
// bid, when it is no longer linked. It returns the progress to write, or nil
// when unchanged.
func dropOnlineProgress(p *Progress, bid string) *Progress {
	if p == nil {
		return nil
	}
	n := *p
	changed := false
	if list := p.Finished[bid]; slices.ContainsFunc(list, isOnline) {
		n.Finished = maps.Clone(p.Finished)
		list = slices.DeleteFunc(slices.Clone(list), isOnline)
		if len(list) == 0 {
			delete(n.Finished, bid)
		} else {
			n.Finished[bid] = list
		}
		changed = true
	}
	if n.Book == bid && isOnline(n.Unit) {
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

// MapChapter makes unit uid of book bid stand for remote chapter ch, as if
// it had been downloaded from there: the chapter's online unit goes, its
// place in the manual order and its progress passing to uid, and the
// chapter is no longer hidden. The chapters uid stood for before are
// online again. With ch "", uid stands for no chapter any more.
func (l *Library) MapChapter(sid, bid, uid, ch string) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	b, u := s.FindUnit(bid, uid)
	if u == nil || u.Mode == ModeOnline {
		return nil, ErrNotFound
	}
	o := b.Origin
	if o == nil {
		return nil, invalid("book has no origin")
	}
	if ch != "" {
		if !slices.ContainsFunc(o.Chapters, func(c OriginChapter) bool { return c.ID == ch }) {
			return nil, invalid("線上來源沒有這一章")
		}
		if other, ok := s.OriginUnit(bid, ch); ok && other != uid {
			_, ou := s.FindUnit(bid, other)
			return nil, invalid("這一章已對應到「%s」", ou.Title)
		}
	}
	m := metaForWrite(s)
	n := *m.Origins[bid]
	n.Units = maps.Clone(n.Units)
	maps.DeleteFunc(n.Units, func(_, v string) bool { return v == uid })
	next := &n
	if ch != "" {
		next = downloaded(next, ch, uid)
	}
	if len(next.Units) == 0 {
		next.Units = nil
	}
	m.Origins = maps.Clone(m.Origins)
	m.Origins[bid] = next
	if ch != "" {
		if err := l.adopt(sid, &m, s.Progress, bid, ch, uid); err != nil {
			return nil, err
		}
	}
	if err := l.writeMeta(sid, m); err != nil {
		return nil, err
	}
	return l.done(sid)
}
