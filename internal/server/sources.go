package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/pluginhost"
	"github.com/kinabcd/lorek/pkg/flaresolverr"
	"github.com/kinabcd/lorek/pkg/plugin"
)

// Settings of online sources. The source types, which name the plugin
// programs, come only from config.json: the API never returns or changes them.
// Values of password fields come back as keepPassword.

// testTimeout covers starting a plugin and its first request.
const testTimeout = 60 * time.Second

type sourceTypeInfo struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Settings []plugin.Field `json:"settings"`
	// Features are the optional methods of the plugin: suggest, fields.
	Features []string `json:"features,omitempty"`
	// Error says why the plugin could not be asked for its settings.
	Error string `json:"error,omitempty"`
}

// listSourceTypes asks every plugin for its settings, starting it if it has
// not answered before.
func (s *Server) listSourceTypes(w http.ResponseWriter, r *http.Request) {
	types := s.config().SourceTypes
	ids := slices.Sorted(maps.Keys(types))
	out := make([]sourceTypeInfo, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			t := sourceTypeInfo{ID: id, Name: types[id].Name, Settings: []plugin.Field{}}
			if h := s.hosts[id]; h == nil {
				t.Error = "not available until Lorek restarts"
			} else if info, err := h.Info(r.Context()); err != nil {
				t.Error = err.Error()
			} else {
				t.Settings = info.Settings
				t.Features = info.Features
				if t.Name == "" {
					t.Name = info.Name
				}
			}
			if t.Name == "" {
				t.Name = id
			}
			out[i] = t
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, out)
}

// secretFields returns the password fields of a type, from what its plugin
// said before; ok is false when it has not answered yet.
func (s *Server) secretFields(typ string) (secret map[string]bool, ok bool) {
	h := s.hosts[typ]
	if h == nil {
		return nil, false
	}
	info := h.CachedInfo()
	if info == nil {
		return nil, false
	}
	secret = map[string]bool{}
	for _, f := range info.Settings {
		if f.Type == plugin.FieldPassword {
			secret[f.Key] = true
		}
	}
	for _, k := range info.Secrets {
		secret[k] = true
	}
	return secret, true
}

// maskSources hides the values of password fields. While a plugin has not
// said which fields those are, every value of its sources is hidden.
func (s *Server) maskSources(list []config.Source) []config.Source {
	out := slices.Clone(list)
	for i, src := range out {
		secret, known := s.secretFields(src.Type)
		settings := maps.Clone(src.Settings)
		for k, v := range settings {
			if v != "" && (!known || secret[k]) {
				settings[k] = keepPassword
			}
		}
		out[i].Settings = settings
	}
	return out
}

func (s *Server) maskConfig(c config.Config) config.Config {
	c.SourceTypes = nil
	c.Sources = s.maskSources(c.Sources)
	return c
}

// unmask puts back the stored values of settings sent as keepPassword.
func unmask(list []config.Source, stored []config.Source) []config.Source {
	out := slices.Clone(list)
	for i, src := range out {
		settings := maps.Clone(src.Settings)
		for k, v := range settings {
			if v != keepPassword {
				continue
			}
			settings[k] = ""
			for _, o := range stored {
				if o.ID == src.ID && o.Type == src.Type {
					settings[k] = o.Settings[k]
				}
			}
		}
		out[i].Settings = settings
	}
	return out
}

// summarize tells the type of src and its settings that are not secret, or ""
// while its plugin has not said which those are.
func (s *Server) summarize(src config.Source) string {
	secret, known := s.secretFields(src.Type)
	if !known {
		return ""
	}
	info := s.hosts[src.Type].CachedInfo()
	name := s.config().SourceTypes[src.Type].Name
	if name == "" {
		name = info.Name
	}
	if name == "" {
		name = src.Type
	}
	parts := []string{name}
	for _, f := range info.Settings {
		v := strings.TrimSpace(src.Settings[f.Key])
		if v == "" || secret[f.Key] || f.Type == plugin.FieldBool {
			continue
		}
		for _, o := range f.Options {
			if f.Type == plugin.FieldSelect && o.Value == v {
				v = o.Label
				break
			}
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " ・ ")
}

// sameSettings returns the stored source whose type and settings are those of
// src, if there is one.
func sameSettings(src config.Source, stored []config.Source) (config.Source, bool) {
	for _, o := range stored {
		if o.ID == src.ID && o.Type == src.Type && maps.Equal(o.Settings, src.Settings) {
			return o, true
		}
	}
	return config.Source{}, false
}

// getSources lists the online sources without starting their plugins: until
// a plugin has run, all the settings of its sources come back hidden.
func (s *Server) getSources(w http.ResponseWriter, r *http.Request) {
	list := s.config().Sources
	writeJSON(w, http.StatusOK, s.maskSources(list))
}

// putSources replaces the list of online sources.
func (s *Server) putSources(w http.ResponseWriter, r *http.Request) {
	var list []config.Source
	if !decode(w, r, &list) {
		return
	}
	c := s.config()
	c.Sources = list
	if c.Sources == nil {
		c.Sources = []config.Source{}
	}
	if s.saveConfig(r.Context(), w, c) {
		writeJSON(w, http.StatusOK, s.maskSources(s.config().Sources))
	}
}

// checkRequired reports a required setting left empty, when the plugin is
// there to say which ones are required.
func (s *Server) checkRequired(ctx context.Context, src config.Source) error {
	h := s.hosts[src.Type]
	if h == nil {
		return nil
	}
	info, err := h.Info(ctx)
	if err != nil {
		return nil
	}
	for _, f := range info.Settings {
		if f.Required && strings.TrimSpace(src.Settings[f.Key]) == "" {
			return fmt.Errorf("source %s: %s is required", src.ID, f.Label)
		}
	}
	return nil
}

// testSource connects to a source that may not be saved yet.
func (s *Server) testSource(w http.ResponseWriter, r *http.Request) {
	var src config.Source
	if !decode(w, r, &src) {
		return
	}
	src = unmask([]config.Source{src}, s.config().Sources)[0]
	if err := src.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	h := s.hosts[src.Type]
	if h == nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown source type %q", src.Type))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	if err := s.checkRequired(ctx, src); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	catalogs, categories, err := h.Test(ctx, src.Settings)
	if err != nil {
		remoteFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"catalogs": catalogs, "categories": categories})
}

