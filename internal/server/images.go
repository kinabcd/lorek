package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kinabcd/lorek/pkg/source"
)

// Images of online sources are fetched apart from the requests for them. A
// request with "Prefer: respond-async" for an image that is not here yet is
// answered at once with 202 and how much of it has come in, and is made again
// a little later; so a slow site does not take up the few connections a
// browser opens to Lorek. Other requests wait for the image.

// imageLease is how long a fetch goes on, and its image is kept, with nobody
// asking for it. It is longer than the frontend waits between two requests.
var imageLease = 10 * time.Second

// coverFetches is how many covers of a source are fetched at the same time.
const coverFetches = 6

type images struct {
	ctx context.Context // ends with the server
	wg  sync.WaitGroup

	mu     sync.Mutex
	m      map[string]*imageFetch
	covers map[string]chan struct{} // slots by source
}

type imageFetch struct {
	received, total atomic.Int64 // bytes; total is 0 when not known

	done chan struct{} // closed when the fields below are set
	data []byte
	ct   string
	err  error

	// guarded by images.mu
	waiting int // requests waiting for done
	asked   time.Time
}

// fetchProgress is the answer for an image still being fetched.
type fetchProgress struct {
	Received int64 `json:"received"`
	Total    int64 `json:"total,omitempty"`
}

// Write counts what has come in.
func (f *imageFetch) Write(p []byte) (int, error) {
	f.received.Add(int64(len(p)))
	return len(p), nil
}

// read reads an image of at most limit bytes and closes rc.
func (f *imageFetch) read(rc io.ReadCloser, limit int64) ([]byte, error) {
	defer rc.Close()
	if s, ok := rc.(interface{ Size() int64 }); ok {
		f.total.Store(max(0, s.Size()))
	}
	data, err := io.ReadAll(io.TeeReader(io.LimitReader(rc, limit+1), f))
	if err != nil {
		return nil, &source.RemoteError{Msg: err.Error()}
	}
	if int64(len(data)) > limit {
		return nil, &source.RemoteError{Msg: "image too large"}
	}
	return data, nil
}

// serveImage serves the image that get fetches, starting it unless a fetch
// for key is running or has just ended.
func (s *Server) serveImage(w http.ResponseWriter, r *http.Request, key string, get func(ctx context.Context, f *imageFetch) (data []byte, ct string, err error)) {
	im := &s.images
	async := strings.Contains(strings.ToLower(r.Header.Get("Prefer")), "respond-async")
	im.mu.Lock()
	f := im.m[key]
	if f == nil {
		if im.ctx.Err() != nil {
			im.mu.Unlock()
			writeError(w, http.StatusServiceUnavailable, "shutting down")
			return
		}
		f = &imageFetch{done: make(chan struct{})}
		if im.m == nil {
			im.m = map[string]*imageFetch{}
		}
		im.m[key] = f
		ctx, cancel := context.WithCancel(im.ctx)
		im.wg.Add(2)
		go func() {
			defer im.wg.Done()
			f.data, f.ct, f.err = get(ctx, f)
			close(f.done)
		}()
		go func() {
			defer im.wg.Done()
			defer cancel()
			im.expire(ctx, key, f)
		}()
	}
	f.asked = time.Now()
	f.waiting++
	im.mu.Unlock()
	defer func() {
		im.mu.Lock()
		f.waiting--
		f.asked = time.Now()
		im.mu.Unlock()
	}()

	if async {
		select {
		case <-f.done:
		default:
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Preference-Applied", "respond-async")
			writeJSON(w, http.StatusAccepted, fetchProgress{f.received.Load(), f.total.Load()})
			return
		}
	} else {
		select {
		case <-f.done:
		case <-r.Context().Done():
			return
		}
	}
	if f.err != nil {
		im.forget(key, f) // asking again tries again
		if errors.Is(f.err, context.Canceled) {
			writeError(w, http.StatusServiceUnavailable, "cancelled")
			return
		}
		remoteFail(w, f.err)
		return
	}
	proxyImage(w, f.data, f.ct)
}

// expire forgets f once nobody has asked for it for imageLease, or ctx ends.
func (im *images) expire(ctx context.Context, key string, f *imageFetch) {
	t := time.NewTicker(imageLease / 4)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			im.forget(key, f)
			return
		case <-t.C:
		}
		im.mu.Lock()
		if f.waiting == 0 && time.Since(f.asked) > imageLease {
			if im.m[key] == f {
				delete(im.m, key)
			}
			im.mu.Unlock()
			return
		}
		im.mu.Unlock()
	}
}

func (im *images) forget(key string, f *imageFetch) {
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.m[key] == f {
		delete(im.m, key)
	}
}

// coverSlot waits for one of the coverFetches of source rid, and returns its
// release.
func (im *images) coverSlot(ctx context.Context, rid string) (func(), error) {
	im.mu.Lock()
	c := im.covers[rid]
	if c == nil {
		c = make(chan struct{}, coverFetches)
		if im.covers == nil {
			im.covers = map[string]chan struct{}{}
		}
		im.covers[rid] = c
	}
	im.mu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// imageKey names an image for serveImage.
func imageKey(parts ...string) string { return strings.Join(parts, "\x00") }

func proxyImage(w http.ResponseWriter, data []byte, ct string) {
	h := w.Header()
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}
