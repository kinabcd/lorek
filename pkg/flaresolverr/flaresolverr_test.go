package flaresolverr

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const challenge = `<!DOCTYPE html><html><head><title>Just a moment...</title></head><body><script src="/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1"></script></body></html>`

// site challenges requests without cf_clearance=ok and the browser's agent,
// or every request when strict (like a TLS fingerprint check).
func site(t *testing.T, strict bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, _ := r.Cookie("cf_clearance")
		if strict || k == nil || k.Value != "ok" || r.UserAgent() != "Browser/1" {
			w.Header().Set("Server", "cloudflare")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, challenge)
			return
		}
		login, _ := r.Cookie("login")
		v := ""
		if login != nil {
			v = login.Value
		}
		io.WriteString(w, `{"path":"`+r.URL.Path+`","login":"`+v+`"}`)
	}))
}

func solver(t *testing.T, solves *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		if req["cmd"] != "request.get" {
			t.Errorf("cmd %v", req["cmd"])
		}
		solves.Add(1)
		json.NewEncoder(w).Encode(map[string]any{
			"status": "ok",
			"solution": map[string]any{
				"url": req["url"], "status": 200, "userAgent": "Browser/1",
				"response": `<html><head><meta charset="utf-8"></head><body><pre>{"from":"browser","q":"a&amp;b"}</pre></body></html>`,
				"cookies":  []map[string]any{{"name": "cf_clearance", "value": "ok", "domain": ""}},
			},
		})
	}))
}

func get(t *testing.T, cl *http.Client, url string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "Go")
	req.Header.Set("Cookie", "login=me")
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestSolve(t *testing.T) {
	s := site(t, false)
	defer s.Close()
	var solves atomic.Int32
	fs := solver(t, &solves)
	defer fs.Close()
	c := New(fs.URL)
	cl := &http.Client{Transport: c.Transport(nil)}

	if code, body := get(t, cl, s.URL+"/a"); code != 200 || body != `{"path":"/a","login":"me"}` {
		t.Fatalf("got %d %s", code, body)
	}
	if code, _ := get(t, cl, s.URL+"/b"); code != 200 || solves.Load() != 1 {
		t.Fatalf("second request: %d, %d solves", code, solves.Load())
	}
	h := c.Headers(s.URL+"/img.jpg", "login=me")
	if h["User-Agent"] != "Browser/1" || h["Cookie"] != "login=me; cf_clearance=ok" {
		t.Errorf("headers %v", h)
	}
	if h := c.Headers("http://other.example/x", ""); h != nil {
		t.Errorf("headers of another host %v", h)
	}
}

func TestSolveOnce(t *testing.T) {
	s := site(t, false)
	defer s.Close()
	var solves atomic.Int32
	fs := solver(t, &solves)
	defer fs.Close()
	cl := &http.Client{Transport: New(fs.URL).Transport(nil)}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if code, _ := get(t, cl, s.URL+"/p"); code != 200 {
				t.Errorf("code %d", code)
			}
		})
	}
	wg.Wait()
	if n := solves.Load(); n != 1 {
		t.Errorf("%d solves", n)
	}
}

func TestBrowserPage(t *testing.T) {
	s := site(t, true)
	defer s.Close()
	var solves atomic.Int32
	fs := solver(t, &solves)
	defer fs.Close()
	cl := &http.Client{Transport: New(fs.URL).Transport(nil)}
	code, body := get(t, cl, s.URL+"/a")
	if code != 200 || body != `{"from":"browser","q":"a&b"}` {
		t.Fatalf("got %d %s", code, body)
	}
}

func TestNoSolver(t *testing.T) {
	s := site(t, false)
	defer s.Close()
	var c *Client = New("")
	if c != nil {
		t.Fatal("client without endpoint")
	}
	cl := &http.Client{Transport: c.Transport(nil)}
	if code, body := get(t, cl, s.URL); code != 403 || !strings.Contains(body, "Just a moment") {
		t.Fatalf("got %d %s", code, body)
	}
	if c.Headers(s.URL, "") != nil {
		t.Error("headers from nil client")
	}
}

func TestSolverError(t *testing.T) {
	s := site(t, false)
	defer s.Close()
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"status":"error","message":"Error solving the challenge. Timeout"}`)
	}))
	defer fs.Close()
	cl := &http.Client{Transport: New(fs.URL).Transport(nil)}
	// The challenge comes back whole, for the caller to report.
	if code, body := get(t, cl, s.URL); code != 403 || !strings.Contains(body, "Just a moment") {
		t.Fatalf("got %d %s", code, body)
	}
}

func TestCheck(t *testing.T) {
	var page string
	fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"status":   "ok",
			"solution": map[string]any{"url": checkURL, "status": 200, "userAgent": "Browser/1", "response": page},
		})
	}))
	defer fs.Close()
	page = "<html><head><title>Example Domain</title></head></html>"
	if agent, err := New(fs.URL).Check(t.Context()); err != nil || agent != "Browser/1" {
		t.Fatalf("got %q %v", agent, err)
	}
	page = "<html><body>ERR_NAME_NOT_RESOLVED example.com</body></html>"
	if _, err := New(fs.URL).Check(t.Context()); !errors.Is(err, ErrNoPage) {
		t.Fatalf("error page of the browser: %v", err)
	}
	if _, err := New("").Check(t.Context()); err == nil {
		t.Fatal("no address")
	}
}

func TestChallenged(t *testing.T) {
	for _, c := range []struct {
		code   int
		header map[string]string
		body   string
		want   bool
	}{
		{403, map[string]string{"Cf-Mitigated": "challenge"}, "", true},
		{503, map[string]string{"Server": "cloudflare"}, challenge, true},
		{403, map[string]string{"Server": "cloudflare"}, "Access denied", false},
		{403, map[string]string{"Server": "nginx"}, challenge, false},
		{200, map[string]string{"Cf-Mitigated": "challenge"}, "", false},
	} {
		resp := &http.Response{StatusCode: c.code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(c.body))}
		for k, v := range c.header {
			resp.Header.Set(k, v)
		}
		if got := Challenged(resp); got != c.want {
			t.Errorf("%d %v: %v", c.code, c.header, got)
		}
		if b, _ := io.ReadAll(resp.Body); string(b) != c.body {
			t.Errorf("body not kept: %q", b)
		}
	}
}

func TestChoose(t *testing.T) {
	for _, c := range []struct{ lorek, own, want string }{
		{"http://a/v1", "", "http://a/v1"},
		{"http://a/v1", "OFF", ""},
		{"http://a/v1", "http://b/v1", "http://b/v1"},
		{"", "", ""},
	} {
		if got, err := Choose(c.lorek, c.own); err != nil || got != c.want {
			t.Errorf("Choose(%q, %q) = %q, %v", c.lorek, c.own, got, err)
		}
	}
	if _, err := Choose("", "b:8191"); err == nil {
		t.Error("bad address accepted")
	}
}
