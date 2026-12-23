// Package folder is a source plugin that serves a directory of comics on
// the machine Lorek runs on (setting source: folder). Each subdirectory of
// the root is a series; each subdirectory of images, or .cbz/.zip file,
// inside a series is a chapter.
package folder

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// Plugin serves a folder as a source plugin.
var Plugin = plugin.Plugin{
	Name: "本機資料夾",
	Settings: []plugin.Field{
		{
			Key: "path", Label: "主資料夾", Type: plugin.FieldText, Required: true, Placeholder: "/srv/comics",
			Help: "Lorek 所在機器上的絕對路徑。每個子資料夾是一部漫畫，裡面的每個圖片資料夾或 .cbz／.zip 是一話",
		},
	},
	Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
		s, err := New(instance, strings.TrimSpace(settings["path"]))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", source.ErrInvalid, err)
		}
		return s, nil
	},
}

const pageSize = 60

var imageTypes = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".gif":  "image/gif",
	".avif": "image/avif",
}

func imageType(name string) string {
	return imageTypes[strings.ToLower(path.Ext(name))]
}

func isArchive(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".cbz", ".zip":
		return true
	}
	return false
}

func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || name == "__MACOSX" || name == "@eaDir"
}

// Source is one root folder. Paths are opened through an os.Root, so IDs
// from the browser cannot reach outside it.
type Source struct {
	id   string
	root *os.Root
}

var _ source.Online = (*Source)(nil)

func New(id, dir string) (*Source, error) {
	if dir == "" {
		return nil, errors.New("請填寫主資料夾")
	}
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("主資料夾必須是絕對路徑：%s", dir)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("無法讀取主資料夾：%v", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("不是資料夾：%s", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("無法開啟主資料夾：%v", err)
	}
	return &Source{id: id, root: root}, nil
}

func (s *Source) Close() error { return s.root.Close() }

func (s *Source) Info() source.Info {
	return source.Info{ID: s.id, Name: "本機資料夾", Online: true}
}

// idOf is the ID of a series folder or chapter: Lorek uses IDs as file
// names, so they may only hold ASCII letters, digits, '_' and '-'. A name
// is found again from its ID by listing its folder.
func idOf(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:8])
}

func (s *Source) readDir(rel string) ([]fs.DirEntry, error) {
	f, err := s.root.Open(rel)
	if err != nil {
		return nil, notFound(err)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, notFound(err)
	}
	return entries, nil
}

func notFound(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
		return source.ErrNotFound
	}
	return err
}

// isDir follows symbolic links, which a collection may well use.
func (s *Source) isDir(rel string, e fs.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&fs.ModeSymlink == 0 {
		return false
	}
	fi, err := s.root.Stat(rel)
	return err == nil && fi.IsDir()
}

func (s *Source) Catalogs(ctx context.Context) ([]source.Catalog, []source.Category, error) {
	return []source.Catalog{{ID: "all", Name: "全部", Latest: true}}, []source.Category{}, nil
}

type entry struct {
	id   string
	name string
	mod  time.Time
}

// series lists the series folders.
func (s *Source) series() ([]entry, error) {
	entries, err := s.readDir(".")
	if err != nil {
		return nil, err
	}
	var out []entry
	for _, e := range entries {
		if hidden(e.Name()) || !s.isDir(e.Name(), e) {
			continue
		}
		var mod time.Time
		if fi, err := s.root.Stat(e.Name()); err == nil {
			mod = fi.ModTime()
		}
		out = append(out, entry{idOf(e.Name()), e.Name(), mod})
	}
	return out, nil
}

// seriesDir finds the folder of series sid.
func (s *Source) seriesDir(sid string) (string, error) {
	list, err := s.series()
	if err != nil {
		return "", err
	}
	for _, e := range list {
		if e.id == sid {
			return e.name, nil
		}
	}
	return "", source.ErrNotFound
}

