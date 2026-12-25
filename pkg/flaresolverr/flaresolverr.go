// Package flaresolverr lets a source plugin reach sites behind a Cloudflare
// challenge through a FlareSolverr server
// (https://github.com/FlareSolverr/FlareSolverr).
//
// Requests go to the site directly. When one meets a challenge, FlareSolverr
// opens the page in its browser; the cookies it gets (cf_clearance) and its
// User-Agent are kept and sent with every later request to that site, and
// the request is tried again. Cloudflare may also check the TLS handshake,
// which differs between Go and the browser: when the site still refuses, a
// GET is answered with the page FlareSolverr's browser got.
//
// A plugin makes a Client with the address from plugin.ServicesOf (or its own
// setting), wraps its HTTP transport with Transport, and adds Headers to the
// headers of the blobs it returns, so that Lorek's own image requests pass as
// well. A nil Client does nothing, so the plugin works the same without
// FlareSolverr.
package flaresolverr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	neturl "net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Timeout is how long FlareSolverr may take for one challenge.
const Timeout = 60 * time.Second

// Client solves challenges with one FlareSolverr server and keeps what it
// got. Its methods are safe for concurrent use, also on a nil Client.
type Client struct {
	endpoint string
	http     *http.Client

	mu      sync.Mutex
	cookies map[string]*http.Cookie // by domain + "\x00" + name
	agent   string
	gen     int              // changes with every solution
	solving map[string]*call // by host
}

type call struct {
	done chan struct{}
	sol  *solution
	err  error
}

// New returns a client of the FlareSolverr endpoint, such as
// http://localhost:8191/v1; nil when endpoint is empty.
func New(endpoint string) *Client {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil
	}
	return &Client{
		endpoint: endpoint,
		http:     &http.Client{Timeout: Timeout + 30*time.Second},
		cookies:  map[string]*http.Cookie{},
		solving:  map[string]*call{},
	}
}

// Endpoint is the FlareSolverr address; empty for a nil Client.
func (c *Client) Endpoint() string {
	if c == nil {
		return ""
	}
	return c.endpoint
}

// checkURL is the page Check opens, and checkText is found in it only: the
// browser's own error page is a success to FlareSolverr as well.
const (
	checkURL  = "https://example.com/"
	checkText = "Example Domain"
)

// ErrNoPage is returned by Check when FlareSolverr answers but its browser
// cannot open an ordinary page.
var ErrNoPage = errors.New("flaresolverr: the browser could not open " + checkURL)

// Check has FlareSolverr open an ordinary page, to tell whether it works, and
// returns the User-Agent of its browser. It does not try a challenge.
func (c *Client) Check(ctx context.Context) (string, error) {
	if c == nil {
		return "", errors.New("flaresolverr: no address")
	}
	sol, err := c.request(ctx, checkURL)
	if err != nil {
		return "", err
	}
	if !strings.Contains(sol.Response, checkText) {
		return "", ErrNoPage
	}
	return sol.UserAgent, nil
}

// Transport wraps base (http.DefaultTransport when nil) so that its requests
// pass Cloudflare challenges. On a nil Client it returns base.
func (c *Client) Transport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if c == nil {
		return base
	}
	return &transport{c, base}
}

// Headers returns the Cookie and User-Agent headers a request to rawURL
// needs to pass, from earlier solutions; nil when there are none.
// existingCookie is a Cookie header the request already has, merged in.
func (c *Client) Headers(rawURL, existingCookie string) map[string]string {
	if c == nil {
		return nil
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil
	}
	if existingCookie != "" {
		req.Header.Set("Cookie", existingCookie)
	}
	if _, ok := c.apply(req); !ok {
		return nil
	}
	h := map[string]string{"User-Agent": req.Header.Get("User-Agent")}
	if v := req.Header.Get("Cookie"); v != "" {
		h["Cookie"] = v
	}
	return h
}

// apply adds the cookies and User-Agent of the solutions to req, saying
// whether there were any, and returns the generation they came from.
func (c *Client) apply(req *http.Request) (int, bool) {
	host := req.URL.Hostname()
	c.mu.Lock()
	gen, agent := c.gen, c.agent
	var add []*http.Cookie
	for _, k := range c.cookies {
		if domainMatch(host, k.Domain) {
			add = append(add, k)
		}
	}
	c.mu.Unlock()
	if len(add) == 0 {
		return gen, false
	}
	names := map[string]bool{}
	for _, k := range add {
		names[k.Name] = true
	}
	var parts []string
	for _, k := range req.Cookies() {
		if !names[k.Name] {
			parts = append(parts, k.Name+"="+k.Value)
		}
	}
	for _, k := range add {
		parts = append(parts, k.Name+"="+k.Value)
	}
	req.Header.Set("Cookie", strings.Join(parts, "; "))
	if agent != "" {
		req.Header.Set("User-Agent", agent)
	}
	return gen, true
}

func domainMatch(host, domain string) bool {
	domain = strings.TrimPrefix(strings.ToLower(domain), ".")
	host = strings.ToLower(host)
	return host == domain || strings.HasSuffix(host, "."+domain)
}

