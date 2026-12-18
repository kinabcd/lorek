// Package suwayomi is an online source backed by a Suwayomi server
// (https://github.com/Suwayomi/Suwayomi-Server), read through its GraphQL
// API (spec §8).
package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kinabcd/lorek/pkg/source"
)

// Book is the only book of every Suwayomi series.
const Book = source.OnlineBook

// pageTTL is how long the page addresses of a chapter are kept.
const pageTTL = 30 * time.Minute

type Source struct {
	info source.Info
	base *url.URL
	user string
	pass string
	http *http.Client

	mu    sync.Mutex
	pages map[string]pageList // by chapter ID
}

type pageList struct {
	manga string
	urls  []string
	at    time.Time
}

var _ source.Online = (*Source)(nil)

// New returns the source for the server at baseURL, such as
// "http://localhost:4567". user and pass are used for basic authentication
// when user is not empty.
func New(id, name, baseURL, user, pass string) (*Source, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("suwayomi: bad url %q", baseURL)
	}
	return &Source{
		info:  source.Info{ID: id, Name: name, Online: true},
		base:  u,
		user:  user,
		pass:  pass,
		http:  &http.Client{Timeout: 3 * time.Minute},
		pages: map[string]pageList{},
	}, nil
}

func (s *Source) Info() source.Info { return s.info }

// remoteErr is a failure reported by the Suwayomi server or while reaching
// it.
func remoteErr(msg string) error {
	return &source.RemoteError{Msg: "suwayomi: " + msg}
}

// ---- transport ----

// address resolves a path of the server, such as "/api/graphql".
func (s *Source) address(path string) (string, error) {
	u := *s.base
	ref, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + ref.Path
	u.RawQuery = ref.RawQuery
	return u.String(), nil
}

func (s *Source) request(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	addr, err := s.address(path)
	if err != nil {
		return nil, err
	}
	ref, _ := url.Parse(path)
	req, err := http.NewRequestWithContext(ctx, method, addr, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.user != "" {
		req.SetBasicAuth(s.user, s.pass)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, remoteErr(fmt.Sprintf("cannot reach %s: %v", s.base.Host, err))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, remoteErr("authentication failed")
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, source.ErrNotFound
	}
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, remoteErr(fmt.Sprintf("%s %s: %s %s", method, ref.Path, resp.Status, strings.TrimSpace(string(msg))))
	}
	return resp, nil
}

// gql runs a GraphQL query or mutation and decodes its data into out.
func (s *Source) gql(ctx context.Context, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	resp, err := s.request(ctx, http.MethodPost, "/api/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return remoteErr("bad response: " + err.Error())
	}
	if len(r.Errors) > 0 {
		msgs := make([]string, len(r.Errors))
		for i, e := range r.Errors {
			msgs[i] = e.Message
		}
		msg := strings.Join(msgs, "; ")
		if strings.Contains(strings.ToLower(msg), "not found") || strings.Contains(msg, "NoSuchElement") {
			return source.ErrNotFound
		}
		return remoteErr(msg)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Data, out)
}

// fetch opens a file served by Suwayomi, such as a page or a thumbnail.
func (s *Source) fetch(ctx context.Context, path string) (io.ReadCloser, string, error) {
	resp, err := s.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, "", err
	}
	ct := resp.Header.Get("Content-Type")
	if mt, _, ok := strings.Cut(ct, ";"); ok {
		ct = mt
	}
	if ct == "image/jpg" {
		ct = "image/jpeg"
	}
	return resp.Body, ct, nil
}

// ---- conversion ----

type manga struct {
	ID          int      `json:"id"`
	Title       string   `json:"title"`
	Author      *string  `json:"author"`
	Artist      *string  `json:"artist"`
	Genre       []string `json:"genre"`
	Status      string   `json:"status"`
	Description *string  `json:"description"`
	RealURL     *string  `json:"realUrl"`
	InLibrary   bool     `json:"inLibrary"`
	Initialized bool     `json:"initialized"`
	Categories  *struct {
		Nodes []struct {
			ID int `json:"id"`
		} `json:"nodes"`
	} `json:"categories"`
	Chapters *struct {
		Nodes []chapter `json:"nodes"`
	} `json:"chapters"`
}

