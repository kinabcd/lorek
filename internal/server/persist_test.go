package server

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/fsutil"
	"github.com/kinabcd/lorek/pkg/source"
)

// restart closes the server of e and starts a new one on the same data.
func restart(t *testing.T, e *env) {
	t.Helper()
	e.s.Close()
	e.srv.Close()
	cfg, err := config.Load(filepath.Join(e.data, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(e.data, e.lib, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	e.s = s
	e.srv = httptest.NewServer(s)
	t.Cleanup(e.srv.Close)
}

func TestDownloadsSurviveRestart(t *testing.T) {
	oldBase, oldWait := retryBase, pageRetryWait
	t.Cleanup(func() { retryBase, pageRetryWait = oldBase, oldWait })
	retryBase, pageRetryWait = time.Hour, time.Millisecond
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true)}
	e.json("PUT", "/api/sources", src, nil)

	// A job waiting to retry keeps waiting, with only its failed chapter.
	fakeBroken.Store(2)
	var job Job
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"11", "12"}}, &job)
	jobState(t, e, job.ID, func(j Job) bool { return j.State == "waiting" })
	restart(t, e)
	j := jobState(t, e, job.ID, func(j Job) bool { return true })
	if j.State != "waiting" || j.Done != 1 || j.RetryAt.IsZero() {
		t.Fatalf("restored waiting job %+v", j)
	}
	fakeBroken.Store(0)
	e.json("POST", "/api/downloads/"+job.ID+"/retry", nil, nil)
	j = jobState(t, e, job.ID, func(j Job) bool { return j.State == "done" })
	if j.Done != 2 || j.Total != 2 {
		t.Fatalf("finished after restart %+v", j)
	}

	// A job interrupted by the shutdown starts again by itself.
	fakeChapters.Store(4)
	fakeSlow.Store(true)
	e.json("POST", "/api/remote/home/series/7/download", downloadRequest{Chapters: []string{"13", "14"}}, &job)
	jobState(t, e, job.ID, func(j Job) bool { return j.State == "running" })
	restart(t, e)
	fakeSlow.Store(false)
	j = jobState(t, e, job.ID, func(j Job) bool { return j.State == "done" })
	if j.Done != 2 {
		t.Fatalf("resumed job %+v", j)
	}
	ser, _ := e.lib.Series(job.Local)
	for _, c := range []string{"11", "12", "13", "14"} {
		if _, _, ok := ser.OriginUnit("-", c); !ok {
			t.Fatalf("chapter %s missing", c)
		}
	}

	// Jobs of a source no longer configured fail when loaded.
	e.s.Close()
	saved := savedJobs{Version: jobsVersion, Jobs: []savedJob{{
		Job:      Job{ID: "gone1", Source: "gone", Series: "7", Local: job.Local, Name: "勇者", State: "queued", Total: 1},
		Book:     "-",
		Chapters: []source.Unit{{ID: "11", Title: "第1話"}},
	}}}
	if err := fsutil.WriteJSON(e.s.jobsPath(), saved); err != nil {
		t.Fatal(err)
	}
	restart(t, e)
	j = jobState(t, e, "gone1", func(j Job) bool { return true })
	if j.State != "failed" || j.Error == "" {
		t.Fatalf("job of a removed source %+v", j)
	}
}
