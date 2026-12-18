package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/kinabcd/lorek/internal/fsutil"
	"github.com/kinabcd/lorek/pkg/source"
)

// The download queue is kept in <data>/online/downloads.json (spec §8.4),
// so jobs left queued, running or waiting to retry go on after a restart.

const jobsVersion = 1

type savedJobs struct {
	Version int        `json:"version"`
	Jobs    []savedJob `json:"jobs"`
}

type savedJob struct {
	Job
	Book string `json:"book"`
	// RemoteBook is the book of the remote series; "" for "-".
	RemoteBook string `json:"remoteBook,omitempty"`
	// BookTitle names the bookshelf book made for RemoteBook.
	BookTitle string `json:"bookTitle,omitempty"`
	// Chapters are the chapters the job still has to fetch.
	Chapters []source.Unit `json:"chapters"`
	// Catalog is the chapter IDs of the remote book in the order of the
	// source, to order the downloaded units by.
	Catalog []string `json:"catalog,omitempty"`
}

func (s *Server) jobsPath() string {
	return filepath.Join(s.dataDir, "online", "downloads.json")
}

// saveJobs writes the queue. Writes are serialized so the file always ends
// with the latest state.
func (s *Server) saveJobs() {
	s.dl.saveMu.Lock()
	defer s.dl.saveMu.Unlock()
	s.dl.mu.Lock()
	out := savedJobs{Version: jobsVersion, Jobs: make([]savedJob, 0, len(s.dl.jobs))}
	for _, j := range s.dl.jobs {
		c := *j
		c.chapters, c.src, c.cancel, c.ctx, c.timer, c.unhold = nil, nil, nil, nil, nil, nil
		c.Current = ""
		out.Jobs = append(out.Jobs, savedJob{c, j.book, j.rbook, j.btitle, j.chapters, j.catalog})
	}
	s.dl.mu.Unlock()
	p := s.jobsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		slog.Warn("save downloads", "err", err)
		return
	}
	if err := fsutil.WriteJSON(p, out); err != nil {
		slog.Warn("save downloads", "err", err)
	}
}

// loadJobs restores the saved queue: unfinished jobs are queued again in
// their order, and jobs waiting to retry wait for the rest of their time.
func (s *Server) loadJobs() {
	data, err := os.ReadFile(s.jobsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var saved savedJobs
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		slog.Warn("load downloads", "err", err)
		return
	}
	var queue, waiting []*Job
	s.dl.mu.Lock()
	for _, sj := range saved.Jobs {
		j := new(Job)
		*j = sj.Job
		j.book, j.rbook, j.btitle, j.chapters, j.catalog = sj.Book, sj.RemoteBook, sj.BookTitle, sj.Chapters, sj.Catalog
		j.ctx, j.cancel = context.WithCancel(source.WithBackground(context.Background()))
		unfinished := j.State == "queued" || j.State == "running" || j.State == "waiting"
		if !unfinished {
			j.cancel()
			s.dl.jobs = append(s.dl.jobs, j)
			continue
		}
		rm, ok := s.remote(j.Source)
		switch {
		case !ok:
			j.State, j.Error = "failed", "線上來源「"+j.Source+"」已不在設定中"
			j.RetryAt = time.Time{}
			j.cancel()
		case len(j.chapters) == 0:
			j.State, j.RetryAt = "done", time.Time{}
			j.cancel()
		case j.State == "waiting":
			j.src = rm.src
			j.holdSource()
			waiting = append(waiting, j)
		default:
			j.src = rm.src
			j.State = "queued"
			queue = append(queue, j)
		}
		s.dl.jobs = append(s.dl.jobs, j)
	}
	s.dl.mu.Unlock()
	for _, j := range queue {
		select {
		case s.dl.queue <- j:
		default:
			s.updateJob(j, func(j *Job) { j.State, j.Error = "failed", errQueueFull.Error() })
			j.cancel()
		}
	}
	for _, j := range waiting {
		delay := max(0, time.Until(j.RetryAt))
		s.dl.mu.Lock()
		j.timer = time.AfterFunc(delay, func() { s.requeue(j) })
		s.dl.mu.Unlock()
	}
	if len(queue)+len(waiting) > 0 {
		slog.Info("downloads resumed", "queued", len(queue), "waiting", len(waiting))
	}
}