type category struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Order int    `json:"order"`
}

type chapter struct {
	ID            int     `json:"id"`
	Name          string  `json:"name"`
	ChapterNumber float64 `json:"chapterNumber"`
	SourceOrder   int     `json:"sourceOrder"`
	UploadDate    string  `json:"uploadDate"`
	Scanlator     *string `json:"scanlator"`
}

const mangaFields = `id title author artist genre status inLibrary`

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func (m *manga) summary() source.SeriesSummary {
	var people []string
	for _, v := range []string{str(m.Author), str(m.Artist)} {
		for _, p := range strings.FieldsFunc(v, func(r rune) bool { return strings.ContainsRune(",、，;", r) }) {
			if p = strings.TrimSpace(p); p != "" && !slices.Contains(people, p) {
				people = append(people, p)
			}
		}
	}
	tags := []string{}
	for _, g := range m.Genre {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(tags, g) {
			tags = append(tags, g)
		}
	}
	status := "ongoing"
	switch m.Status {
	case "COMPLETED", "PUBLISHING_FINISHED", "CANCELLED":
		status = "completed"
	}
	if people == nil {
		people = []string{}
	}
	return source.SeriesSummary{
		ID: strconv.Itoa(m.ID), Kind: source.KindComic, Name: m.Title,
		Authors: people, Tags: tags, Status: status,
	}
}

func (m *manga) item() source.Item {
	it := source.Item{SeriesSummary: m.summary(), InLibrary: m.InLibrary, Categories: []string{}}
	if m.Categories != nil {
		for _, c := range m.Categories.Nodes {
			it.Categories = append(it.Categories, strconv.Itoa(c.ID))
		}
	}
	return it
}

func mangaID(id string) (int, error) {
	n, err := strconv.Atoi(id)
	if err != nil || n < 0 {
		return 0, source.ErrNotFound
	}
	return n, nil
}

// ---- browsing ----

func (s *Source) Catalogs(ctx context.Context) ([]source.Catalog, []source.Category, error) {
	var r struct {
		Sources struct {
			Nodes []struct {
				ID             string `json:"id"`
				DisplayName    string `json:"displayName"`
				Lang           string `json:"lang"`
				IsNsfw         bool   `json:"isNsfw"`
				SupportsLatest bool   `json:"supportsLatest"`
			} `json:"nodes"`
		} `json:"sources"`
		Categories struct {
			Nodes []category `json:"nodes"`
		} `json:"categories"`
	}
	err := s.gql(ctx, `{ sources { nodes { id displayName lang isNsfw supportsLatest } }
		categories { nodes { id name order } } }`, nil, &r)
	if err != nil {
		return nil, nil, err
	}
	cats := []source.Catalog{}
	for _, n := range r.Sources.Nodes {
		if n.ID == "0" {
			continue // Suwayomi's local source
		}
		cats = append(cats, source.Catalog{ID: n.ID, Name: n.DisplayName, Lang: n.Lang, NSFW: n.IsNsfw, Latest: n.SupportsLatest})
	}
	nodes := r.Categories.Nodes
	slices.SortStableFunc(nodes, func(a, b category) int { return a.Order - b.Order })
	categories := []source.Category{}
	for _, c := range nodes {
		categories = append(categories, source.Category{ID: strconv.Itoa(c.ID), Name: c.Name})
	}
	return cats, categories, nil
}

