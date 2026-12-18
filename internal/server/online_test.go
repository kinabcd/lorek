package server

import (
	"net/url"
	"slices"
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

func TestOnlineChapters(t *testing.T) {
	updatePause = 0
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true)}
	if resp := e.json("PUT", "/api/sources", src, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	base := "/api/series/" + url.PathEscape(job.Local)
	online := func() onlineBook {
		t.Helper()
		var list []onlineBook
		if resp := e.json("GET", base+"/online", nil, &list); resp.StatusCode != 200 || len(list) != 1 {
			t.Fatalf("online: %d %+v", resp.StatusCode, list)
		}
		return list[0]
	}

	// The chapter list is kept, and lists what is downloaded.
	if st := e.s.readState("home", "7"); len(st.Catalog) != 1 || len(st.Catalog[0].Units) != 2 {
		t.Fatalf("catalog %+v", st.Catalog)
	}
	ob := online()
	if ob.Book != "-" || len(ob.Chapters) != 2 || ob.Chapters[0].Local == "" || ob.Chapters[1].Local != "" || ob.Chapters[1].Hidden {
		t.Fatalf("online %+v", ob)
	}

	// Hiding chapter 2, and chapter 4 before it appears.
	var ser library.Series
	if resp := e.json("PUT", base+"/books/-/hidden", map[string]any{"chapters": []string{"12", "14"}, "hidden": true}, &ser); resp.StatusCode != 200 {
		t.Fatalf("hide: %d", resp.StatusCode)
	}
	if o := ser.Books[0].Origin; !slices.Equal(o.Hidden, []string{"12", "14"}) {
		t.Fatalf("hidden %+v", o.Hidden)
	}
	if ob := online(); !ob.Chapters[1].Hidden {
		t.Fatalf("online after hiding %+v", ob)
	}
	var rs remoteSeriesResponse
	e.json("GET", "/api/remote/home/series/7", nil, &rs)
	if c := rs.Chapters[1]; !c.Hidden || c.LocalBook != "-" {
		t.Fatalf("remote chapter %+v", c)
	}

	// Automatic updates skip hidden chapters.
	fakeChapters.Store(4)
	var res struct {
		checkResult
	}
	if resp := e.json("POST", base+"/books/-/update", nil, &res); resp.StatusCode != 200 || res.New != 1 {
		t.Fatalf("check: %d %+v", resp.StatusCode, res)
	}
	waitJob(t, e, res.Job.ID)
	if ob := online(); len(ob.Chapters) != 4 || ob.Chapters[2].Local == "" || ob.Chapters[3].Local != "" {
		t.Fatalf("online after update %+v", ob)
	}

	// So does "download all"; picking a hidden chapter downloads it and
	// shows it again.
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{All: true}, nil); resp.StatusCode != 400 {
		t.Fatalf("download all: %d", resp.StatusCode)
	}
	job = Job{}
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"12"}}, &job)
	waitJob(t, e, job.ID)
	ls, _ := e.lib.Series(job.Local)
	uid, ok := ls.OriginUnit("-", "12")
	if !ok || !slices.Equal(ls.Books[0].Origin.Hidden, []string{"14"}) {
		t.Fatalf("after download %v %+v", ok, ls.Books[0].Origin)
	}

	// Deleting a unit with hide hides its chapter.
	if resp := e.json("DELETE", "/api/comic/"+seg(job.Local, "-", uid)+"?hide=1", nil, &ser); resp.StatusCode != 200 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if o := ser.Books[0].Origin; !slices.Equal(o.Hidden, []string{"14", "12"}) {
		t.Fatalf("hidden after delete %+v", o.Hidden)
	}

	// Showing them again.
	ser = library.Series{}
	e.json("PUT", base+"/books/-/hidden", map[string]any{"chapters": []string{"12", "14"}, "hidden": false}, &ser)
	if o := ser.Books[0].Origin; o.Hidden != nil {
		t.Fatalf("hidden after showing %+v", o.Hidden)
	}
}

func TestAddAutoUpdate(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := suwa("home", "家裡", fake.URL, true)
	src.NoAutoUpdate = true
	if resp := e.json("PUT", "/api/sources", []config.Source{src}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	var rs remoteSeriesResponse
	e.json("GET", "/api/remote/home/series/7", nil, &rs)
	if rs.Source.AutoUpdate {
		t.Fatalf("source default %+v", rs.Source)
	}

	// The source default applies when nothing is asked.
	var ls library.Series
	if resp := e.json("POST", "/api/remote/home/series/7/add", addRequest{Folder: "勇者"}, &ls); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if o := ls.Books[0].Origin; o == nil || !o.NoAutoUpdate {
		t.Fatalf("added with the source default: %+v", o)
	}
	if resp := e.json("DELETE", "/api/series/"+url.PathEscape(ls.ID), nil, nil); resp.StatusCode != 204 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}

	// Asking overrides it.
	on := true
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}, Folder: "勇者2", Auto: &on}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	got, _ := e.lib.Series(job.Local)
	if o := got.Books[0].Origin; o == nil || o.NoAutoUpdate {
		t.Fatalf("added with auto asked: %+v", o)
	}
}