// testFlareSolverr tries a FlareSolverr address that may not be saved yet.
func (s *Server) testFlareSolverr(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &req) {
		return
	}
	u, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "位址需以 http:// 或 https:// 開頭")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	start := time.Now()
	agent, err := flaresolverr.New(u.String()).Check(ctx)
	if err != nil {
		msg := err.Error()
		var unreachable *url.Error
		switch {
		case errors.Is(err, flaresolverr.ErrNoPage):
			msg = "FlareSolverr 有回應，但它的瀏覽器開不了網頁，請檢查它的網路與 DNS"
		case errors.Is(err, context.DeadlineExceeded):
			msg = "FlareSolverr 太久沒有回應"
		case errors.As(err, &unreachable):
			msg = "連不上 FlareSolverr（" + unreachable.Err.Error() + "）"
		case !strings.HasSuffix(u.Path, "/v1"):
			msg = "位址要以 /v1 結尾（" + msg + "）"
		}
		writeError(w, http.StatusBadGateway, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"userAgent": agent, "ms": time.Since(start).Milliseconds()})
}

// settingsRequest is the settings form of a source as filled in so far.
// Source is the ID of the stored source it edits, if any, whose values sent
// as keepPassword are put back.
type settingsRequest struct {
	Source   string            `json:"source,omitempty"`
	Key      string            `json:"key,omitempty"`
	Query    string            `json:"query,omitempty"`
	Settings map[string]string `json:"settings"`
}

// settingsHost decodes a settingsRequest for the type in the path.
func (s *Server) settingsHost(w http.ResponseWriter, r *http.Request) (*settingsRequest, *pluginhost.Host, bool) {
	var req settingsRequest
	if !decode(w, r, &req) {
		return nil, nil, false
	}
	typ := r.PathValue("type")
	h := s.hosts[typ]
	if h == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown source type %q", typ))
		return nil, nil, false
	}
	req.Settings = unmask([]config.Source{{ID: req.Source, Type: typ, Settings: req.Settings}}, s.config().Sources)[0].Settings
	return &req, h, true
}

// suggestSetting asks a plugin for the values of a field that match what
// is typed.
func (s *Server) suggestSetting(w http.ResponseWriter, r *http.Request) {
	req, h, ok := s.settingsHost(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	opts, err := h.Suggest(ctx, req.Key, req.Query, req.Settings)
	if err != nil {
		remoteFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plugin.SuggestResult{Options: opts})
}

// settingFields asks a plugin for the fields that the settings filled in
// so far add.
func (s *Server) settingFields(w http.ResponseWriter, r *http.Request) {
	req, h, ok := s.settingsHost(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	fields, err := h.Fields(ctx, req.Settings)
	if err != nil {
		remoteFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plugin.FieldsResult{Fields: fields})
}

// saveConfig validates and stores c, putting back the settings sent as
// keepPassword and keeping the stored source types. It writes the error
// response and reports false on failure.
func (s *Server) saveConfig(ctx context.Context, w http.ResponseWriter, c config.Config) bool {
	// Outside the lock, since it may start plugins; those of sources whose
	// settings stay as they are need not run.
	stored := s.config().Sources
	c.Sources = unmask(c.Sources, stored)
	for i, src := range c.Sources {
		if old, ok := sameSettings(src, stored); ok {
			c.Sources[i].Summary = old.Summary
			continue
		}
		c.Sources[i].Summary = ""
		if err := s.checkRequired(ctx, src); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return false
		}
	}
	for i, src := range c.Sources {
		if src.Summary == "" {
			c.Sources[i].Summary = s.summarize(src)
		}
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	c.SourceTypes = s.cfg.SourceTypes
	if err := c.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	if err := config.Save(s.configPath(), c); err != nil {
		fail(w, err)
		return false
	}
	s.cfg = c
	setServices(s.hosts, c.FlareSolverr)
	s.setRemotes(c.Sources)
	return true
}
