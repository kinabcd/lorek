package server

import (
	"slices"
	"testing"

	"github.com/kinabcd/lorek/internal/library"
)

func TestMergeAPI(t *testing.T) {
	e := newEnv(t)
	// Reading puts both series in the history, 漫畫 last.
	if resp := e.json("PUT", "/api/series/"+seg("範例小說")+"/progress", library.ProgressUpdate{Book: "第一卷", Unit: "第2章.md", Position: 0.5}, nil); resp.StatusCode != 200 {
		t.Fatalf("progress: %d", resp.StatusCode)
	}
	if resp := e.json("PUT", "/api/series/"+seg("漫畫")+"/progress", library.ProgressUpdate{Book: "-", Unit: "第1話", Page: 1}, nil); resp.StatusCode != 200 {
		t.Fatalf("progress: %d", resp.StatusCode)
	}

	base := "/api/series/" + seg("範例小說") + "/merge"
	if resp := e.json("POST", base, mergeRequest{From: []string{"範例小說"}, Dry: true}, nil); resp.StatusCode != 400 {
		t.Fatalf("merge into itself: %d", resp.StatusCode)
	}
	var plan library.MergePlan
	if resp := e.json("POST", base, mergeRequest{From: []string{"漫畫"}, Dry: true}, &plan); resp.StatusCode != 200 || len(plan.Books) != 3 || plan.Books[2].To != "漫畫" || plan.Books[2].Type != library.KindComic {
		t.Fatalf("plan: %d %+v", resp.StatusCode, plan)
	}
	if _, err := e.lib.Series("漫畫"); err != nil {
		t.Fatal("a dry run merged")
	}

	var res mergeResponse
	if resp := e.json("POST", base, mergeRequest{From: []string{"漫畫"}}, &res); resp.StatusCode != 200 {
		t.Fatalf("merge: %d", resp.StatusCode)
	}
	ls := res.Series
	if ls.Type != library.KindMixed || ls.BookType("漫畫") != library.KindComic {
		t.Fatalf("merged: %+v", ls)
	}
	if resp := e.do("GET", "/api/comic/"+seg("範例小說", "漫畫", "第1話"), nil, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("chapter: %d", resp.StatusCode)
	}
	if resp := e.do("GET", "/api/comic/"+seg("範例小說", "漫畫", "第1話", "0"), nil, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("page: %d", resp.StatusCode)
	}
	if resp := e.do("GET", "/api/novel/"+seg("範例小說", "漫畫", "第1話"), nil, nil, nil); resp.StatusCode != 400 {
		t.Fatalf("chapter as article: %d", resp.StatusCode)
	}
	if resp := e.do("GET", "/api/novel/"+seg("範例小說", "第一卷", "第1章.md"), nil, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("article: %d", resp.StatusCode)
	}

	// A mixed series is listed as a novel and as a comic.
	for _, typ := range []string{"novel", "comic"} {
		var list []library.Summary
		e.json("GET", "/api/series?type="+typ, nil, &list)
		if !slices.ContainsFunc(list, func(s library.Summary) bool { return s.ID == "範例小說" }) {
			t.Fatalf("type=%s: %+v", typ, list)
		}
	}

	// The history has the newest entry of the two, in the merged series.
	var hist []historyItem
	e.json("GET", "/api/history", nil, &hist)
	if len(hist) != 1 || hist[0].Series != "範例小說" || hist[0].Book != "漫畫" || hist[0].Unit != "第1話" || hist[0].Type != "comic" {
		t.Fatalf("history: %+v", hist)
	}

	// Books are added with a type.
	var after library.Series
	if resp := e.json("POST", "/api/series/"+seg("範例小說")+"/books", map[string]string{"name": "番外", "type": "comic"}, &after); resp.StatusCode != 201 && resp.StatusCode != 200 {
		t.Fatalf("create book: %d", resp.StatusCode)
	}
	if after.BookType("番外") != library.KindComic {
		t.Fatalf("new book: %+v", after.Books)
	}
	if resp := e.json("POST", "/api/series/"+seg("範例小說")+"/books", map[string]string{"name": "無類型"}, nil); resp.StatusCode != 400 {
		t.Fatalf("book without a type in a mixed series: %d", resp.StatusCode)
	}
}
