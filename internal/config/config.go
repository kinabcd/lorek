// Package config reads and writes <data>/config.json, the settings of the
// server and the defaults of the readers.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/kinabcd/lorek/internal/fsutil"
)

const Version = 1

type Config struct {
	Version     int    `json:"version"`
	Listen      string `json:"listen"`
	MaxUploadMB int    `json:"maxUploadMB"`
	// Theme is the colours of the whole site: auto (as the system), light,
	// dark or sepia.
	Theme string `json:"theme"`
	Novel Novel  `json:"novel"`
	Comic Comic  `json:"comic"`
	// SourceTypes are the source plugins, by type ID. Only this file sets
	// them: the HTTP API neither returns nor changes them, since they name
	// programs to run.
	SourceTypes map[string]SourceType `json:"sourceTypes,omitempty"`
	// Sources are the online sources shown on the explore page.
	Sources []Source `json:"sources"`
	// AutoUpdateHours is how often series downloaded from online sources are
	// checked for new chapters, which are then downloaded; 0 turns it off.
	AutoUpdateHours int `json:"autoUpdateHours"`
	// FlareSolverr is the address of a FlareSolverr endpoint, such as
	// http://localhost:8191/v1, offered to every source plugin for sites
	// behind a Cloudflare challenge; empty for none.
	FlareSolverr string `json:"flaresolverr,omitempty"`
	// OnlineCacheMB is how much the pages and illustrations read online
	// may take, kept so that downloading them later does not fetch them
	// again; 0 keeps none.
	OnlineCacheMB int `json:"onlineCacheMB"`
	// Shelf holds the bookshelf's defaults.
	Shelf Shelf `json:"shelf"`
}

// Shelf is how the bookshelf starts out.
type Shelf struct {
	// IncludeTags are tags a series must all have to be shown;
	// ExcludeTags are tags that hide a series having any of them.
	IncludeTags []string `json:"includeTags"`
	ExcludeTags []string `json:"excludeTags"`
}

