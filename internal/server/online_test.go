package server

import (
	"net/url"
	"slices"
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
)

// fileUnits counts the units of b that are files, not online units.
func fileUnits(b *library.Book) int {
	n := 0
	for _, u := range b.Units {
		if u.Mode != library.ModeOnline {
			n++
		}
	}
	return n
}

func unitList(ls *library.Series) []string {
	var out []string
	for _, u := range ls.Books[0].Units {
		out = append(out, u.ID)
	}
	return out
}

func TestOnlineUnitsAPI(t *testing.T) {
	updatePause = 0
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true)}
	if resp := e.json("PUT", "/api/sources", src, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}

	// Read online before it is on the bookshelf.
	var rs remoteSeriesResponse
	e.json("GET", "/api/remote/home/series/7", nil, &rs)
	if resp := e.json("PUT", "/api/remote/home/series/7/progress", library.ProgressUpdate{Unit: "12", Page: 1, Finished: true}, nil); resp.StatusCode != 200 {
		t.Fatalf("remote progress: %d", resp.StatusCode)
	}

	// Putting it on the bookshelf moves that progress in.
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	sid := job.Local
	base := "/api/series/" + url.PathEscape(sid)
	ls, _ := e.lib.Series(sid)
	if got := unitList(ls); len(got) != 2 || got[1] != "~12" || ls.Books[0].Units[1].Mode != library.ModeOnline {
		t.Fatalf("units %v", got)
	}
	if p := ls.Progress; p == nil || p.Unit != "~12" || p.Page != 1 || !slices.Contains(p.Finished["-"], "~12") {
		t.Fatalf("progress moved in: %+v", p)
	}
	if st := e.s.readState("home", "7"); st.Unit != "" || len(st.Finished) != 0 {
		t.Fatalf("online state after moving in: %+v", st)
	}

	// The online reader sees and writes the bookshelf progress.
	rs = remoteSeriesResponse{}
	e.json("GET", "/api/remote/home/series/7", nil, &rs)
	if rs.Progress == nil || rs.Progress.Unit != "12" || !rs.Chapters[1].Finished || rs.Chapters[0].Finished {
		t.Fatalf("remote view %+v %+v", rs.Progress, rs.Chapters)
	}
	e.json("PUT", "/api/remote/home/series/7/progress", library.ProgressUpdate{Unit: "11", Page: 0, Finished: true}, nil)
	ls, _ = e.lib.Series(sid)
	if p := ls.Progress; p.Unit != ls.Books[0].Units[0].ID || !ls.Books[0].Units[0].Finished {
		t.Fatalf("progress written online: %+v", p)
	}

	// An online unit is read from the bookshelf.
	var ch chapterResponse
	if resp := e.json("GET", "/api/comic/"+seg(sid, "-", "~12"), nil, &ch); resp.StatusCode != 200 || len(ch.Pages) != 2 || ch.Mode != library.ModeOnline || ch.Prev == nil || ch.Prev.Unit != ls.Books[0].Units[0].ID {
		t.Fatalf("online chapter: %d %+v", resp.StatusCode, ch)
	}
	if resp := e.do("GET", "/api/comic/"+seg(sid, "-", "~12", "0"), nil, nil, nil); resp.StatusCode != 200 {
		t.Fatalf("online page: %d", resp.StatusCode)
	}
	if resp := e.json("GET", "/api/comic/"+seg(sid, "-", "~99"), nil, nil); resp.StatusCode != 404 {
		t.Fatalf("unknown online chapter: %d", resp.StatusCode)
	}

	// Hiding, and new chapters: hidden ones are skipped by the update.
	var ser library.Series
	if resp := e.json("PUT", base+"/books/-/hidden", map[string]any{"chapters": []string{"12", "14"}, "hidden": true}, &ser); resp.StatusCode != 200 {
		t.Fatalf("hide: %d", resp.StatusCode)
	}
	if got := unitList(&ser); len(got) != 1 {
		t.Fatalf("units after hiding %v", got)
	}
	fakeChapters.Store(4)
	var res struct{ checkResult }
	if resp := e.json("POST", base+"/books/-/update", nil, &res); resp.StatusCode != 200 || res.New != 1 {
		t.Fatalf("check: %d %+v", resp.StatusCode, res)
	}
	waitJob(t, e, res.Job.ID)
	ls, _ = e.lib.Series(sid)
	if o := ls.Books[0].Origin; len(o.Chapters) != 4 {
		t.Fatalf("chapter list after check %+v", o.Chapters)
	}
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{All: true}, nil); resp.StatusCode != 400 {
		t.Fatalf("download all: %d", resp.StatusCode)
	}

	// Picking a hidden chapter downloads it; it keeps being read.
	job = Job{}
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"12"}}, &job)
	waitJob(t, e, job.ID)
	ls, _ = e.lib.Series(sid)
	_, uid, ok := ls.OriginUnit("-", "12")
	if !ok || !slices.Equal(ls.Books[0].Origin.Hidden, []string{"14"}) || !slices.Contains(ls.Progress.Finished["-"], uid) {
		t.Fatalf("after download %v %+v %+v", ok, ls.Books[0].Origin.Hidden, ls.Progress)
	}

	// Deleting a unit with hide hides its chapter.
	if resp := e.json("DELETE", "/api/comic/"+seg(sid, "-", uid)+"?hide=1", nil, &ser); resp.StatusCode != 200 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if o := ser.Books[0].Origin; !slices.Equal(o.Hidden, []string{"14", "12"}) {
		t.Fatalf("hidden after delete %+v", o.Hidden)
	}

	// The history has the bookshelf series.
	var hist []historyItem
	e.json("GET", "/api/history", nil, &hist)
	if len(hist) != 1 || hist[0].Series != sid {
		t.Fatalf("history %+v", hist)
	}

	// Deleting the series moves the progress back online.
	if resp := e.json("DELETE", base, nil, nil); resp.StatusCode != 204 {
		t.Fatalf("delete series: %d", resp.StatusCode)
	}
	st := e.s.readState("home", "7")
	if st.Unit != "11" || !slices.Contains(st.Finished["-"], "11") {
		t.Fatalf("online state after delete: %+v", st)
	}
	hist = nil
	e.json("GET", "/api/history", nil, &hist)
	if len(hist) != 1 || hist[0].Series != "" || hist[0].Remote != "7" || hist[0].Unit != "11" {
		t.Fatalf("history after delete %+v", hist)
	}
	if resp := e.json("DELETE", "/api/history", nil, nil); resp.StatusCode != 204 {
		t.Fatalf("clear history: %d", resp.StatusCode)
	}
	hist = nil
	e.json("GET", "/api/history", nil, &hist)
	if len(hist) != 0 {
		t.Fatalf("history after clearing %+v", hist)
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
	if rs.Source.Update != library.UpdateOff {
		t.Fatalf("source default %+v", rs.Source)
	}

	// The source default applies when nothing is asked.
	var ls library.Series
	if resp := e.json("POST", "/api/remote/home/series/7/add", addRequest{Folder: "勇者"}, &ls); resp.StatusCode != 201 {
		t.Fatalf("add: %d", resp.StatusCode)
	}
	if f := ls.FollowOf("home", "7"); len(ls.Books) != 0 || f == nil || !f.NoAutoUpdate {
		t.Fatalf("added with the source default: %+v", ls)
	}
	if resp := e.json("DELETE", "/api/series/"+url.PathEscape(ls.ID), nil, nil); resp.StatusCode != 204 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}

	// Asking overrides it.
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}, Folder: "勇者2", Update: library.UpdateDownload}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	got, _ := e.lib.Series(job.Local)
	if o := got.Books[0].Origin; o == nil || o.NoAutoUpdate {
		t.Fatalf("added with auto asked: %+v", o)
	}
}

