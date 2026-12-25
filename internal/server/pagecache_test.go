package server

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

func TestReadThenDownloadComic(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	e.json("PUT", "/api/sources", []config.Source{suwa("home", "家裡", fake.URL, true)}, nil)
	base := "/api/remote/home/series/7/chapter/"
	page := func(path string) []byte {
		t.Helper()
		resp := e.do("GET", base+path, nil, nil, nil)
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
			t.Fatalf("page %s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		return b
	}

	// Pages read online are kept, and served again from there.
	e.json("GET", base+"11", nil, nil)
	first := page("11/0")
	page("11/1")
	if again := page("11/0"); !bytes.Equal(again, first) || hits("1/0") != 1 {
		t.Fatalf("page read again: %d fetches", hits("1/0"))
	}

	// Downloading the chapter fetches none of them again.
	var job Job
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Folder: "勇者", Chapters: []string{"11"}}, &job)
	waitJob(t, e, job.ID)
	if hits("1/0") != 1 || hits("1/1") != 1 {
		t.Fatalf("fetches after download: %d %d", hits("1/0"), hits("1/1"))
	}
	var chapter struct {
		Pages []library.Page `json:"pages"`
	}
	e.json("GET", "/api/comic/"+seg(job.Local, "-", "第1話.cbz"), nil, &chapter)
	if len(chapter.Pages) != 2 || chapter.Pages[1].Name != "002.png" {
		t.Fatalf("downloaded pages %+v", chapter.Pages)
	}
	if _, err := os.Stat(filepath.Join(e.data, "cache", "online", "home", "7", "11")); !os.IsNotExist(err) {
		t.Fatalf("pages left after downloading: %v", err)
	}

	// With no room for it, nothing is kept but for a moment (imageLease), for
	// a page asked for again right away.
	e.s.cfgMu.Lock()
	e.s.cfg.OnlineCacheMB = 0
	e.s.cfgMu.Unlock()
	e.json("GET", base+"12", nil, nil)
	page("12/0")
	page("12/0")
	if hits("2/0") != 1 {
		t.Fatalf("fetches without cache: %d", hits("2/0"))
	}
	if _, err := os.Stat(filepath.Join(e.data, "cache", "online", "home", "7", "12")); !os.IsNotExist(err) {
		t.Fatalf("kept without cache: %v", err)
	}
}

func TestReadThenDownloadNovel(t *testing.T) {
	e := newEnv(t)
	log := t.TempDir()
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "nv", Type: "novel", Name: "小說站", Settings: map[string]string{"flaky": log}}}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	base := "/api/remote/nv/series/n1"
	for _, ref := range []string{"img/a.png", "img/b.png", "img/a.png"} {
		resp := e.do("GET", base+"/asset/v1/101/"+ref, nil, nil, nil)
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || len(b) == 0 {
			t.Fatalf("asset %s: %d %q", ref, resp.StatusCode, b)
		}
	}
	var dl downloadResponse
	e.json("POST", base+"/add", addRequest{Folder: "線上小說"}, nil)
	if resp := e.json("POST", base+"/download", downloadRequest{Chapters: []string{"101"}}, &dl); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, dl.ID)
	data, _ := os.ReadFile(filepath.Join(log, "hits"))
	count := map[string]int{}
	for _, l := range strings.Fields(string(data)) {
		count[l]++
	}
	// Only those not read are fetched by the download.
	if count["img/a.png"] != 1 || count["img/b.png"] != 1 || count["img/c.png"] != 1 {
		t.Fatalf("fetches %v", count)
	}
	a, err := e.lib.Article(dl.Local, "第一卷", "第1章.md")
	if err != nil || strings.Count(a.Markdown, "](images/") != 3 {
		t.Fatalf("article %v %q", err, a.Markdown)
	}
}
