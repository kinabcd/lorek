package server

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type env struct {
	t    *testing.T
	dir  string
	srv  *httptest.Server
	lib  *library.Library
	data string
	s    *Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ui := t.TempDir()
	os.WriteFile(filepath.Join(ui, "index.html"), []byte("<lorek-app></lorek-app>"), 0o644)
	os.WriteFile(filepath.Join(ui, "main.js"), []byte(strings.Repeat("console.log(1);", 100)), 0o644)
	t.Setenv("LOREK_UI", ui)

	data := t.TempDir()
	contents := filepath.Join(data, "contents")
	files := map[string][]byte{
		"範例小說/第一卷/第1章.md":       []byte("一"),
		"範例小說/第一卷/第2章.md":       []byte("二"),
		"範例小說/第一卷/images/a.png": pngBytes(t, 2, 2),
		"範例小說/第二卷/第1章.md":       []byte("三"),
		"漫畫/-/第1話/001.png":      pngBytes(t, 4, 9),
		"漫畫/-/第1話/002.png":      pngBytes(t, 4, 3),
	}
	for name, b := range files {
		p := filepath.Join(contents, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, b, 0o644)
	}
	lib, err := library.Open(contents)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	s, err := New(data, lib, testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, lib: lib, data: data, s: s}
}

// do sends a request and decodes a JSON response into out (when not nil).
func (e *env) do(method, path string, body io.Reader, header http.Header, out any) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp
}

func (e *env) json(method, path string, v any, out any) *http.Response {
	b, _ := json.Marshal(v)
	return e.do(method, path, bytes.NewReader(b), nil, out)
}

