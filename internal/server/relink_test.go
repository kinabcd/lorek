package server

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/pkg/source"
)

func TestMatchChapters(t *testing.T) {
	local := []localUnit{
		{"-/第01卷.cbz", "第01卷"},
		{"-/第01话.cbz", "第01话"},
		{"-/第2話.cbz", "第2話"},
		{"-/番外 篇.cbz", "番外 篇"},
		{"-/第7话.cbz", "第7话"},
	}
	remote := []source.Unit{
		{ID: "a", Title: "第01話", Number: 1},
		{ID: "b", Title: "第02話", Number: 2},
		{ID: "c", Title: "番外篇", Number: -1},
		{ID: "d", Title: "第01话"},
		{ID: "e", Title: "第3话", Number: 3},
	}
	got := matchChapters(local, remote)
	want := map[string]string{
		"d": "-/第01话.cbz", // same title
		"b": "-/第2話.cbz",  // number 2 is used once on both sides
		"c": "-/番外 篇.cbz", // spaces do not count
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestRelink(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{
		suwa("home", "家裡", fake.URL, true),
		suwa("nas", "NAS", fake.URL, true),
	}
	e.json("PUT", "/api/sources", src, nil)
	var job Job
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11", "12"}}, &job)
	waitJob(t, e, job.ID)
	base := "/api/series/" + url.PathEscape(job.Local) + "/books/-"

	// The source goes away; the series switches to the other one, after
	// unlinking the book.
	e.json("PUT", "/api/sources", src[1:], nil)
	var res relinkResult
	if resp := e.json("POST", base+"/origin?dry=1", relinkRequest{Source: "nas", ID: "7"}, nil); resp.StatusCode != 409 {
		t.Fatalf("linked book: %d", resp.StatusCode)
	}
	if resp := e.json("DELETE", base+"/origin", nil, nil); resp.StatusCode != 200 {
		t.Fatalf("unlink: %d", resp.StatusCode)
	}
	if resp := e.json("POST", base+"/origin?dry=1", relinkRequest{Source: "nas", ID: "7"}, &res); resp.StatusCode != 200 || res.Matched != 2 || res.Series != nil {
		t.Fatalf("dry run: %d %+v", resp.StatusCode, res)
	}
	if ser, _ := e.lib.Series(job.Local); ser.Books[0].Origin != nil {
		t.Fatal("dry run changed the series")
	}
	if resp := e.json("POST", base+"/origin", relinkRequest{Source: "nas", ID: "7"}, &res); resp.StatusCode != 200 || res.Matched != 2 || res.Missing != 0 || len(res.Unmatched) != 0 {
		t.Fatalf("relink: %d %+v", resp.StatusCode, res)
	}
	if o := res.Series.Books[0].Origin; o.Source != "nas" || o.ID != "7" || o.Units["11"] == "" || o.Units["12"] == "" {
		t.Fatalf("origin %+v", o)
	}
	if res.Info == nil || res.Info.SourceName != "NAS" || res.Info.Checked.IsZero() {
		t.Fatalf("info %+v", res.Info)
	}

	// New chapters now come from the new source.
	fakeChapters.Store(3)
	var check struct {
		checkResult
	}
	if resp := e.json("POST", base+"/update", nil, &check); resp.StatusCode != 200 || check.New != 1 || check.Job.Source != "nas" {
		t.Fatalf("check: %d %+v", resp.StatusCode, check)
	}
	waitJob(t, e, check.Job.ID)

	// A plain comic can be linked too; one remote series has one local series.
	if resp := e.json("POST", "/api/series/"+url.PathEscape("漫畫")+"/books/-/origin?dry=1", relinkRequest{Source: "nas", ID: "7"}, nil); resp.StatusCode != 409 {
		t.Fatalf("taken: %d", resp.StatusCode)
	}
	if resp := e.json("POST", base+"/origin", relinkRequest{Source: "home", ID: "7"}, nil); resp.StatusCode != 400 {
		t.Fatalf("removed source: %d", resp.StatusCode)
	}
	if resp := e.json("POST", "/api/series/"+url.PathEscape("範例小說")+"/books/"+url.PathEscape("第一卷")+"/origin", relinkRequest{Source: "nas", ID: "7"}, nil); resp.StatusCode != 400 {
		t.Fatalf("novel: %d", resp.StatusCode)
	}
}

func TestBookSources(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{
		suwa("home", "家裡", fake.URL, true),
		suwa("nas", "NAS", fake.URL, true),
	}
	e.json("PUT", "/api/sources", src, nil)
	var job Job
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Folder: "勇者", Chapters: []string{"11"}}, &job)
	waitJob(t, e, job.ID)
	sid := url.PathEscape(job.Local)

	// Link a new book to the same work on the other source, then download
	// into it.
	e.json("PATCH", "/api/series/"+sid+"/books/-", map[string]string{"name": "本篇"}, nil)
	e.json("POST", "/api/series/"+sid+"/books", map[string]string{"name": "外傳"}, nil)
	if resp := e.json("POST", "/api/series/"+sid+"/books/"+url.PathEscape("外傳")+"/origin", relinkRequest{Source: "nas", ID: "7"}, nil); resp.StatusCode != 200 {
		t.Fatalf("link 外傳: %d", resp.StatusCode)
	}
	if resp := e.json("POST", "/api/remote/nas/series/7/download", downloadRequest{Chapters: []string{"12"}}, &job); resp.StatusCode != 202 {
		t.Fatalf("download into the linked book: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	ser, _ := e.lib.Series(job.Local)
	if _, _, ok := ser.OriginUnit("本篇", "11"); !ok {
		t.Fatal("chapter 1 not in 本篇")
	}
	if _, _, ok := ser.OriginUnit("外傳", "12"); !ok {
		t.Fatal("chapter 2 not in 外傳")
	}
	if b := ser.FindBook("外傳"); fileUnits(b) != 1 || b.Origin.Source != "nas" {
		t.Fatalf("外傳 %+v", b)
	}

	// Each online series shows its own book; more chapters go there too.
	var rs remoteSeriesResponse
	e.json("GET", "/api/remote/nas/series/7", nil, &rs)
	if rs.Local != job.Local || rs.LocalBook != "外傳" || rs.Chapters[1].Downloaded != "外傳/第2話.cbz" || rs.Chapters[0].Downloaded != "" {
		t.Fatalf("nas series %+v", rs)
	}
	e.json("POST", "/api/remote/nas/series/7/download", downloadRequest{Chapters: []string{"11"}}, &job)
	waitJob(t, e, job.ID)
	if ser, _ := e.lib.Series(job.Local); fileUnits(ser.FindBook("外傳")) != 2 || fileUnits(ser.FindBook("本篇")) != 1 {
		t.Fatalf("books after more downloads %+v", ser.Books)
	}

	var list []updateInfo
	e.json("GET", "/api/series/"+sid+"/updates", nil, &list)
	byBook := map[string]updateInfo{}
	for _, u := range list {
		byBook[u.Book] = u
	}
	// The follow of the series, and each book.
	if len(list) != 3 || byBook["本篇"].SourceName != "家裡" || byBook["外傳"].SourceName != "NAS" {
		t.Fatalf("updates %+v", list)
	}
	// A new chapter upstream goes into each book from its own source.
	fakeChapters.Store(3)
	for _, b := range []string{"本篇", "外傳"} {
		var res struct{ checkResult }
		if resp := e.json("POST", "/api/series/"+sid+"/books/"+url.PathEscape(b)+"/update", nil, &res); resp.StatusCode != 200 || res.New != 1 {
			t.Fatalf("check %s: %d %+v", b, resp.StatusCode, res)
		}
		waitJob(t, e, res.Job.ID)
	}
	ser, _ = e.lib.Series(job.Local)
	if _, _, ok := ser.OriginUnit("本篇", "13"); !ok {
		t.Fatal("chapter 3 not in 本篇")
	}
	if _, _, ok := ser.OriginUnit("外傳", "13"); !ok {
		t.Fatal("chapter 3 not in 外傳")
	}

	// Unlinking keeps the chapters.
	var after struct {
		Books []struct {
			ID     string    `json:"id"`
			Units  []any     `json:"units"`
			Origin *struct{} `json:"origin"`
		} `json:"books"`
	}
	if resp := e.json("DELETE", "/api/series/"+sid+"/books/"+url.PathEscape("外傳")+"/origin", nil, &after); resp.StatusCode != 200 || after.Books[0].ID != "外傳" || after.Books[0].Origin != nil || len(after.Books[0].Units) != 3 {
		t.Fatalf("unlink: %d %+v", resp.StatusCode, after)
	}
}

func TestAddRemote(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	e.json("PUT", "/api/sources", []config.Source{suwa("home", "家裡", fake.URL, true)}, nil)
	// A comic of one book is added as any other: following it, with its
	// book, "-", right away when asked.
	var ser library.Series
	if resp := e.json("POST", "/api/remote/home/series/7/add", addRequest{Folder: "勇者"}, &ser); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if len(ser.Books) != 0 || ser.FollowOf("home", "7") == nil {
		t.Fatalf("added %+v", ser)
	}
	if resp := e.json("DELETE", "/api/series/"+url.PathEscape(ser.ID), nil, nil); resp.StatusCode != 204 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	ser = library.Series{}
	if resp := e.json("POST", "/api/remote/home/series/7/add", addRequest{Folder: "勇者", Books: true}, &ser); resp.StatusCode != 201 {
		t.Fatalf("add with its book: %d", resp.StatusCode)
	}
	if len(ser.Books) != 1 || ser.Books[0].ID != "-" || fileUnits(&ser.Books[0]) != 0 || len(ser.Books[0].Units) != 2 || ser.Books[0].Origin == nil || ser.Books[0].Origin.ID != "7" {
		t.Fatalf("added %+v", ser.Books)
	}
	if resp := e.json("POST", "/api/remote/home/series/7/add", addRequest{Folder: "勇者2"}, nil); resp.StatusCode != 409 {
		t.Fatalf("add twice: %d", resp.StatusCode)
	}
	// Chapters already upstream are known: a check finds nothing new until
	// another one appears.
	var res struct{ checkResult }
	e.json("POST", "/api/series/"+url.PathEscape(ser.ID)+"/books/-/update", nil, &res)
	if res.New != 0 {
		t.Fatalf("new right after adding: %+v", res)
	}
	var rs remoteSeriesResponse
	e.json("GET", "/api/remote/home/series/7", nil, &rs)
	if rs.Local != ser.ID {
		t.Fatalf("remote series %+v", rs)
	}
}
