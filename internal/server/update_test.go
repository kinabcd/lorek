package server

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kinabcd/lorek/internal/config"
)

func TestAutoUpdate(t *testing.T) {
	updatePause = 0
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true)}
	if resp := e.json("PUT", "/api/sources", src, nil); resp.StatusCode != 200 {
		t.Fatalf("sources: %d", resp.StatusCode)
	}

	// Download only chapter 1; chapter 2 exists already, so it is not new.
	var job Job
	if resp := e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11"}}, &job); resp.StatusCode != 202 {
		t.Fatalf("download: %d", resp.StatusCode)
	}
	waitJob(t, e, job.ID)
	local := "/api/series/" + url.PathEscape(job.Local) + "/books/-/update"
	getInfo := func() updateInfo {
		var list []updateInfo
		e.json("GET", "/api/series/"+url.PathEscape(job.Local)+"/updates", nil, &list)
		// The follow of the series, then its book.
		if len(list) != 2 || list[1].Book != "-" {
			t.Fatalf("updates %+v", list)
		}
		return list[1]
	}

	info := getInfo()
	if !info.Auto || info.Hours != 6 || info.Checked.IsZero() || info.SourceName != "家裡" || info.Next.IsZero() {
		t.Fatalf("info %+v", info)
	}
	type checked struct {
		checkResult
		Info updateInfo `json:"info"`
	}
	var res checked
	if resp := e.json("POST", local, nil, &res); resp.StatusCode != 200 || res.New != 0 || res.Job != nil {
		t.Fatalf("check without new chapters: %d %+v", resp.StatusCode, res)
	}

	// Chapter 3 appears upstream and is downloaded.
	fakeChapters.Store(3)
	res = checked{}
	if resp := e.json("POST", local, nil, &res); resp.StatusCode != 200 || res.New != 1 || res.Job == nil || !res.Job.Auto {
		t.Fatalf("check with a new chapter: %d %+v", resp.StatusCode, res)
	}
	waitJob(t, e, res.Job.ID)
	ser, _ := e.lib.Series(job.Local)
	if _, ok := ser.OriginUnit("-", "13"); !ok {
		t.Fatalf("chapter 3 not downloaded: %+v", ser.Books[0].Origin)
	}
	if _, ok := ser.OriginUnit("-", "12"); ok {
		t.Fatal("chapter 2 was downloaded")
	}
	res = checked{}
	e.json("POST", local, nil, &res)
	if res.New != 0 {
		t.Fatalf("checked again: %+v", res)
	}

	// The scheduled check skips series that are not due or turned off.
	fakeChapters.Store(4)
	e.s.checkDue(context.Background(), false)
	if ser, _ := e.lib.Series(job.Local); ser.Books[0].Origin.Units["14"] != "" {
		t.Fatal("checked before it was due")
	}
	info = updateInfo{}
	e.json("PUT", local, map[string]bool{"auto": false}, &info)
	if info.Auto || !info.Next.IsZero() {
		t.Fatalf("turned off: %+v", info)
	}
	e.s.checkDue(context.Background(), true)
	if st := e.s.readState("home", "7"); len(st.Known) != 3 {
		t.Fatalf("checked while off: %v", st.Known)
	}
	e.json("PUT", local, map[string]bool{"auto": true}, &info)
	e.s.checkDue(context.Background(), true)
	if st := e.s.readState("home", "7"); len(st.Known) != 4 {
		t.Fatalf("known after forced check: %v", st.Known)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		ser, _ := e.lib.Series(job.Local)
		if _, ok := ser.OriginUnit("-", "14"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("chapter 4 not downloaded")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// A failing source is recorded and does not move the starting point.
	fake.Close()
	if resp := e.json("POST", local, nil, nil); resp.StatusCode != 502 {
		t.Fatalf("check with the source down: %d", resp.StatusCode)
	}
	info = getInfo()
	if info.Error == "" || !info.Tried.After(info.Checked) {
		t.Fatalf("info after failure %+v", info)
	}
	if st := e.s.readState("home", "7"); len(st.Known) != 4 {
		t.Fatalf("known after failure: %v", st.Known)
	}

	// Books without an origin have no update.
	var none []updateInfo
	e.json("GET", "/api/series/"+url.PathEscape("漫畫")+"/updates", nil, &none)
	if len(none) != 0 {
		t.Fatalf("plain series: %+v", none)
	}
	if resp := e.json("POST", "/api/series/"+url.PathEscape("漫畫")+"/books/-/update", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("plain book: %d", resp.StatusCode)
	}
}

// jobState polls the downloads until job id satisfies ok.
func jobState(t *testing.T, e *env, id string, ok func(Job) bool) Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last Job
	for time.Now().Before(deadline) {
		var jobs []Job
		e.json("GET", "/api/downloads", nil, &jobs)
		for _, j := range jobs {
			if j.ID == id {
				last = j
				if ok(j) {
					return j
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job never got there: %+v", last)
	return last
}

func TestDownloadRetry(t *testing.T) {
	oldBase, oldWait := retryBase, pageRetryWait
	t.Cleanup(func() { retryBase, pageRetryWait = oldBase, oldWait })
	retryBase, pageRetryWait = 100*time.Millisecond, time.Millisecond
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true)}
	e.json("PUT", "/api/sources", src, nil)

	// The second page of chapter 2 fails: the job waits with only that
	// chapter, keeping its first page, then retries from the second page.
	fakeBroken.Store(2)
	fakeBrokenPage.Store(1)
	var job Job
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11", "12"}}, &job)
	j := jobState(t, e, job.ID, func(j Job) bool { return j.State == "waiting" })
	if j.Done != 1 || j.Failed != 1 || j.RetryAt.IsZero() || j.Attempts != 1 || j.Error == "" {
		t.Fatalf("waiting job %+v", j)
	}
	if !holding(e, job.ID) {
		t.Fatal("the source of a waiting job is not held open")
	}
	partial := filepath.Join(e.data, "cache", "online", "home", "7", "12")
	if _, err := os.Stat(filepath.Join(partial, "001.png")); err != nil {
		t.Fatalf("first page not kept: %v", err)
	}
	jobState(t, e, job.ID, func(j Job) bool { return j.Attempts >= 2 })
	fakeBroken.Store(0)
	j = jobState(t, e, job.ID, func(j Job) bool { return j.State == "done" })
	if j.Done != 2 || j.Failed != 0 || j.Error != "" {
		t.Fatalf("done job %+v", j)
	}
	if holding(e, job.ID) {
		t.Fatal("the source of a finished job is still held")
	}
	ser, _ := e.lib.Series(job.Local)
	if _, ok := ser.OriginUnit("-", "12"); !ok {
		t.Fatal("chapter 2 not downloaded after retry")
	}
	if n := hits("2/0"); n != 1 {
		t.Fatalf("first page fetched %d times", n)
	}
	if n := hits("2/1"); n < 3*2+1 {
		t.Fatalf("second page fetched %d times", n)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("pages left after packing: %v", err)
	}
	if got := retryDelay(1); got != retryBase {
		t.Fatalf("first delay %v", got)
	}
	if got := retryDelay(30); got != retryMax {
		t.Fatalf("delay is not capped: %v", got)
	}

	// A waiting job can be retried at once, or cancelled.
	retryBase = time.Hour
	fakeChapters.Store(3)
	fakeBroken.Store(3)
	fakeBrokenPage.Store(-1)
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"13"}}, &job)
	jobState(t, e, job.ID, func(j Job) bool { return j.State == "waiting" })
	if resp := e.json("POST", "/api/downloads/"+job.ID+"/retry", nil, nil); resp.StatusCode != 204 {
		t.Fatalf("retry now: %d", resp.StatusCode)
	}
	jobState(t, e, job.ID, func(j Job) bool { return j.State == "waiting" && j.Attempts == 2 })
	if resp := e.json("DELETE", "/api/downloads/"+job.ID, nil, nil); resp.StatusCode != 204 {
		t.Fatalf("cancel: %d", resp.StatusCode)
	}
	jobState(t, e, job.ID, func(j Job) bool { return j.State == "cancelled" && j.RetryAt.IsZero() })
	if holding(e, job.ID) {
		t.Fatal("the source of a cancelled job is still held")
	}
	if _, err := os.Stat(filepath.Join(e.data, "cache", "online", "home", "7", "13")); !os.IsNotExist(err) {
		t.Fatalf("pages left after cancelling: %v", err)
	}
	if resp := e.json("POST", "/api/downloads/"+job.ID+"/retry", nil, nil); resp.StatusCode != 409 {
		t.Fatalf("retry cancelled: %d", resp.StatusCode)
	}
}

