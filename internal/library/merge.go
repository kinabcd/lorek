package library

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// MergeBook is where one book goes when series are merged.
type MergeBook struct {
	Series string `json:"series"` // series ID the book is in now
	From   string `json:"from"`   // book ID now
	To     string `json:"to"`     // book ID after the merge
	Title  string `json:"title"`  // display title after the merge
	Type   Kind   `json:"type"`
}

// MergePlan lists the books of the merged series in their order after the
// merge: those of the target first.
type MergePlan struct {
	Books []MergeBook `json:"books"`
	// Follows are the online series the merged series follows.
	Follows []Follow `json:"follows"`
	// Left lists the merged series whose folders stayed, as they held
	// files that are not books.
	Left []string `json:"left,omitempty"`
}

// mergeState is a plan with the series it was made from.
type mergeState struct {
	MergePlan
	target *Series
	from   []*Series
}

// PlanMerge tells what MergeSeries would do, without changing anything.
func (l *Library) PlanMerge(target string, from []string) (*MergePlan, error) {
	st, err := l.planMerge(target, from)
	if err != nil {
		return nil, err
	}
	return &st.MergePlan, nil
}

// planMerge reads the series and names the books (see MergeSeries).
func (l *Library) planMerge(target string, from []string) (*mergeState, error) {
	if len(from) == 0 {
		return nil, invalid("no series to merge")
	}
	t, err := l.readSeries(target)
	if err != nil {
		return nil, err
	}
	st := &mergeState{target: t}
	seen := map[string]bool{target: true}
	for _, id := range from {
		if seen[id] {
			return nil, invalid("series %q given twice", id)
		}
		seen[id] = true
		s, err := l.readSeries(id)
		if err != nil {
			return nil, err
		}
		st.from = append(st.from, s)
	}

	// Names are taken case-insensitively, like on the file systems that
	// ignore case.
	taken := map[string]bool{}
	entries, err := l.readDir(target)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() != "-" {
			taken[strings.ToLower(e.Name())] = true
		}
	}
	name := func(prefix, rest string) (string, error) {
		for i := 1; i < 1000; i++ {
			suffix := ""
			if i > 1 {
				suffix = fmt.Sprintf(" (%d)", i)
			}
			id, err := fitName(prefix, rest, suffix)
			if err != nil {
				return "", err
			}
			if !taken[strings.ToLower(id)] {
				taken[strings.ToLower(id)] = true
				return id, nil
			}
		}
		return "", invalid("no free book name for %q", prefix+rest)
	}

	for _, b := range t.Books {
		to := b.ID
		if b.ID == "-" {
			// With other books next to it, the unnamed book is named after
			// its series.
			if to, err = name(t.Name, ""); err != nil {
				return nil, err
			}
		}
		st.Books = append(st.Books, MergeBook{Series: t.ID, From: b.ID, To: to, Title: DecodeName(to), Type: b.Type})
	}
	st.Follows = slices.Clone(t.Follows)
	for _, s := range st.from {
		for _, b := range s.Books {
			rest := ""
			if b.ID != "-" {
				rest = " - " + b.Title
			}
			to, err := name(s.Name, rest)
			if err != nil {
				return nil, err
			}
			st.Books = append(st.Books, MergeBook{Series: s.ID, From: b.ID, To: to, Title: DecodeName(to), Type: b.Type})
		}
		for _, f := range s.Follows {
			st.Follows = addFollow(st.Follows, f)
		}
	}
	return st, nil
}

// fitName encodes prefix+rest+suffix as a book ID, shortening prefix (the
// series name) when the whole is too long, so the part that tells the books
// apart stays.
func fitName(prefix, rest, suffix string) (string, error) {
	cut := false
	for {
		display := prefix
		if cut {
			display += "…"
		}
		display += rest + suffix
		id, err := encode(display)
		if err == nil || prefix == "" || len(display) <= len(rest+suffix) {
			return id, err
		}
		_, size := utf8.DecodeLastRuneInString(prefix)
		prefix, cut = prefix[:len(prefix)-size], true
	}
}

