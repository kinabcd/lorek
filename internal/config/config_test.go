package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadMissingAndEmpty(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(filepath.Join(dir, "config.json"))
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("missing file: got %+v, %v", c, err)
	}
	path := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(path, []byte(" \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err = Load(path)
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("empty file: got %+v, %v", c, err)
	}
}

func TestLoadPartialKeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"comic":{"defaultDirection":"rtl"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Comic.DefaultDirection = "rtl"
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v, want %+v", c, want)
	}
}

func TestLoadInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, body := range []string{
		`{`,
		`{"version":2}`,
		`{"version":1,"comic":{"defaultViewMode":"scroll"}}`,
		`{"version":1,"flaresolverr":"localhost:8191"}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%s: expected error", body)
		}
	}
}

func TestSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	c := Default()
	c.Listen = ":9000"
	c.Theme = "sepia"
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("got %+v, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("leftover files: %v, %v", entries, err)
	}
	bad := c
	bad.Theme = "neon"
	if err := Save(path, bad); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestSources(t *testing.T) {
	ok := Source{ID: "home", Type: "suwayomi", Name: "家裡", Settings: map[string]string{"url": "http://localhost:4567"}}
	c := Default()
	c.SourceTypes = map[string]SourceType{"suwayomi": {Command: "/usr/bin/lorek-sources", Args: []string{"suwayomi"}}}
	c.Sources = []Source{ok, {ID: "nas-2", Type: "suwayomi", Name: "NAS"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.SourceTypes["suwayomi"].Idle() != DefaultIdleMinutes {
		t.Fatal("default idle time")
	}
	bad := []Source{
		{ID: "Home", Type: "suwayomi", Name: "x"},
		{ID: "local", Type: "suwayomi", Name: "x"},
		{ID: "a", Type: "other", Name: "x"},
		{ID: "a", Type: "suwayomi", Name: " "},
	}
	for _, b := range bad {
		c.Sources = []Source{b}
		if c.Validate() == nil {
			t.Errorf("%+v: want error", b)
		}
	}
	c.Sources = []Source{ok, ok}
	if c.Validate() == nil {
		t.Error("duplicate id accepted")
	}
	c.Sources = nil
	neg := -1
	for _, typ := range []map[string]SourceType{
		{"Bad": {Command: "x"}},
		{"x": {Command: " "}},
		{"x": {Command: "x", IdleMinutes: &neg}},
	} {
		c.SourceTypes = typ
		if c.Validate() == nil {
			t.Errorf("%+v: want error", typ)
		}
	}
}

func TestLegacyNovelTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"version":1,"novel":{"fontSize":20,"theme":"dark"}}`), 0o644)
	c, err := Load(path)
	if err != nil || c.Theme != "dark" || c.Novel.FontSize != 20 {
		t.Fatalf("got %+v, %v", c, err)
	}
	os.WriteFile(path, []byte(`{"version":1,"theme":"light","novel":{"theme":"dark"}}`), 0o644)
	if c, err := Load(path); err != nil || c.Theme != "light" {
		t.Fatalf("top-level theme not kept: %+v, %v", c, err)
	}
}