func seg(parts ...string) string {
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func multipartBody(t *testing.T, fields map[string]string, files map[string][][2]string) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	for field, list := range files {
		for _, f := range list {
			w, _ := mw.CreateFormFile(field, f[0])
			w.Write([]byte(f[1]))
		}
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestStatic(t *testing.T) {
	e := newEnv(t)
	resp := e.do("GET", "/", nil, nil, nil)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "lorek-app") {
		t.Fatalf("index %d %s", resp.StatusCode, body)
	}
	etag := resp.Header.Get("ETag")
	if r := e.do("GET", "/", nil, http.Header{"If-None-Match": {etag}}, nil); r.StatusCode != 304 {
		t.Fatalf("revalidate %d", r.StatusCode)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/main.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	r, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.Header.Get("Content-Encoding") != "gzip" {
		t.Fatal("main.js not gzipped")
	}
	zr, _ := gzip.NewReader(r.Body)
	if js, _ := io.ReadAll(zr); !strings.HasPrefix(string(js), "console.log") {
		t.Fatal("bad gzip body")
	}
	if r := e.do("GET", "/api/nope", nil, nil, nil); r.StatusCode != 404 {
		t.Fatalf("unknown api %d", r.StatusCode)
	}
}

func TestSeriesAPI(t *testing.T) {
	e := newEnv(t)
	var list []library.Summary
	e.do("GET", "/api/series?type=novel", nil, nil, &list)
	if len(list) != 1 || list[0].ID != "範例小說" {
		t.Fatalf("list %+v", list)
	}

	var ser library.Series
	resp := e.json("POST", "/api/series", map[string]any{"folder": "Re:Zero", "type": "novel", "name": "Re:Zero", "authors": []string{"長月"}}, &ser)
	if resp.StatusCode != 201 || ser.ID != "Re%3AZero" {
		t.Fatalf("create %d %+v", resp.StatusCode, ser)
	}
	if r := e.json("POST", "/api/series", map[string]any{"folder": "Re:Zero", "type": "novel", "name": "x"}, nil); r.StatusCode != 409 {
		t.Fatalf("duplicate %d", r.StatusCode)
	}
	e.do("GET", "/api/series?q=長月", nil, nil, &list)
	if len(list) != 1 {
		t.Fatalf("search %+v", list)
	}
	// the escaped id round-trips through the URL
	if r := e.do("GET", "/api/series/"+seg("Re%3AZero"), nil, nil, &ser); r.StatusCode != 200 || ser.Name != "Re:Zero" {
		t.Fatalf("get %d %+v", r.StatusCode, ser)
	}
	if r := e.json("PUT", "/api/series/"+seg("Re%3AZero")+"/meta", map[string]any{"name": "從零", "status": "completed", "tags": []string{"奇幻"}}, &ser); r.StatusCode != 200 || ser.Status != "completed" {
		t.Fatalf("meta %d %+v", r.StatusCode, ser)
	}
	var tags []countItem
	e.do("GET", "/api/tags", nil, nil, &tags)
	if len(tags) != 1 || tags[0].Name != "奇幻" {
		t.Fatalf("tags %+v", tags)
	}
	if r := e.json("PATCH", "/api/series/"+seg("Re%3AZero"), map[string]string{"folder": "從零開始"}, &ser); r.StatusCode != 200 || ser.ID != "從零開始" {
		t.Fatalf("rename %d %+v", r.StatusCode, ser)
	}
	if r := e.do("DELETE", "/api/series/"+seg("從零開始"), nil, nil, nil); r.StatusCode != 204 {
		t.Fatalf("delete %d", r.StatusCode)
	}
	if r := e.do("GET", "/api/series/"+seg("從零開始"), nil, nil, nil); r.StatusCode != 404 {
		t.Fatalf("deleted %d", r.StatusCode)
	}
}

func TestCoverAPI(t *testing.T) {
	e := newEnv(t)
	if r := e.do("GET", "/api/series/"+seg("範例小說")+"/cover", nil, nil, nil); r.StatusCode != 404 {
		t.Fatalf("no cover %d", r.StatusCode)
	}
	if r := e.do("GET", "/api/series/"+seg("漫畫")+"/cover", nil, nil, nil); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("fallback cover %d", r.StatusCode)
	}
	img := pngBytes(t, 3, 3)
	var ser library.Series
	if r := e.do("PUT", "/api/series/"+seg("範例小說")+"/cover", bytes.NewReader(img), http.Header{"Content-Type": {"image/png"}}, &ser); r.StatusCode != 200 || !ser.HasCover {
		t.Fatalf("put cover %d", r.StatusCode)
	}
	r := e.do("GET", "/api/series/"+seg("範例小說")+"/cover", nil, nil, nil)
	if body, _ := io.ReadAll(r.Body); !bytes.Equal(body, img) {
		t.Fatal("cover body")
	}
	if r := e.do("GET", "/api/series/"+seg("範例小說")+"/cover", nil, http.Header{"If-None-Match": {r.Header.Get("ETag")}}, nil); r.StatusCode != 304 {
		t.Fatalf("cover 304: %d", r.StatusCode)
	}
	if r := e.do("DELETE", "/api/series/"+seg("範例小說")+"/cover", nil, nil, &ser); r.StatusCode != 200 || ser.HasCover {
		t.Fatalf("delete cover %d", r.StatusCode)
	}
}

func TestNovelAPI(t *testing.T) {
	e := newEnv(t)
	base := "/api/novel/" + seg("範例小說", "第一卷")
	var art articleResponse
	resp := e.do("GET", base+"/"+seg("第2章.md"), nil, nil, &art)
	if resp.StatusCode != 200 || art.Markdown != "二" || art.Prev.Unit != "第1章.md" || art.Next.Book != "第二卷" {
		t.Fatalf("article %d %+v", resp.StatusCode, art)
	}
	etag := resp.Header.Get("ETag")
	if r := e.do("PUT", base+"/"+seg("第2章.md"), strings.NewReader("x"), http.Header{"Content-Type": {"text/markdown"}}, nil); r.StatusCode != 428 {
		t.Fatalf("missing If-Match %d", r.StatusCode)
	}
	if r := e.do("PUT", base+"/"+seg("第2章.md"), strings.NewReader("x"), http.Header{"If-Match": {`"old"`}, "Content-Type": {"text/markdown"}}, nil); r.StatusCode != 412 {
		t.Fatalf("stale %d", r.StatusCode)
	}
	if r := e.do("PUT", base+"/"+seg("第2章.md"), strings.NewReader("新"), http.Header{"If-Match": {etag}, "Content-Type": {"text/markdown"}}, nil); r.StatusCode != 200 {
		t.Fatalf("save %d", r.StatusCode)
	}
	var created unitResponse
	if r := e.json("POST", base, map[string]string{"title": "第3章 上/下", "markdown": "m"}, &created); r.StatusCode != 201 || created.Unit != "第3章 上%2F下.md" {
		t.Fatalf("create %d %+v", r.StatusCode, created)
	}
	body, ct := multipartBody(t, nil, map[string][][2]string{"files": {{"外傳.txt", "文字"}}})
	var ser library.Series
	if r := e.do("POST", base, body, http.Header{"Content-Type": {ct}}, &ser); r.StatusCode != 200 || len(ser.Books[0].Units) != 4 {
		t.Fatalf("import %d", r.StatusCode)
	}
	var moved unitResponse
	if r := e.json("PATCH", base+"/"+seg("外傳.md"), map[string]string{"title": "番外", "book": "第二卷"}, &moved); r.StatusCode != 200 || moved.Unit != "番外.md" {
		t.Fatalf("move %d %+v", r.StatusCode, moved)
	}
	if r := e.do("DELETE", "/api/novel/"+seg("範例小說", "第二卷", "番外.md"), nil, nil, nil); r.StatusCode != 200 {
		t.Fatalf("delete %d", r.StatusCode)
	}
	if r := e.do("GET", base+"/asset/images/a.png", nil, nil, nil); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("asset %d", r.StatusCode)
	}
	if r := e.do("GET", base+"/asset/../../../x", nil, nil, nil); r.StatusCode == 200 {
		t.Fatal("asset traversal")
	}
	body, ct = multipartBody(t, nil, map[string][][2]string{"file": {{"b.png", string(pngBytes(t, 1, 1))}}})
	var asset map[string]string
	if r := e.do("POST", base+"/asset", body, http.Header{"Content-Type": {ct}}, &asset); r.StatusCode != 201 || asset["path"] != "images/b.png" {
		t.Fatalf("upload asset %d %+v", r.StatusCode, asset)
	}
	// comic endpoints refuse a novel
	if r := e.do("GET", "/api/comic/"+seg("範例小說", "第一卷", "第1章.md"), nil, nil, nil); r.StatusCode != 400 {
		t.Fatalf("wrong kind %d", r.StatusCode)
	}
}

