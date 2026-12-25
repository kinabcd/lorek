package library

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/kinabcd/lorek/internal/fsutil"
)

// AddCBZ adds uploaded .cbz files as chapters of a comic book. Each file is
// checked before it is put in place, and when one fails none is kept.
func (l *Library) AddCBZ(sid, bid string, files []Upload) (*Series, error) {
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.bookOf(sid, bid, KindComic); err != nil {
		return nil, err
	}
	book := join(sid, bid)
	var placed []string
	fail := func(err error) (*Series, error) {
		for _, p := range placed {
			l.root.Remove(p)
		}
		return nil, err
	}
	for _, f := range files {
		name := path.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		if !strings.EqualFold(path.Ext(name), ".cbz") {
			return fail(invalid("%s: not a .cbz file", name))
		}
		base, err := encode(strings.TrimSuffix(name, path.Ext(name)))
		if err != nil {
			return fail(err)
		}
		uid := base + ".cbz"
		if l.taken(book, uid) {
			return fail(exists(name))
		}
		tmp := join(book, fsutil.TempName(uid))
		if err := l.copyTo(tmp, f.R); err != nil {
			return fail(err)
		}
		if err := l.checkCBZ(tmp); err != nil {
			l.root.Remove(tmp)
			return fail(invalid("%s: %v", name, err))
		}
		if err := l.root.Rename(tmp, join(book, uid)); err != nil {
			l.root.Remove(tmp)
			return fail(err)
		}
		placed = append(placed, join(book, uid))
	}
	return l.done(sid)
}

func (l *Library) copyTo(rel string, r io.Reader) error {
	f, err := l.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		l.root.Remove(rel)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		l.root.Remove(rel)
		return err
	}
	return f.Close()
}

// checkCBZ verifies an uploaded cbz: it must open as a zip, hold at least one
// page, and have no absolute or ".." entries.
func (l *Library) checkCBZ(rel string) error {
	z, closer, err := l.openZip(rel)
	if err != nil {
		return fmt.Errorf("not a valid zip file")
	}
	defer closer()
	for _, zf := range z.File {
		name := strings.ReplaceAll(zf.Name, "\\", "/")
		if strings.HasPrefix(name, "/") || path.IsAbs(name) || strings.Contains(name, ":") && len(name) > 1 && name[1] == ':' {
			return fmt.Errorf("absolute path %q", zf.Name)
		}
		for _, part := range strings.Split(name, "/") {
			if part == ".." {
				return fmt.Errorf("path %q leaves the archive", zf.Name)
			}
		}
	}
	if len(zipPages(z)) == 0 {
		return fmt.Errorf("no images")
	}
	return nil
}

// AddImageChapter creates a directory-mode chapter from uploaded images, in
// upload order.
func (l *Library) AddImageChapter(sid, bid, title string, files []Upload) (*Series, string, error) {
	uid, err := encode(title)
	if err != nil {
		return nil, "", err
	}
	if len(files) == 0 {
		return nil, "", invalid("no images")
	}
	for _, f := range files {
		if imageType(f.Name) == "" {
			return nil, "", invalid("%s: not an image", f.Name)
		}
	}
	unlock := l.lock(sid)
	defer unlock()
	if _, err := l.bookOf(sid, bid, KindComic); err != nil {
		return nil, "", err
	}
	book := join(sid, bid)
	if l.taken(book, uid) {
		return nil, "", exists(title)
	}
	tmp := join(book, fsutil.TempName(uid))
	if err := l.root.Mkdir(tmp, 0o755); err != nil {
		return nil, "", err
	}
	width := pageWidth(len(files))
	for i, f := range files {
		if err := l.copyTo(join(tmp, pageName(i, width, f.Name)), f.R); err != nil {
			l.root.RemoveAll(tmp)
			return nil, "", err
		}
	}
	if err := l.root.Rename(tmp, join(book, uid)); err != nil {
		l.root.RemoveAll(tmp)
		return nil, "", err
	}
	s, err := l.done(sid)
	return s, uid, err
}

// PlanItem is one page of an edited chapter: an existing page (Keep, its
// name) or an uploaded image (Upload, its multipart field).
type PlanItem struct {
	Keep   string `json:"keep,omitempty"`
	Upload string `json:"upload,omitempty"`
}

