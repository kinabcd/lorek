package library

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Article is one novel unit.
type Article struct {
	Title    string
	Markdown string
	ModTime  time.Time
	ETag     string
}

func fileETag(fi os.FileInfo) string {
	return fmt.Sprintf(`"%x-%x"`, fi.ModTime().UnixNano(), fi.Size())
}

// Article reads a novel unit.
func (l *Library) Article(sid, bid, uid string) (*Article, error) {
	rel, _, fi, err := l.unitPath(sid, bid, uid, KindNovel)
	if err != nil {
		return nil, err
	}
	data, err := l.root.ReadFile(rel)
	if err != nil {
		return nil, err
	}
	return &Article{
		Title:    UnitTitle(uid),
		Markdown: strings.TrimPrefix(string(data), "\uFEFF"),
		ModTime:  fi.ModTime(),
		ETag:     fileETag(fi),
	}, nil
}

// OpenAsset opens an image under a novel book, such as "images/001.jpg".
func (l *Library) OpenAsset(sid, bid, asset string) (*PageFile, error) {
	if !validID(sid) || !validID(bid) {
		return nil, ErrNotFound
	}
	parts := strings.Split(asset, "/")
	for _, p := range parts {
		if !validID(p) || hidden(p) {
			return nil, ErrNotFound
		}
	}
	if imageType(asset) == "" {
		return nil, ErrNotFound
	}
	rel := join(append([]string{sid, bid}, parts...)...)
	f, err := l.root.Open(rel)
	if err != nil {
		return nil, ErrNotFound
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotFound
	}
	return &PageFile{ReadCloser: f, Name: fi.Name(), ContentType: imageType(asset), Size: fi.Size(), ModTime: fi.ModTime(), ETag: fileETag(fi)}, nil
}

// OpenCover opens the cover of a series: cover.<ext>, or for a comic without
// one, the first page of the first chapter that has pages.
func (l *Library) OpenCover(sid string) (*PageFile, error) {
	s, err := l.readSeries(sid)
	if err != nil {
		return nil, err
	}
	if s.cover != "" {
		f, err := l.root.Open(join(sid, s.cover))
		if err != nil {
			return nil, ErrNotFound
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		return &PageFile{ReadCloser: f, Name: s.cover, ContentType: imageType(s.cover), Size: fi.Size(), ModTime: fi.ModTime(), ETag: fileETag(fi)}, nil
	}
	if s.Type != KindComic {
		return nil, ErrNotFound
	}
	for _, b := range s.Books {
		for _, u := range b.Units {
			if pf, err := l.OpenPage(sid, b.ID, u.ID, 0); err == nil {
				return pf, nil
			}
		}
	}
	return nil, ErrNotFound
}
