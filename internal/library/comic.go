package library

import (
	"archive/zip"
	"container/list"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// Page is one image of a chapter. W and H are zero when unknown.
type Page struct {
	Name string `json:"name"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

// Chapter is the page list of a comic unit.
type Chapter struct {
	Mode    string
	Pages   []Page
	ModTime time.Time
	Size    int64
	ETag    string
}

// unitPath checks that (sid, bid, uid) names a unit of the expected kind and
// returns its path and mode.
func (l *Library) unitPath(sid, bid, uid string, kind Kind) (rel, mode string, fi os.FileInfo, err error) {
	if !validID(sid) || !validID(bid) || !validID(uid) || hidden(sid) || hidden(bid) || hidden(uid) {
		return "", "", nil, ErrNotFound
	}
	rel = join(sid, bid, uid)
	fi, err = l.root.Stat(rel)
	if err != nil {
		return "", "", nil, ErrNotFound
	}
	lower := strings.ToLower(uid)
	switch {
	case kind == KindNovel && fi.Mode().IsRegular() && strings.HasSuffix(lower, ".md"):
		mode = ModeMarkdown
	case kind == KindComic && fi.IsDir():
		mode = ModeDir
	case kind == KindComic && fi.Mode().IsRegular() && strings.HasSuffix(lower, ".cbz"):
		mode = ModeCBZ
	default:
		return "", "", nil, ErrNotFound
	}
	return rel, mode, fi, nil
}

// Chapter lists the pages of a comic unit, with their sizes. Results are
// cached until the chapter's modification time or size changes.
func (l *Library) Chapter(sid, bid, uid string) (*Chapter, error) {
	rel, mode, fi, err := l.unitPath(sid, bid, uid, KindComic)
	if err != nil {
		return nil, err
	}
	return l.chapterAt(rel, mode, fi)
}

func (l *Library) chapterAt(rel, mode string, fi os.FileInfo) (*Chapter, error) {
	if c := l.pages.get(rel, fi); c != nil {
		return c, nil
	}
	c := &Chapter{Mode: mode, ModTime: fi.ModTime(), Size: fi.Size()}
	switch mode {
	case ModeDir:
		names, err := l.dirPages(rel)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			p := Page{Name: name}
			if f, err := l.root.Open(join(rel, name)); err == nil {
				p.W, p.H = imageSize(f, name)
				f.Close()
			}
			c.Pages = append(c.Pages, p)
		}
	case ModeCBZ:
		z, closer, err := l.openZip(rel)
		if err != nil {
			return nil, err
		}
		for _, zf := range zipPages(z) {
			p := Page{Name: zf.Name}
			if r, err := zf.Open(); err == nil {
				p.W, p.H = imageSize(r, zf.Name)
				r.Close()
			}
			c.Pages = append(c.Pages, p)
		}
		closer()
	}
	if c.Pages == nil {
		c.Pages = []Page{}
	}
	c.ETag = fmt.Sprintf(`"%x-%x-%x"`, c.ModTime.UnixNano(), c.Size, len(c.Pages))
	l.pages.put(rel, c)
	return c, nil
}

func (l *Library) dirPages(rel string) ([]string, error) {
	entries, err := l.readDir(rel)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if hidden(e.Name()) || imageType(e.Name()) == "" || !l.isFile(join(rel, e.Name()), e) {
			continue
		}
		names = append(names, e.Name())
	}
	SortNatural(names)
	return names, nil
}

func (l *Library) openZip(rel string) (*zip.Reader, func(), error) {
	f, err := l.root.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	z, err := zip.NewReader(f, fi.Size())
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("open %s: %w", rel, err)
	}
	return z, func() { f.Close() }, nil
}

// zipPages returns the image entries of a cbz in natural order (spec §2.1).
func zipPages(z *zip.Reader) []*zip.File {
	var files []*zip.File
	for _, zf := range z.File {
		if !zipPageName(zf.Name) || zf.FileInfo().IsDir() {
			continue
		}
		files = append(files, zf)
	}
	sortZipFiles(files)
	return files
}

func sortZipFiles(files []*zip.File) {
	slices.SortFunc(files, func(a, b *zip.File) int { return NaturalCompare(a.Name, b.Name) })
}

func zipPageName(name string) bool {
	if name == "" || strings.HasSuffix(name, "/") || strings.HasPrefix(name, "/") || imageType(name) == "" {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || strings.HasPrefix(part, ".") || part == "__MACOSX" {
			return false
		}
	}
	return true
}

// PageFile is an opened page image.
type PageFile struct {
	io.ReadCloser
	Name        string
	ContentType string
	Size        int64
	ModTime     time.Time
	ETag        string
}

// Seeker returns the page as an io.ReadSeeker when it supports seeking
// (a file, or a stored zip entry), so it can be served with ranges.
func (p *PageFile) Seeker() io.ReadSeeker {
	if s, ok := p.ReadCloser.(io.ReadSeeker); ok {
		return s
	}
	return nil
}

// OpenPage opens page index of a comic unit.
func (l *Library) OpenPage(sid, bid, uid string, index int) (*PageFile, error) {
	rel, mode, fi, err := l.unitPath(sid, bid, uid, KindComic)
	if err != nil {
		return nil, err
	}
	c, err := l.chapterAt(rel, mode, fi)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(c.Pages) {
		return nil, ErrNotFound
	}
	name := c.Pages[index].Name
	etag := fmt.Sprintf(`"%x-%x-%x"`, c.ModTime.UnixNano(), c.Size, index)
	return l.openChapterFile(rel, mode, name, etag)
}

func (l *Library) openChapterFile(rel, mode, name, etag string) (*PageFile, error) {
	switch mode {
	case ModeDir:
		f, err := l.root.Open(join(rel, name))
		if err != nil {
			return nil, ErrNotFound
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		return &PageFile{ReadCloser: f, Name: name, ContentType: imageType(name), Size: fi.Size(), ModTime: fi.ModTime(), ETag: etag}, nil
	default:
		f, err := l.root.Open(rel)
		if err != nil {
			return nil, ErrNotFound
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		z, err := zip.NewReader(f, fi.Size())
		if err != nil {
			f.Close()
			return nil, err
		}
		for _, zf := range z.File {
			if zf.Name != name {
				continue
			}
			pf := &PageFile{Name: path.Base(name), ContentType: imageType(name), Size: int64(zf.UncompressedSize64), ModTime: fi.ModTime(), ETag: etag}
			if zf.Method == zip.Store {
				off, err := zf.DataOffset()
				if err == nil {
					pf.ReadCloser = seekCloser{io.NewSectionReader(f, off, int64(zf.CompressedSize64)), f}
					return pf, nil
				}
			}
			r, err := zf.Open()
			if err != nil {
				f.Close()
				return nil, err
			}
			pf.ReadCloser = readCloser{r, func() error { r.Close(); return f.Close() }}
			return pf, nil
		}
		f.Close()
		return nil, ErrNotFound
	}
}

type seekCloser struct {
	*io.SectionReader
	f *os.File
}

func (s seekCloser) Close() error { return s.f.Close() }

type readCloser struct {
	io.Reader
	close func() error
}

func (r readCloser) Close() error { return r.close() }

// chapterCache is an LRU of chapter page lists keyed by path.
type chapterCache struct {
	mu    sync.Mutex
	max   int
	ll    *list.List
	items map[string]*list.Element
}

type cacheEntry struct {
	key string
	c   *Chapter
}

func newChapterCache(max int) *chapterCache {
	return &chapterCache{max: max, ll: list.New(), items: map[string]*list.Element{}}
}

func (cc *chapterCache) get(key string, fi os.FileInfo) *Chapter {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	el, ok := cc.items[key]
	if !ok {
		return nil
	}
	c := el.Value.(*cacheEntry).c
	if !c.ModTime.Equal(fi.ModTime()) || c.Size != fi.Size() {
		cc.ll.Remove(el)
		delete(cc.items, key)
		return nil
	}
	cc.ll.MoveToFront(el)
	return c
}

func (cc *chapterCache) put(key string, c *Chapter) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if el, ok := cc.items[key]; ok {
		el.Value.(*cacheEntry).c = c
		cc.ll.MoveToFront(el)
		return
	}
	cc.items[key] = cc.ll.PushFront(&cacheEntry{key, c})
	for cc.ll.Len() > cc.max {
		el := cc.ll.Back()
		cc.ll.Remove(el)
		delete(cc.items, el.Value.(*cacheEntry).key)
	}
}

// forget drops every cached chapter under prefix.
func (cc *chapterCache) forget(prefix string) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	for key, el := range cc.items {
		if key == prefix || strings.HasPrefix(key, prefix+"/") {
			cc.ll.Remove(el)
			delete(cc.items, key)
		}
	}
}
