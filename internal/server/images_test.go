package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kinabcd/lorek/pkg/source"
)

type sizedPipe struct {
	*io.PipeReader
	size int64
}

func (p sizedPipe) Size() int64 { return p.size }

func TestServeImage(t *testing.T) {
	old := imageLease
	imageLease = 200 * time.Millisecond
	t.Cleanup(func() { imageLease = old }) // after the server has closed
	e := newEnv(t)
	ask := func(key string, async bool, get func(context.Context, *imageFetch) ([]byte, string, error)) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		if async {
			r.Header.Set("Prefer", "respond-async")
		}
		w := httptest.NewRecorder()
		e.s.serveImage(w, r, key, get)
		return w
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 300 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("not in time: %s", what)
	}

	// The first request returns at once; later ones tell how far it is.
	var gets atomic.Int32
	pr, pw := io.Pipe()
	get := func(ctx context.Context, f *imageFetch) ([]byte, string, error) {
		gets.Add(1)
		data, err := f.read(sizedPipe{pr, 10}, 100)
		return data, "image/png", err
	}
	if w := ask("a", true, get); w.Code != http.StatusAccepted || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("first: %d %v", w.Code, w.Header())
	}
	pw.Write([]byte("1234"))
	until("progress", func() bool {
		w := ask("a", true, get)
		var p fetchProgress
		json.Unmarshal(w.Body.Bytes(), &p)
		return w.Code == http.StatusAccepted && p == fetchProgress{4, 10}
	})
	// A request that did not ask for that waits for the image.
	whole := make(chan *httptest.ResponseRecorder)
	go func() { whole <- ask("a", false, get) }()
	time.Sleep(3 * imageLease) // a waiting request keeps the fetch going
	pw.Write([]byte("567890"))
	pw.Close()
	if w := <-whole; w.Code != 200 || w.Body.String() != "1234567890" || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("waited: %d %q", w.Code, w.Body)
	}
	if w := ask("a", true, get); w.Code != 200 || gets.Load() != 1 {
		t.Errorf("done: %d, fetched %d times", w.Code, gets.Load())
	}
	until("forgotten", func() bool {
		e.s.images.mu.Lock()
		defer e.s.images.mu.Unlock()
		return len(e.s.images.m) == 0
	})

	// A fetch nobody asks for any more ends.
	stopped := make(chan struct{})
	ask("b", true, func(ctx context.Context, f *imageFetch) ([]byte, string, error) {
		<-ctx.Done()
		close(stopped)
		return nil, "", ctx.Err()
	})
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Error("fetch goes on with nobody asking")
	}

	// An error is told once, and asking again tries again.
	gets.Store(0)
	bad := func(ctx context.Context, f *imageFetch) ([]byte, string, error) {
		gets.Add(1)
		return nil, "", source.ErrNotFound
	}
	for range 2 {
		if w := ask("c", false, bad); w.Code != http.StatusNotFound {
			t.Errorf("error: %d", w.Code)
		}
	}
	if gets.Load() != 2 {
		t.Errorf("tried %d times", gets.Load())
	}

	// So many covers of a source at a time, others apart.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	for range coverFetches {
		if _, err := e.s.images.coverSlot(ctx, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.s.images.coverSlot(ctx, "x"); err == nil {
		t.Error("one cover too many")
	}
	if release, err := e.s.images.coverSlot(context.Background(), "y"); err != nil {
		t.Error(err)
	} else {
		release()
	}
}