// SourceType is a source plugin: a program that serves online sources over
// its standard input and output, in the protocol of pkg/plugin.
type SourceType struct {
	// Name is shown when adding a source; the plugin's own name when empty.
	Name    string            `json:"name,omitempty"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Dir     string            `json:"dir,omitempty"`
	// IdleMinutes is how long a source stays open in the plugin without
	// use; the plugin stops when none is open. 0 keeps them open. Default 10.
	IdleMinutes *int `json:"idleMinutes,omitempty"`
}

// DefaultIdleMinutes is the idle time of a type without idleMinutes.
const DefaultIdleMinutes = 10

// Idle returns the idle time in minutes.
func (t SourceType) Idle() int {
	if t.IdleMinutes == nil {
		return DefaultIdleMinutes
	}
	return *t.IdleMinutes
}

// Source is one online source: a set of settings of a source type, such as
// the address of a Suwayomi server.
type Source struct {
	// ID names the source in URLs and in data/online/<id>/.
	ID   string `json:"id"`
	Type string `json:"type"` // a key of Config.SourceTypes
	Name string `json:"name"`
	// Settings are the values of the fields the plugin asks for.
	Settings map[string]string `json:"settings,omitempty"`
	// Summary tells the type and the settings that are not secret, for the
	// list of sources. Lorek writes it when the settings are saved, so that
	// showing the list does not take the plugin.
	Summary string `json:"summary,omitempty"`
	// Tags are added, besides those of the source, to every series put
	// on the bookshelf from this source.
	Tags []string `json:"tags,omitempty"`
	// NoAutoUpdate turns automatic updates off by default for the series
	// put on the bookshelf from this source, for sources whose works seldom
	// change. Series already there keep their own setting.
	NoAutoUpdate bool `json:"noAutoUpdate,omitempty"`
	// NoAutoDownload has their updates only refresh the chapter list by
	// default, not download new chapters.
	NoAutoDownload bool `json:"noAutoDownload,omitempty"`
}

type Novel struct {
	FontSize   float64 `json:"fontSize"`
	LineHeight float64 `json:"lineHeight"`
	MaxWidth   float64 `json:"maxWidth"`
}

type Comic struct {
	DefaultViewMode   string `json:"defaultViewMode"`
	DefaultDirection  string `json:"defaultDirection"`
	SinglePreload     int    `json:"singlePreload"`
	WebtoonKeepBefore int    `json:"webtoonKeepBefore"`
	WebtoonKeepAfter  int    `json:"webtoonKeepAfter"`
	WebtoonMaxWidth   int    `json:"webtoonMaxWidth"`
}

func Default() Config {
	return Config{
		Version:     Version,
		Listen:      "127.0.0.1:8080",
		MaxUploadMB: 1024,
		Theme:       "auto",
		Novel: Novel{
			FontSize:   18,
			LineHeight: 1.8,
			MaxWidth:   42,
		},
		Comic: Comic{
			DefaultViewMode:   "single",
			DefaultDirection:  "ltr",
			SinglePreload:     2,
			WebtoonKeepBefore: 3,
			WebtoonKeepAfter:  5,
			WebtoonMaxWidth:   800,
		},
		Sources:         []Source{},
		AutoUpdateHours: 6,
		OnlineCacheMB:   1024,
		Shelf:           Shelf{IncludeTags: []string{}, ExcludeTags: []string{}},
	}
}

// Load reads path. A missing or empty file yields the defaults. Fields absent
// from the file keep their default values.
func Load(path string) (Config, error) {
	c := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return c, nil
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return Default(), fmt.Errorf("parse %s: %w", path, err)
	}
	// A file without a theme may have one under novel, which then counts.
	var legacy struct {
		Theme *string `json:"theme"`
		Novel struct {
			Theme string `json:"theme"`
		} `json:"novel"`
	}
	if json.Unmarshal(data, &legacy) == nil && legacy.Theme == nil && legacy.Novel.Theme != "" {
		c.Theme = legacy.Novel.Theme
	}
	if c.Sources == nil {
		c.Sources = []Source{}
	}
	c.Shelf.normalize()
	if err := c.Validate(); err != nil {
		return Default(), fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save writes c to path atomically.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c.Version = Version
	c.Shelf.normalize()
	return fsutil.WriteJSON(path, c)
}

func (s *Shelf) normalize() {
	s.IncludeTags = cleanTags(s.IncludeTags)
	s.ExcludeTags = cleanTags(s.ExcludeTags)
}

// cleanTags trims tags and drops empty and repeated ones.
func cleanTags(tags []string) []string {
	out := []string{}
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func (c Config) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("unsupported version %d", c.Version)
	}
	if c.AutoUpdateHours < 0 || c.AutoUpdateHours > 24*30 {
		return errors.New("autoUpdateHours must be between 0 and 720")
	}
	if c.OnlineCacheMB < 0 {
		return errors.New("onlineCacheMB must not be negative")
	}
	if c.MaxUploadMB <= 0 {
		return errors.New("maxUploadMB must be positive")
	}
	if c.Novel.FontSize <= 0 || c.Novel.LineHeight <= 0 || c.Novel.MaxWidth <= 0 {
		return errors.New("novel sizes must be positive")
	}
	switch c.Theme {
	case "auto", "light", "dark", "sepia":
	default:
		return fmt.Errorf("unknown theme %q", c.Theme)
	}
	switch c.Comic.DefaultViewMode {
	case "single", "webtoon":
	default:
		return fmt.Errorf("unknown comic.defaultViewMode %q", c.Comic.DefaultViewMode)
	}
	switch c.Comic.DefaultDirection {
	case "ltr", "rtl":
	default:
		return fmt.Errorf("unknown comic.defaultDirection %q", c.Comic.DefaultDirection)
	}
	if c.Comic.SinglePreload < 0 || c.Comic.WebtoonKeepBefore < 0 || c.Comic.WebtoonKeepAfter < 0 {
		return errors.New("comic preload counts must not be negative")
	}
	if c.Comic.WebtoonMaxWidth <= 0 {
		return errors.New("comic.webtoonMaxWidth must be positive")
	}
	if c.FlareSolverr != "" {
		u, err := url.Parse(c.FlareSolverr)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("flaresolverr %q must be an http(s) address", c.FlareSolverr)
		}
	}
	for id, t := range c.SourceTypes {
		if !sourceID.MatchString(id) {
			return fmt.Errorf("source type %q must be 1-32 lowercase letters, digits or '-'", id)
		}
		if strings.TrimSpace(t.Command) == "" {
			return fmt.Errorf("source type %s: command is empty", id)
		}
		if t.Idle() < 0 {
			return fmt.Errorf("source type %s: idleMinutes must not be negative", id)
		}
	}
	seen := map[string]bool{}
	for _, src := range c.Sources {
		if err := src.Validate(); err != nil {
			return err
		}
		if _, ok := c.SourceTypes[src.Type]; !ok {
			return fmt.Errorf("source %s: unknown type %q (not in sourceTypes of config.json)", src.ID, src.Type)
		}
		if seen[src.ID] {
			return fmt.Errorf("duplicate source id %q", src.ID)
		}
		seen[src.ID] = true
	}
	return nil
}

var sourceID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Validate checks one source entry.
func (s Source) Validate() error {
	if !sourceID.MatchString(s.ID) || s.ID == "local" {
		return fmt.Errorf("source id %q must be 1-32 lowercase letters, digits or '-', and not \"local\"", s.ID)
	}
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("source %s: name is empty", s.ID)
	}
	return nil
}