// An online unit moved to a book that is not linked is read there, counts as
// not downloaded for the online series, and is downloaded there.
func TestMovedOnlineUnit(t *testing.T) {
	updatePause = 0
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	if resp := e.json("PUT", "/api/sources", []config.Source{suwa("home", "家裡", fake.URL, true)}, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	sid := job.Local
	if _, err := e.lib.CreateBook(sid, "特別", library.KindComic); err != nil {
		t.Fatal(err)
	}
	e.json("PUT", "/api/remote/home/series/7/progress", library.ProgressUpdate{Unit: "12", Page: 1, Finished: true}, nil)
	var moved unitResponse
	if resp := e.json("PATCH", "/api/comic/"+seg(sid, "-", "~12"), moveRequest{Book: "特別"}, &moved); resp.StatusCode != 200 || moved.Unit != "~12" {
		t.Fatalf("move: %d %+v", resp.StatusCode, moved)
	}
	var ch chapterResponse
	if resp := e.json("GET", "/api/comic/"+seg(sid, "特別", "~12"), nil, &ch); resp.StatusCode != 200 || len(ch.Pages) != 2 || ch.Mode != library.ModeOnline {
		t.Fatalf("read: %d %+v", resp.StatusCode, ch)
	}
	var rs remoteSeriesResponse
	e.json("GET", "/api/remote/home/series/7", nil, &rs)
	if c := rs.Chapters[1]; c.Downloaded != "" || !c.Finished || rs.Progress.Unit != "12" {
		t.Fatalf("remote view %+v %+v", c, rs.Progress)
	}
	history := func() historyItem {
		t.Helper()
		var hist []historyItem
		e.json("GET", "/api/history", nil, &hist)
		if len(hist) != 1 {
			t.Fatalf("history %+v", hist)
		}
		return hist[0]
	}
	if h := history(); h.Book != "特別" || h.Unit != "~12" || h.BookTitle != "特別" {
		t.Fatalf("history after the move %+v", h)
	}

	job = Job{}
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{All: true}, &job); resp.StatusCode != 202 {
		t.Fatalf("download all: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	ls, _ := e.lib.Series(sid)
	book, uid, ok := ls.OriginUnit("-", "12")
	if b := ls.FindBook("特別"); !ok || book != "特別" || len(b.Units) != 1 || b.Units[0].ID != uid || !b.Units[0].Finished {
		t.Fatalf("downloaded into %q %q: %+v", book, uid, b)
	}
	if h := history(); h.Book != "特別" || h.Unit != uid {
		t.Fatalf("history after the download %+v", h)
	}
}