func TestComicAPI(t *testing.T) {
	e := newEnv(t)
	base := "/api/comic/" + seg("漫畫", "-")
	var ch chapterResponse
	resp := e.do("GET", base+"/"+seg("第1話"), nil, nil, &ch)
	if resp.StatusCode != 200 || len(ch.Pages) != 2 || ch.Pages[0].H != 9 || ch.Mode != "dir" {
		t.Fatalf("chapter %d %+v", resp.StatusCode, ch)
	}
	etag := resp.Header.Get("ETag")
	if r := e.do("GET", base+"/"+seg("第1話")+"/1", nil, nil, nil); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("page %d", r.StatusCode)
	}
	if r := e.do("GET", base+"/"+seg("第1話")+"/9", nil, nil, nil); r.StatusCode != 404 {
		t.Fatalf("missing page %d", r.StatusCode)
	}

	// upload a cbz
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("1.png")
	w.Write(pngBytes(t, 5, 5))
	zw.Close()
	body, ct := multipartBody(t, nil, map[string][][2]string{"files": {{"第2話.cbz", zbuf.String()}}})
	var ser library.Series
	if r := e.do("POST", base, body, http.Header{"Content-Type": {ct}}, &ser); r.StatusCode != 200 || len(ser.Books[0].Units) != 2 {
		t.Fatalf("cbz %d", r.StatusCode)
	}
	// images as a new chapter
	body, ct = multipartBody(t, map[string]string{"title": "第3話"}, map[string][][2]string{"files": {{"a.png", string(pngBytes(t, 1, 2))}}})
	var created unitResponse
	if r := e.do("POST", base, body, http.Header{"Content-Type": {ct}}, &created); r.StatusCode != 201 || created.Unit != "第3話" {
		t.Fatalf("images %d", r.StatusCode)
	}
	// edit pages: reverse and insert
	plan, _ := json.Marshal([]library.PlanItem{{Keep: "002.png"}, {Upload: "n1"}, {Keep: "001.png"}})
	body, ct = multipartBody(t, map[string]string{"plan": string(plan)}, map[string][][2]string{"n1": {{"new.png", string(pngBytes(t, 6, 7))}}})
	if r := e.do("PUT", base+"/"+seg("第1話")+"/pages", body, http.Header{"Content-Type": {ct}, "If-Match": {etag}}, &ch); r.StatusCode != 200 {
		t.Fatalf("edit %d", r.StatusCode)
	}
	if len(ch.Pages) != 3 || ch.Pages[0].H != 3 || ch.Pages[1].W != 6 || ch.Pages[2].H != 9 {
		t.Fatalf("edited %+v", ch.Pages)
	}
	body, ct = multipartBody(t, map[string]string{"plan": string(plan)}, nil)
	if r := e.do("PUT", base+"/"+seg("第1話")+"/pages", body, http.Header{"Content-Type": {ct}, "If-Match": {etag}}, nil); r.StatusCode != 412 {
		t.Fatalf("stale edit %d", r.StatusCode)
	}
}

