package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// static serves the frontend. Files are read into memory once (or on every
// request in development) with an ETag and a gzip copy, since the embedded
// files have no modification time for http.FileServer to use.
type static struct {
	fsys  fs.FS
	dev   bool
	files map[string]*staticFile
}

type staticFile struct {
	data  []byte
	gz    []byte
	etag  string
	ctype string
}

func newStatic(fsys fs.FS, dev bool) (*static, error) {
	s := &static{fsys: fsys, dev: dev, files: map[string]*staticFile{}}
	if dev {
		return s, nil
	}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := load(fsys, p)
		if err != nil {
			return err
		}
		s.files[p] = f
		return nil
	})
	return s, err
}

func load(fsys fs.FS, p string) (*staticFile, error) {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	f := &staticFile{
		data:  data,
		etag:  `"` + hex.EncodeToString(sum[:8]) + `"`,
		ctype: mime.TypeByExtension(path.Ext(p)),
	}
	if f.ctype == "" {
		f.ctype = http.DetectContentType(data)
	}
	switch path.Ext(p) {
	case ".js", ".html", ".svg", ".css", ".json":
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(data)
		zw.Close()
		f.gz = buf.Bytes()
	}
	return f, nil
}

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if p == "" {
		p = "index.html"
	}
	var f *staticFile
	if s.dev {
		var err error
		if f, err = load(s.fsys, p); err != nil {
			http.NotFound(w, r)
			return
		}
	} else if f = s.files[p]; f == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("ETag", f.etag)
	h.Set("Cache-Control", "no-cache")
	h.Set("Vary", "Accept-Encoding")
	if match := r.Header.Get("If-None-Match"); match != "" && match == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := f.data
	if f.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		body = f.gz
	}
	w.Write(body)
}