type transport struct {
	c    *Client
	base http.RoundTripper
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	gen, _ := t.c.apply(r)
	resp, err := t.base.RoundTrip(r)
	if err != nil || !Challenged(resp) || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
		return resp, err
	}
	sol, err := t.c.solve(req.Context(), req.URL.String(), req.URL.Hostname(), gen)
	if err != nil {
		slog.Warn("flaresolverr", "url", req.URL.Redacted(), "err", err)
		return resp, nil
	}
	resp.Body.Close()
	r = req.Clone(req.Context())
	t.c.apply(r)
	resp, err = t.base.RoundTrip(r)
	if err != nil || !Challenged(resp) || sol == nil || req.Method != http.MethodGet {
		return resp, err
	}
	// Still refused, likely for Go's TLS handshake: use the browser's page.
	if sol.Status != http.StatusOK || sol.URL == "" || sol.Response == "" {
		return resp, nil
	}
	resp.Body.Close()
	return sol.asResponse(req), nil
}

// Challenged says whether resp is a Cloudflare challenge. It may read the
// body of an error response, which it then puts back.
func Challenged(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusForbidden, http.StatusServiceUnavailable, http.StatusTooManyRequests:
	default:
		return false
	}
	if strings.EqualFold(resp.Header.Get("Cf-Mitigated"), "challenge") {
		return true
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Server")), "cloudflare") {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return false
	}
	return challengePage.Match(body)
}

var challengePage = regexp.MustCompile(`(?i)<title>\s*Just a moment|/cdn-cgi/challenge-platform/|cf-chl-|cf_chl_opt`)

// solve asks FlareSolverr for url, once at a time per host, and keeps the
// cookies and User-Agent it got. When another request solved the host
// since generation gen, its solution is used: the result is then nil.
func (c *Client) solve(ctx context.Context, url, host string, gen int) (*solution, error) {
	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		return nil, nil
	}
	if cl, ok := c.solving[host]; ok {
		c.mu.Unlock()
		select {
		case <-cl.done:
			return nil, cl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	cl := &call{done: make(chan struct{})}
	c.solving[host] = cl
	c.mu.Unlock()

	// Not canceled with the request: others may be waiting for it.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), Timeout+30*time.Second)
	sol, err := c.request(sctx, url)
	cancel()
	c.mu.Lock()
	if err == nil {
		c.keep(sol, host)
	}
	delete(c.solving, host)
	cl.sol, cl.err = sol, err
	close(cl.done)
	c.mu.Unlock()
	return sol, err
}

// keep stores the cookies and User-Agent of sol. Callers hold c.mu.
func (c *Client) keep(sol *solution, host string) {
	for _, k := range sol.Cookies {
		d := k.Domain
		if d == "" {
			d = host
		}
		c.cookies[strings.ToLower(strings.TrimPrefix(d, "."))+"\x00"+k.Name] = &http.Cookie{Name: k.Name, Value: k.Value, Domain: d}
	}
	if sol.UserAgent != "" {
		c.agent = sol.UserAgent
	}
	c.gen++
	slog.Info("flaresolverr: solved", "host", host, "cookies", len(sol.Cookies))
}

type solution struct {
	URL       string            `json:"url"`
	Status    int               `json:"status"`
	Headers   map[string]string `json:"headers"`
	Response  string            `json:"response"`
	UserAgent string            `json:"userAgent"`
	Cookies   []struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Domain string `json:"domain"`
	} `json:"cookies"`
}

func (c *Client) request(ctx context.Context, url string) (*solution, error) {
	body, _ := json.Marshal(map[string]any{"cmd": "request.get", "url": url, "maxTimeout": Timeout.Milliseconds()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Status   string    `json:"status"`
		Message  string    `json:"message"`
		Solution *solution `json:"solution"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: HTTP %d: %w", c.endpoint, resp.StatusCode, err)
	}
	if out.Status != "ok" || out.Solution == nil {
		if out.Message == "" {
			out.Message = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, errors.New(out.Message)
	}
	return out.Solution, nil
}

// jsonViewer is the page a browser makes of a JSON or text response.
var jsonViewer = regexp.MustCompile(`(?s)^\s*<html><head>.*?</head><body><pre[^>]*>(.*?)</pre>`)

func (s *solution) asResponse(req *http.Request) *http.Response {
	body, typ := s.Response, "text/html; charset=utf-8"
	if m := jsonViewer.FindStringSubmatch(body); m != nil {
		body = html.UnescapeString(m[1])
		typ = "text/plain; charset=utf-8"
		if t := strings.TrimSpace(body); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			typ = "application/json"
		}
	}
	h := http.Header{}
	h.Set("Content-Type", typ)
	return &http.Response{
		Status: fmt.Sprintf("%d %s", s.Status, http.StatusText(s.Status)), StatusCode: s.Status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
		Request: req,
	}
}

// Off, in a source's own FlareSolverr setting, turns FlareSolverr off for
// that source; the setting may also hold another address, or be empty to
// use Lorek's.
const Off = "off"

// Choose returns the endpoint a source uses: its own setting override, or
// the one Lorek offers (plugin.ServicesOf(ctx).FlareSolverr) when that is
// empty, or none when it is Off.
func Choose(lorek, override string) (string, error) {
	override = strings.TrimSpace(override)
	switch {
	case override == "":
		return strings.TrimSpace(lorek), nil
	case strings.EqualFold(override, Off):
		return "", nil
	}
	u, err := neturl.Parse(override)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("flaresolverr: bad address %q", override)
	}
	return override, nil
}