func TestProgressAndBooksAPI(t *testing.T) {
	e := newEnv(t)
	sid := "/api/series/" + seg("範例小說")
	var p library.Progress
	if r := e.json("PUT", sid+"/progress", map[string]any{"book": "第一卷", "unit": "第2章.md", "position": 0.5, "finished": true}, &p); r.StatusCode != 200 || p.Position != 0.5 {
		t.Fatalf("progress %d %+v", r.StatusCode, p)
	}
	var list []library.Summary
	e.do("GET", "/api/series?sort=read", nil, nil, &list)
	if list[0].ID != "範例小說" || list[0].Progress == nil || list[0].Progress.Finished != 1 {
		t.Fatalf("list %+v", list)
	}
	var ser library.Series
	if r := e.json("PUT", sid+"/finished", map[string]any{"book": "第一卷", "unit": "第1章.md", "finished": true}, &ser); r.StatusCode != 200 || !ser.Books[0].Units[0].Finished {
		t.Fatalf("finished %d", r.StatusCode)
	}
	if r := e.json("POST", sid+"/books", map[string]string{"name": "第三卷"}, &ser); r.StatusCode != 200 || len(ser.Books) != 3 {
		t.Fatalf("book %d", r.StatusCode)
	}
	if r := e.json("PUT", sid+"/order", map[string]any{"books": []string{"第三卷"}}, &ser); r.StatusCode != 200 || ser.Books[0].ID != "第三卷" {
		t.Fatalf("order %d %+v", r.StatusCode, ser.Books)
	}
	if r := e.json("PATCH", sid+"/books/"+seg("第一卷"), map[string]string{"name": "第1卷"}, &ser); r.StatusCode != 200 || ser.Progress.Book != "第1卷" {
		t.Fatalf("rename book %d", r.StatusCode)
	}
	if r := e.do("DELETE", sid+"/books/"+seg("第三卷"), nil, nil, &ser); r.StatusCode != 200 || len(ser.Books) != 2 {
		t.Fatalf("delete book %d", r.StatusCode)
	}
}

func TestConfigAPI(t *testing.T) {
	e := newEnv(t)
	var c configResponse
	e.do("GET", "/api/config", nil, nil, &c)
	if c.DataDir != e.data || c.Novel.FontSize != 18 {
		t.Fatalf("config %+v", c)
	}
	c.Novel.FontSize = 20
	if r := e.json("PUT", "/api/config", c, &c); r.StatusCode != 200 || c.Novel.FontSize != 20 {
		t.Fatalf("put %d", r.StatusCode)
	}
	if saved, err := config.Load(filepath.Join(e.data, "config.json")); err != nil || saved.Novel.FontSize != 20 {
		t.Fatalf("saved %+v %v", saved, err)
	}
	c.Novel.Theme = "neon"
	if r := e.json("PUT", "/api/config", c, nil); r.StatusCode != 400 {
		t.Fatalf("invalid %d", r.StatusCode)
	}
}

func TestEventsAPI(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	next := func() string {
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data: ") {
				return strings.TrimPrefix(sc.Text(), "data: ")
			}
		}
		t.Fatal("stream ended")
		return ""
	}
	if next() != "{}" {
		t.Fatal("no hello")
	}
	e.json("POST", "/api/series", map[string]any{"folder": "新", "type": "comic", "name": "新"}, nil)
	var ev library.Event
	json.Unmarshal([]byte(next()), &ev)
	if ev.ID != "新" || ev.Op != "create" {
		t.Fatalf("event %+v", ev)
	}
}