func (s *Source) Browse(ctx context.Context, req source.BrowseRequest) ([]source.Item, bool, error) {
	if req.Mode == source.BrowseLibrary {
		return s.library(ctx, req.Category)
	}
	typ := map[source.BrowseMode]string{
		source.BrowsePopular: "POPULAR",
		source.BrowseLatest:  "LATEST",
		source.BrowseSearch:  "SEARCH",
	}[req.Mode]
	if typ == "" {
		return nil, false, fmt.Errorf("%w: unknown browse mode %q", source.ErrInvalid, req.Mode)
	}
	if req.Catalog == "" {
		return nil, false, fmt.Errorf("%w: catalog is required", source.ErrInvalid)
	}
	var r struct {
		FetchSourceManga struct {
			HasNextPage bool    `json:"hasNextPage"`
			Mangas      []manga `json:"mangas"`
		} `json:"fetchSourceManga"`
	}
	vars := map[string]any{"source": req.Catalog, "type": typ, "page": max(req.Page, 1)}
	if req.Mode == source.BrowseSearch {
		vars["query"] = req.Query
	}
	err := s.gql(ctx, `mutation($source: LongString!, $type: FetchSourceMangaType!, $page: Int!, $query: String) {
		fetchSourceManga(input: {source: $source, type: $type, page: $page, query: $query}) {
			hasNextPage mangas { `+mangaFields+` } } }`, vars, &r)
	if err != nil {
		return nil, false, err
	}
	items := make([]source.Item, 0, len(r.FetchSourceManga.Mangas))
	for _, m := range r.FetchSourceManga.Mangas {
		items = append(items, m.item())
	}
	return items, r.FetchSourceManga.HasNextPage, nil
}

// library lists the Suwayomi library. Category "0" is Suwayomi's default
// category, which holds the series without any other category.
func (s *Source) library(ctx context.Context, category string) ([]source.Item, bool, error) {
	var r struct {
		Mangas struct {
			Nodes []manga `json:"nodes"`
		} `json:"mangas"`
	}
	err := s.gql(ctx, `{ mangas(condition: {inLibrary: true}) { nodes { `+mangaFields+` categories { nodes { id } } } } }`, nil, &r)
	if err != nil {
		return nil, false, err
	}
	items := []source.Item{}
	for _, m := range r.Mangas.Nodes {
		it := m.item()
		in := category == "" || slices.Contains(it.Categories, category) || category == "0" && len(it.Categories) == 0
		if in {
			items = append(items, it)
		}
	}
	return items, false, nil
}

// ---- reading ----

func (s *Source) Series(ctx context.Context, id string) (*source.SeriesDetail, error) {
	n, err := mangaID(id)
	if err != nil {
		return nil, err
	}
	m, err := s.manga(ctx, n)
	if err != nil {
		return nil, err
	}
	if !m.Initialized || len(m.Chapters.Nodes) == 0 {
		// Series found by browsing are not fetched until opened.
		if err := s.Refresh(ctx, id); err != nil {
			return nil, err
		}
		if m, err = s.manga(ctx, n); err != nil {
			return nil, err
		}
	}
	d := &source.SeriesDetail{SeriesSummary: m.summary(), Summary: str(m.Description), URL: str(m.RealURL)}
	chs := m.Chapters.Nodes
	slices.SortStableFunc(chs, func(a, b chapter) int { return a.SourceOrder - b.SourceOrder })
	book := source.Book{ID: Book, Title: Book, Units: []source.Unit{}}
	for _, c := range chs {
		u := source.Unit{ID: strconv.Itoa(c.ID), Title: strings.TrimSpace(c.Name), Number: c.ChapterNumber, Group: str(c.Scanlator)}
		if ms, err := strconv.ParseInt(c.UploadDate, 10, 64); err == nil && ms > 0 {
			u.Uploaded = time.UnixMilli(ms).UTC()
		}
		if u.Title == "" {
			u.Title = strconv.FormatFloat(c.ChapterNumber, 'f', -1, 64)
		}
		book.Units = append(book.Units, u)
	}
	d.Books = []source.Book{book}
	return d, nil
}

