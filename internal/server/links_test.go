package server

import (
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

func TestPastedLinks(t *testing.T) {
	updatePause = 0
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true), {ID: "nv", Type: "novel", Name: "小說站"}}
	if resp := e.json("PUT", "/api/sources", src, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	base := "/api/series/" + seg("範例小說")

	// The novel series follows an online novel too.
	if resp := e.json("POST", base+"/follows", remoteRef{Source: "gone", ID: "n1"}, nil); resp.StatusCode != 400 {
		t.Fatalf("follow from an unknown source: %d", resp.StatusCode)
	}
	var ls library.Series
	if resp := e.json("POST", base+"/follows", remoteRef{Source: "nv", ID: "n1"}, &ls); resp.StatusCode != 200 || ls.FollowOf("nv", "n1") == nil {
		t.Fatalf("follow: %d %+v", resp.StatusCode, ls.Follows)
	}
	if resp := e.json("POST", base+"/follows", remoteRef{Source: "nv", ID: "n1"}, nil); resp.StatusCode != 409 {
		t.Fatalf("follow twice: %d", resp.StatusCode)
	}
	// It is shown by the name it has at the source.
	var upds []updateInfo
	if e.json("GET", base+"/updates", nil, &upds); len(upds) != 1 || upds[0].Name != "小說" {
		t.Fatalf("updates: %+v", upds)
	}
	// The volumes there now are not new.
	var res struct {
		checkResult
	}
	if resp := e.json("POST", base+"/follows/nv/n1", nil, &res); resp.StatusCode != 200 || res.New != 0 {
		t.Fatalf("check: %d %+v", resp.StatusCode, res)
	}

	// A new book linked to one volume, named after it.
	ls = library.Series{}
	if resp := e.json("POST", base+"/books", map[string]any{"link": remoteRef{Source: "nv", ID: "n1", Book: "v2"}}, &ls); resp.StatusCode != 200 {
		t.Fatalf("linked book: %d", resp.StatusCode)
	}
	b := ls.FindBook("第二卷 (2)")
	if b == nil || b.Type != library.KindNovel || b.Origin == nil || b.Origin.Book != "v2" || len(b.Units) != 1 || b.Units[0].Mode != library.ModeOnline {
		t.Fatalf("linked book: %+v", ls.Books)
	}
	upds = nil
	if e.json("GET", base+"/updates", nil, &upds); len(upds) != 2 || upds[1].Name != "小說" || upds[1].BookName != "第二卷" {
		t.Fatalf("updates: %+v", upds)
	}
	if resp := e.json("POST", base+"/books", map[string]any{"link": remoteRef{Source: "nv", ID: "n1", Book: "v2"}}, nil); resp.StatusCode != 409 {
		t.Fatalf("link a volume twice: %d", resp.StatusCode)
	}
	if resp := e.json("POST", base+"/books", map[string]any{"link": remoteRef{Source: "nv", ID: "n1", Book: "v9"}}, nil); resp.StatusCode != 404 {
		t.Fatalf("link a missing volume: %d", resp.StatusCode)
	}

	// A comic book in the novel series, linked to an online comic.
	ls = library.Series{}
	if resp := e.json("POST", base+"/books", map[string]any{"name": "漫畫版", "link": remoteRef{Source: "home", ID: "7", Book: "-"}}, &ls); resp.StatusCode != 200 {
		t.Fatalf("linked comic: %d", resp.StatusCode)
	}
	b = ls.FindBook("漫畫版")
	if ls.Type != library.KindMixed || b == nil || b.Type != library.KindComic || b.Origin == nil || b.Origin.ID != "7" || len(b.Units) != 2 {
		t.Fatalf("linked comic: %q %+v", ls.Type, b)
	}
	// What the comic has now is not downloaded; a later chapter is.
	fakeChapters.Store(3)
	var check struct {
		checkResult
	}
	if resp := e.json("POST", base+"/books/"+seg("漫畫版")+"/update", nil, &check); resp.StatusCode != 200 || check.New != 1 || check.Job == nil {
		t.Fatalf("comic check: %d %+v", resp.StatusCode, check)
	}
	waitJob(t, e, check.Job.ID)

	// Another series cannot link it too.
	if resp := e.json("POST", "/api/series/"+seg("漫畫")+"/books", map[string]any{"link": remoteRef{Source: "home", ID: "7"}}, nil); resp.StatusCode != 409 {
		t.Fatalf("link elsewhere: %d", resp.StatusCode)
	}
}