// Browse lists every series in all modes; search matches names.
func (s *Source) Browse(ctx context.Context, req source.BrowseRequest) ([]source.Item, bool, error) {
	list, err := s.series()
	if err != nil {
		return nil, false, err
	}
	if req.Mode == source.BrowseSearch {
		q := strings.ToLower(strings.TrimSpace(req.Query))
		list = slices.DeleteFunc(list, func(e entry) bool { return !strings.Contains(strings.ToLower(e.name), q) })
	}
	if req.Mode == source.BrowseLatest {
		slices.SortFunc(list, func(a, b entry) int { return b.mod.Compare(a.mod) })
	} else {
		slices.SortFunc(list, func(a, b entry) int { return library.NaturalCompare(a.name, b.name) })
	}
	page := max(req.Page, 1)
	start := min((page-1)*pageSize, len(list))
	end := min(start+pageSize, len(list))
	items := make([]source.Item, 0, end-start)
	for _, e := range list[start:end] {
		items = append(items, source.Item{
			SeriesSummary: summary(e.id, e.name),
			InLibrary:     true,
			Categories:    []string{},
		})
	}
	return items, end < len(list), nil
}

func summary(id, name string) source.SeriesSummary {
	return source.SeriesSummary{ID: id, Kind: source.KindComic, Name: name, Authors: []string{}, Tags: []string{}, Status: "ongoing"}
}

// units lists the chapter names in the folder dir of a series, in natural
// order.
func (s *Source) units(dir string) ([]string, error) {
	entries, err := s.readDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if hidden(n) {
			continue
		}
		if s.isDir(path.Join(dir, n), e) || isArchive(n) {
			out = append(out, n)
		}
	}
	library.SortNatural(out)
	return out, nil
}

func (s *Source) Series(ctx context.Context, sid string) (*source.SeriesDetail, error) {
	dir, err := s.seriesDir(sid)
	if err != nil {
		return nil, err
	}
	units, err := s.units(dir)
	if err != nil {
		return nil, err
	}
	d := &source.SeriesDetail{SeriesSummary: summary(sid, dir)}
	book := source.Book{ID: source.OnlineBook, Title: source.OnlineBook, Units: []source.Unit{}}
	for _, u := range units {
		title := u
		if isArchive(u) {
			title = strings.TrimSuffix(u, path.Ext(u))
		}
		book.Units = append(book.Units, source.Unit{ID: idOf(u), Title: title})
	}
	d.Books = []source.Book{book}
	if ci := s.comicInfo(dir, units); ci != nil {
		ci.apply(d)
	}
	return d, nil
}

func (s *Source) Refresh(ctx context.Context, sid string) error {
	_, err := s.seriesDir(sid)
	return err
}

// ---- ComicInfo.xml ----

type comicInfo struct {
	Series    string `xml:"Series"`
	Summary   string `xml:"Summary"`
	Writer    string `xml:"Writer"`
	Penciller string `xml:"Penciller"`
	Genre     string `xml:"Genre"`
	Tags      string `xml:"Tags"`
}

// comicInfo reads ComicInfo.xml from the series folder, or else from its
// first archive.
func (s *Source) comicInfo(sid string, units []string) *comicInfo {
	if f, err := s.root.Open(path.Join(sid, "ComicInfo.xml")); err == nil {
		defer f.Close()
		return parseComicInfo(f)
	}
	for _, u := range units {
		if !isArchive(u) {
			continue
		}
		z, closeZip, err := s.openZip(path.Join(sid, u))
		if err != nil {
			return nil
		}
		defer closeZip()
		for _, zf := range z.File {
			if strings.EqualFold(zf.Name, "ComicInfo.xml") {
				rc, err := zf.Open()
				if err != nil {
					return nil
				}
				defer rc.Close()
				return parseComicInfo(rc)
			}
		}
		return nil
	}
	return nil
}

func parseComicInfo(r io.Reader) *comicInfo {
	var ci comicInfo
	if err := xml.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&ci); err != nil {
		return nil
	}
	return &ci
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' || r == '、' || r == ';' }) {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (ci *comicInfo) apply(d *source.SeriesDetail) {
	if n := strings.TrimSpace(ci.Series); n != "" {
		d.Name = n
	}
	d.Summary = strings.TrimSpace(ci.Summary)
	for _, a := range splitList(ci.Writer + "," + ci.Penciller) {
		if !slices.Contains(d.Authors, a) {
			d.Authors = append(d.Authors, a)
		}
	}
	for _, t := range splitList(ci.Genre + "," + ci.Tags) {
		if !slices.Contains(d.Tags, t) {
			d.Tags = append(d.Tags, t)
		}
	}
}

// ---- pages ----