// EditPages rebuilds a chapter in the order of plan, renaming every page to
// 0001.<ext>, 0002.<ext>... and keeping ComicInfo.xml. ifMatch must equal the
// chapter's current ETag, or be "*".
func (l *Library) EditPages(sid, bid, uid, ifMatch string, plan []PlanItem, uploads map[string]Upload) (*Chapter, error) {
	unlock := l.lock(sid)
	defer unlock()
	rel, mode, fi, err := l.unitPath(sid, bid, uid, KindComic)
	if err != nil {
		return nil, err
	}
	c, err := l.chapterAt(rel, mode, fi)
	if err != nil {
		return nil, err
	}
	if ifMatch != "*" && ifMatch != c.ETag {
		return nil, ErrConflict
	}
	if len(plan) == 0 {
		return nil, invalid("a chapter needs at least one page")
	}
	existing := map[string]bool{}
	for _, p := range c.Pages {
		existing[p.Name] = true
	}
	used := map[string]bool{}
	for _, it := range plan {
		switch {
		case it.Keep != "" && it.Upload == "":
			if !existing[it.Keep] {
				return nil, invalid("unknown page %q", it.Keep)
			}
			if used["k:"+it.Keep] {
				return nil, invalid("page %q listed twice", it.Keep)
			}
			used["k:"+it.Keep] = true
		case it.Upload != "" && it.Keep == "":
			u, ok := uploads[it.Upload]
			if !ok {
				return nil, invalid("missing upload %q", it.Upload)
			}
			if imageType(u.Name) == "" {
				return nil, invalid("%s: not an image", u.Name)
			}
			if used["u:"+it.Upload] {
				return nil, invalid("upload %q listed twice", it.Upload)
			}
			used["u:"+it.Upload] = true
		default:
			return nil, invalid("each page needs keep or upload")
		}
	}
	width := pageWidth(len(plan))
	switch mode {
	case ModeDir:
		err = l.rebuildDir(rel, plan, uploads, width)
	case ModeCBZ:
		err = l.rebuildCBZ(rel, plan, uploads, width)
	}
	if err != nil {
		return nil, err
	}
	l.pages.forget(rel)
	l.Refresh(sid)
	return l.Chapter(sid, bid, uid)
}

func (l *Library) rebuildDir(rel string, plan []PlanItem, uploads map[string]Upload, width int) error {
	dir, name := path.Split(rel)
	tmp := dir + fsutil.TempName(name)
	if err := l.root.Mkdir(tmp, 0o755); err != nil {
		return err
	}
	fail := func(err error) error {
		l.root.RemoveAll(tmp)
		return err
	}
	for i, it := range plan {
		if it.Keep != "" {
			dst := join(tmp, pageName(i, width, it.Keep))
			if err := l.linkOrCopy(join(rel, it.Keep), dst); err != nil {
				return fail(err)
			}
			continue
		}
		u := uploads[it.Upload]
		if err := l.copyTo(join(tmp, pageName(i, width, u.Name)), u.R); err != nil {
			return fail(err)
		}
	}
	entries, _ := l.readDir(rel)
	for _, e := range entries {
		if strings.EqualFold(e.Name(), comicInfo) {
			if err := l.linkOrCopy(join(rel, e.Name()), join(tmp, e.Name())); err != nil {
				return fail(err)
			}
		}
	}
	// swap: old -> .old-*, tmp -> rel, remove old; so rel
	// never holds half a chapter. Stopped in between, cleanup puts old back
	old := dir + fsutil.OldName(name)
	if err := l.root.Rename(rel, old); err != nil {
		return fail(err)
	}
	if err := l.root.Rename(tmp, rel); err != nil {
		l.root.Rename(old, rel)
		return fail(err)
	}
	l.root.RemoveAll(old)
	return nil
}

func (l *Library) linkOrCopy(src, dst string) error {
	if err := l.root.Link(src, dst); err == nil {
		return nil
	}
	in, err := l.root.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return l.copyTo(dst, in)
}

func (l *Library) rebuildCBZ(rel string, plan []PlanItem, uploads map[string]Upload, width int) error {
	z, closer, err := l.openZip(rel)
	if err != nil {
		return err
	}
	defer closer()
	byName := map[string]*zip.File{}
	var info *zip.File
	for _, zf := range z.File {
		byName[zf.Name] = zf
		if strings.EqualFold(path.Clean(zf.Name), comicInfo) {
			info = zf
		}
	}
	return fsutil.WriteFileIn(l.root, rel, 0o644, func(w io.Writer) error {
		zw := zip.NewWriter(w)
		for i, it := range plan {
			if it.Keep != "" {
				if err := copyRaw(zw, byName[it.Keep], pageName(i, width, it.Keep)); err != nil {
					return err
				}
				continue
			}
			u := uploads[it.Upload]
			hw, err := zw.CreateHeader(&zip.FileHeader{Name: pageName(i, width, u.Name), Method: zip.Store})
			if err != nil {
				return err
			}
			if _, err := io.Copy(hw, u.R); err != nil {
				return err
			}
		}
		if info != nil {
			if err := copyRaw(zw, info, comicInfo); err != nil {
				return err
			}
		}
		return zw.Close()
	})
}

// copyRaw copies a zip entry under a new name without recompressing it.
func copyRaw(zw *zip.Writer, zf *zip.File, name string) error {
	hdr := zf.FileHeader
	hdr.Name = name
	r, err := zf.OpenRaw()
	if err != nil {
		return err
	}
	w, err := zw.CreateRaw(&hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// pageWidth is the number of digits in page names: at least 3.
func pageWidth(n int) int {
	return max(3, len(fmt.Sprint(n)))
}

// pageName names page i (0-based) with the extension of orig.
func pageName(i, width int, orig string) string {
	ext := strings.ToLower(path.Ext(orig))
	return fmt.Sprintf("%0*d%s", width, i+1, ext)
}