func (s *Source) manga(ctx context.Context, id int) (*manga, error) {
	var r struct {
		Manga *manga `json:"manga"`
	}
	err := s.gql(ctx, `query($id: Int!) { manga(id: $id) { `+mangaFields+` description realUrl initialized
		chapters { nodes { id name chapterNumber sourceOrder uploadDate scanlator } } } }`, map[string]any{"id": id}, &r)
	if err != nil {
		return nil, err
	}
	if r.Manga == nil {
		return nil, source.ErrNotFound
	}
	if r.Manga.Chapters == nil {
		r.Manga.Chapters = &struct {
			Nodes []chapter `json:"nodes"`
		}{}
	}
	return r.Manga, nil
}

func (s *Source) Refresh(ctx context.Context, id string) error {
	n, err := mangaID(id)
	if err != nil {
		return err
	}
	return s.gql(ctx, `mutation($id: Int!) { fetchMangaAndChapters(input: {id: $id, fetchManga: true, fetchChapters: true}) { clientMutationId } }`,
		map[string]any{"id": n}, nil)
}

func (s *Source) Cover(ctx context.Context, id string) (io.ReadCloser, string, error) {
	n, err := mangaID(id)
	if err != nil {
		return nil, "", err
	}
	return s.fetch(ctx, fmt.Sprintf("/api/v1/manga/%d/thumbnail", n))
}

func (s *Source) Article(ctx context.Context, sid, bid, uid string) (string, error) {
	return "", source.ErrWrongKind
}

func (s *Source) Asset(ctx context.Context, sid, bid, uid, path string) (io.ReadCloser, string, error) {
	return nil, "", source.ErrNotFound
}

func (s *Source) Pages(ctx context.Context, sid, bid, uid string) ([]source.Page, error) {
	urls, err := s.pageURLs(ctx, sid, bid, uid)
	if err != nil {
		return nil, err
	}
	pages := make([]source.Page, len(urls))
	for i := range urls {
		pages[i] = source.Page{Name: fmt.Sprintf("%03d", i+1)}
	}
	return pages, nil
}

func (s *Source) OpenPage(ctx context.Context, sid, bid, uid string, index int) (io.ReadCloser, string, error) {
	urls, err := s.pageURLs(ctx, sid, bid, uid)
	if err != nil {
		return nil, "", err
	}
	if index < 0 || index >= len(urls) {
		return nil, "", source.ErrNotFound
	}
	return s.fetch(ctx, urls[index])
}

// pageURLs returns the page addresses of a chapter. Suwayomi downloads the
// page list from the original site, so it is cached for a while.
func (s *Source) pageURLs(ctx context.Context, sid, bid, uid string) ([]string, error) {
	if bid != Book {
		return nil, source.ErrNotFound
	}
	cid, err := strconv.Atoi(uid)
	if err != nil {
		return nil, source.ErrNotFound
	}
	s.mu.Lock()
	p, ok := s.pages[uid]
	s.mu.Unlock()
	if ok && time.Since(p.at) < pageTTL {
		if p.manga != sid {
			return nil, source.ErrNotFound
		}
		return p.urls, nil
	}
	var r struct {
		FetchChapterPages struct {
			Pages   []string `json:"pages"`
			Chapter struct {
				MangaID int `json:"mangaId"`
			} `json:"chapter"`
		} `json:"fetchChapterPages"`
	}
	err = s.gql(ctx, `mutation($id: Int!) { fetchChapterPages(input: {chapterId: $id}) { pages chapter { mangaId } } }`,
		map[string]any{"id": cid}, &r)
	if err != nil {
		return nil, err
	}
	p = pageList{manga: strconv.Itoa(r.FetchChapterPages.Chapter.MangaID), urls: r.FetchChapterPages.Pages, at: time.Now()}
	s.mu.Lock()
	for k, v := range s.pages {
		if time.Since(v.at) >= pageTTL {
			delete(s.pages, k)
		}
	}
	s.pages[uid] = p
	s.mu.Unlock()
	if p.manga != sid {
		return nil, source.ErrNotFound
	}
	return p.urls, nil
}