// holding reports whether job id holds its source open.
func holding(e *env, id string) bool {
	e.s.dl.mu.Lock()
	defer e.s.dl.mu.Unlock()
	for _, j := range e.s.dl.jobs {
		if j.ID == id {
			return j.unhold != nil
		}
	}
	return false
}

func hits(key string) int {
	c, ok := fakeHits.Load(key)
	if !ok {
		return 0
	}
	return int(c.(*atomic.Int32).Load())
}

func TestCleanTmp(t *testing.T) {
	e := newEnv(t)
	root := e.s.cacheRoot()
	old := time.Now().Add(-partialTTL - time.Hour)
	mk := func(rel string, size int, at time.Time) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, size), 0o644)
		os.Chtimes(p, at, at)
		os.Chtimes(filepath.Dir(p), at, at)
		return p
	}
	gone := func(p string) bool {
		_, err := os.Stat(p)
		return os.IsNotExist(err)
	}
	stale := mk("online/home/7/1/001.png", 1, old)
	fresh := mk("online/home/7/2/001.png", 1, time.Now())
	cbz := mk("chapter-1.cbz", 1, old)
	e.s.cleanCache()
	if !gone(filepath.Dir(stale)) {
		t.Fatal("stale pages kept")
	}
	if gone(fresh) {
		t.Fatal("recent pages removed")
	}
	if !gone(cbz) {
		t.Fatal("old temporary cbz kept")
	}

	// Over the limit, the least recently used go first.
	limit := func(mb int) {
		e.s.cfgMu.Lock()
		e.s.cfg.OnlineCacheMB = mb
		e.s.cfgMu.Unlock()
	}
	limit(1)
	a := mk("online/home/7/a/001.png", 400<<10, time.Now().Add(-3*time.Hour))
	b := mk("online/home/8/b/001.png", 400<<10, time.Now().Add(-2*time.Hour))
	c := mk("online/home/7/c/001.png", 400<<10, time.Now().Add(-time.Hour))
	e.s.cleanCache()
	if !gone(filepath.Dir(a)) || gone(b) || gone(c) || gone(fresh) {
		t.Fatalf("after trimming: a %v b %v c %v", gone(a), gone(b), gone(c))
	}
	limit(0)
	e.s.cleanCache()
	if gone(b) || gone(c) {
		t.Fatal("no limit removed pages")
	}
}