// MergeSeries moves the books of the series from into series target, which
// keeps its name, status and reading settings. A book "-" of the target is
// named after it; a book of another series is named "<series> - <book>",
// or after its series when it is "-". " (2)", " (3)"… is added to a name
// already taken. The books keep their types, online links, manual order and
// reading progress; the merged series get the authors and tags of all, the
// first summary and cover found when the target has none, and the online
// series all of them follow. The reading position is the latest of all.
// The other series are deleted; one holding files that are not books keeps
// its folder with them, and is listed in the plan's Left.
func (l *Library) MergeSeries(target string, from []string) (*Series, *MergePlan, error) {
	ids := append([]string{target}, from...)
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		unlock := l.lock(id)
		defer unlock()
	}
	st, err := l.planMerge(target, from)
	if err != nil {
		return nil, nil, err
	}
	t := st.target
	m := metaForWrite(t)
	p := Progress{}
	if t.Progress != nil {
		p = *t.Progress
	}
	p.Finished = cloneMap(p.Finished)
	if m.Type == KindUnknown {
		// The types of the books of the target stay as they were found.
		for _, b := range t.Books {
			setBookType(&m, b.ID, b.Type)
		}
	}

	// The unnamed book of the target is renamed first: the series.json
	// written next names it so.
	for _, mb := range st.Books {
		if mb.Series != t.ID || mb.From == mb.To {
			continue
		}
		if err := l.root.Rename(join(t.ID, mb.From), join(t.ID, mb.To)); err != nil {
			return nil, nil, err
		}
		l.pages.forget(join(t.ID, mb.From))
		moveBookMeta(&m, &m, mb.From, mb.To)
		if k, ok := m.BookTypes[mb.From]; ok {
			setBookType(&m, mb.From, m.Type)
			setBookType(&m, mb.To, k)
		}
		moveBookProgress(&p, t.Progress, mb.From, mb.To, true)
	}

	order := &Order{Units: map[string][]string{}}
	if m.Order != nil {
		maps.Copy(order.Units, m.Order.Units)
	}
	for _, mb := range st.Books {
		order.Books = append(order.Books, mb.To)
	}
	m.Order = order
	m.Follows = st.Follows
	m.Follow = nil
	for _, s := range st.from {
		om := metaForWrite(s)
		for _, mb := range st.Books {
			if mb.Series != s.ID {
				continue
			}
			moveBookMeta(&m, &om, mb.From, mb.To)
			setBookType(&m, mb.To, mb.Type)
			moveBookProgress(&p, s.Progress, mb.From, mb.To, false)
		}
		m.Authors = cleanList(append(slices.Clone(m.Authors), s.Authors...))
		m.Tags = cleanList(append(slices.Clone(m.Tags), s.Tags...))
		if strings.TrimSpace(m.Summary) == "" {
			m.Summary = s.Summary
		}
		if m.ViewMode == "" && m.Direction == "" {
			m.ViewMode, m.Direction = s.ViewMode, s.Direction
		}
		if c := om.CreatedAt; !c.IsZero() && (m.CreatedAt.IsZero() || c.Before(m.CreatedAt)) {
			m.CreatedAt = c
		}
		if q := s.Progress; q != nil && q.Unit != "" && q.UpdatedAt.After(p.UpdatedAt) {
			if to := movedTo(st.Books, s.ID, q.Book); to != "" {
				p.Book, p.Unit, p.Page, p.Position, p.UpdatedAt = to, q.Unit, q.Page, q.Position, q.UpdatedAt
			}
		}
	}
	// Units moved to another book of their series follow it to its new name.
	for _, s := range append([]*Series{t}, st.from...) {
		names, own := map[string]string{}, map[string]*Origin{}
		for _, mb := range st.Books {
			if mb.Series != s.ID {
				continue
			}
			names[mb.From] = mb.To
			if o := m.Origins[mb.To]; o != nil {
				own[mb.To] = o
			}
		}
		if len(own) > 0 {
			m.Origins = maps.Clone(m.Origins)
			maps.Copy(m.Origins, renameRefs(own, names))
		}
	}
	if err := l.writeMeta(t.ID, m); err != nil {
		return nil, nil, err
	}
	if p.Unit != "" || len(p.Finished) > 0 || t.Progress != nil {
		if err := l.writeProgress(t.ID, p); err != nil {
			return nil, nil, err
		}
	}

	cover := t.cover
	for _, s := range st.from {
		for _, mb := range st.Books {
			if mb.Series != s.ID {
				continue
			}
			if err := l.root.Rename(join(s.ID, mb.From), join(t.ID, mb.To)); err != nil {
				return nil, nil, err
			}
		}
		if cover == "" && s.cover != "" {
			if err := l.root.Rename(join(s.ID, s.cover), join(t.ID, s.cover)); err == nil {
				cover = s.cover
			}
		}
		l.pages.forget(s.ID)
		if !l.removeMerged(s.ID) {
			st.Left = append(st.Left, s.ID)
		}
		l.Refresh(s.ID)
	}
	ser, err := l.done(t.ID)
	if err != nil {
		return nil, nil, err
	}
	return ser, &st.MergePlan, nil
}