func (s *Source) openZip(rel string) (*zip.Reader, func(), error) {
	f, err := s.root.Open(rel)
	if err != nil {
		return nil, nil, notFound(err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	z, err := zip.NewReader(f, fi.Size())
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("無法讀取 %s：%v", rel, err)
	}
	return z, func() { f.Close() }, nil
}

func zipPage(zf *zip.File) bool {
	n := zf.Name
	if zf.FileInfo().IsDir() || strings.HasPrefix(n, "/") || imageType(n) == "" {
		return false
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".." || hidden(part) {
			return false
		}
	}
	return true
}

// unitPath finds the path of a chapter from its IDs.
func (s *Source) unitPath(sid, bid, uid string) (string, error) {
	if bid != source.OnlineBook {
		return "", source.ErrNotFound
	}
	dir, err := s.seriesDir(sid)
	if err != nil {
		return "", err
	}
	units, err := s.units(dir)
	if err != nil {
		return "", err
	}
	for _, u := range units {
		if idOf(u) == uid {
			return path.Join(dir, u), nil
		}
	}
	return "", source.ErrNotFound
}

// pages lists the page names of a chapter folder or archive. For an
// archive, z is the open archive and must be closed with done.
func (s *Source) pages(rel string) (names []string, z *zip.Reader, done func(), err error) {
	if isArchive(rel) {
		z, done, err = s.openZip(rel)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, zf := range z.File {
			if zipPage(zf) {
				names = append(names, zf.Name)
			}
		}
		library.SortNatural(names)
		return names, z, done, nil
	}
	entries, err := s.readDir(rel)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, e := range entries {
		if !hidden(e.Name()) && imageType(e.Name()) != "" && !s.isDir(path.Join(rel, e.Name()), e) {
			names = append(names, e.Name())
		}
	}
	library.SortNatural(names)
	return names, nil, func() {}, nil
}

func (s *Source) Pages(ctx context.Context, sid, bid, uid string) ([]source.Page, error) {
	rel, err := s.unitPath(sid, bid, uid)
	if err != nil {
		return nil, err
	}
	names, _, done, err := s.pages(rel)
	if err != nil {
		return nil, err
	}
	done()
	out := make([]source.Page, len(names))
	for i, n := range names {
		out[i] = source.Page{Name: path.Base(n)}
	}
	return out, nil
}

func (s *Source) OpenPage(ctx context.Context, sid, bid, uid string, index int) (io.ReadCloser, string, error) {
	rel, err := s.unitPath(sid, bid, uid)
	if err != nil {
		return nil, "", err
	}
	return s.openPage(rel, index)
}

func (s *Source) openPage(rel string, index int) (io.ReadCloser, string, error) {
	names, z, done, err := s.pages(rel)
	if err != nil {
		return nil, "", err
	}
	if index < 0 || index >= len(names) {
		done()
		return nil, "", source.ErrNotFound
	}
	n := names[index]
	if z == nil {
		f, err := s.root.Open(path.Join(rel, n))
		if err != nil {
			return nil, "", notFound(err)
		}
		return f, imageType(n), nil
	}
	zf, err := z.Open(n)
	if err != nil {
		done()
		return nil, "", notFound(err)
	}
	return readCloser{zf, func() error { zf.Close(); done(); return nil }}, imageType(n), nil
}

type readCloser struct {
	io.Reader
	close func() error
}

func (r readCloser) Close() error { return r.close() }

// Cover is an image named cover in the series folder, or else the first
// page of the first chapter.
func (s *Source) Cover(ctx context.Context, sid string) (io.ReadCloser, string, error) {
	dir, err := s.seriesDir(sid)
	if err != nil {
		return nil, "", err
	}
	entries, err := s.readDir(dir)
	if err != nil {
		return nil, "", err
	}
	for _, e := range entries {
		n := e.Name()
		if t := imageType(n); t != "" && strings.EqualFold(strings.TrimSuffix(n, path.Ext(n)), "cover") {
			f, err := s.root.Open(path.Join(dir, n))
			if err == nil {
				return f, t, nil
			}
		}
	}
	units, err := s.units(dir)
	if err != nil {
		return nil, "", err
	}
	for _, u := range units {
		if rc, t, err := s.openPage(path.Join(dir, u), 0); err == nil {
			return rc, t, nil
		}
	}
	return nil, "", source.ErrNotFound
}

func (s *Source) Article(ctx context.Context, sid, bid, uid string) (string, error) {
	return "", source.ErrWrongKind
}

func (s *Source) Asset(ctx context.Context, sid, bid, uid, p string) (io.ReadCloser, string, error) {
	return nil, "", source.ErrNotFound
}