// removeMerged deletes what is left of a series whose books went into
// another: its settings, progress and covers. Anything else stays, and so
// does the folder then: it reports whether the folder went.
func (l *Library) removeMerged(sid string) bool {
	l.root.Remove(join(sid, seriesFile))
	l.root.Remove(join(sid, progressFile))
	l.removeCovers(sid, "")
	entries, err := l.readDir(sid)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if name := e.Name(); strings.HasPrefix(name, ".") && (strings.Contains(name, ".tmp-") || strings.Contains(name, ".old-")) {
			l.root.RemoveAll(join(sid, name))
		}
	}
	return l.root.Remove(sid) == nil
}

// moveBookMeta copies what series.json src says of book from to dst, as
// book to: its online link and manual order of units.
func moveBookMeta(dst, src *Meta, from, to string) {
	if o := src.Origins[from]; o != nil {
		if dst == src {
			dst.Origins = maps.Clone(dst.Origins)
			delete(dst.Origins, from)
		}
		if dst.Origins == nil {
			dst.Origins = map[string]*Origin{}
		}
		dst.Origins[to] = o
	}
	if src.Order == nil {
		return
	}
	units, ok := src.Order.Units[from]
	if dst.Order != nil {
		if dst == src {
			o := *dst.Order
			o.Books = replaceAll(o.Books, from, to)
			o.Units = cloneMap(o.Units)
			delete(o.Units, from)
			dst.Order = &o
		} else {
			o := *dst.Order
			o.Units = cloneMap(o.Units)
			dst.Order = &o
		}
	}
	if !ok {
		return
	}
	if dst.Order == nil {
		dst.Order = &Order{}
	}
	if dst.Order.Units == nil {
		dst.Order.Units = map[string][]string{}
	}
	dst.Order.Units[to] = slices.Clone(units)
}

// moveBookProgress puts the read units of book from in progress src into p,
// as book to. With own, src is the progress p came from: the book is renamed
// there, the reading position too.
func moveBookProgress(p *Progress, src *Progress, from, to string, own bool) {
	if src == nil {
		return
	}
	if own {
		delete(p.Finished, from)
		if p.Book == from {
			p.Book = to
		}
	}
	for _, u := range src.Finished[from] {
		p.setFinished(to, u, true)
	}
}

// movedTo returns the book ID book bid of series sid gets, or "".
func movedTo(books []MergeBook, sid, bid string) string {
	for _, mb := range books {
		if mb.Series == sid && mb.From == bid {
			return mb.To
		}
	}
	return ""
}
