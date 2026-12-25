package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/source/suwayomi"
	"github.com/kinabcd/lorek/pkg/plugin"
)

// The test binary serves as the Suwayomi plugin when LOREK_TEST_PLUGIN is
// set, as lorek-sources does.
func TestMain(m *testing.M) {
	switch os.Getenv("LOREK_TEST_PLUGIN") {
	case "suwayomi":
		if err := plugin.Serve(suwayomi.Plugin); err != nil {
			os.Exit(1)
		}
		return
	case "novel":
		if err := plugin.Serve(fakeNovelPlugin); err != nil {
			os.Exit(1)
		}
		return
	case "comics":
		if err := plugin.Serve(fakeComicsPlugin); err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// testConfig is the default configuration with the suwayomi source type
// run by the test binary.
func testConfig(t *testing.T) config.Config {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.SourceTypes = map[string]config.SourceType{
		"suwayomi": {Command: exe, Args: []string{"-test.run=^$"}, Env: map[string]string{"LOREK_TEST_PLUGIN": "suwayomi"}},
		"novel":    {Command: exe, Args: []string{"-test.run=^$"}, Env: map[string]string{"LOREK_TEST_PLUGIN": "novel"}},
		"comics":   {Command: exe, Args: []string{"-test.run=^$"}, Env: map[string]string{"LOREK_TEST_PLUGIN": "comics"}},
	}
	return c
}

// suwa is a Suwayomi source at url, with the fake server's account when
// auth is set.
func suwa(id, name, url string, auth bool) config.Source {
	s := config.Source{ID: id, Type: "suwayomi", Name: name, Settings: map[string]string{"url": url}}
	if auth {
		s.Settings["username"] = "me"
		s.Settings["password"] = "secret"
	}
	return s
}

func TestSourceTypesStayPrivate(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)

	var types []sourceTypeInfo
	e.json("GET", "/api/source-types", nil, &types)
	if len(types) != 3 || types[2].ID != "suwayomi" || types[2].Name != "Suwayomi" || types[2].Error != "" || len(types[2].Settings) != 3 || types[0].Name != "FakeComics" || types[1].Name != "FakeNovel" {
		t.Fatalf("types %+v", types)
	}

	// The commands never reach the browser, and a body cannot change them.
	var raw map[string]any
	e.json("GET", "/api/config", nil, &raw)
	if _, ok := raw["sourceTypes"]; ok {
		t.Fatalf("config leaks sourceTypes: %v", raw)
	}
	raw["sourceTypes"] = map[string]any{"suwayomi": map[string]any{"command": "/bin/sh"}, "evil": map[string]any{"command": "/bin/sh"}}
	if resp := e.json("PUT", "/api/config", raw, nil); resp.StatusCode != 200 {
		t.Fatalf("put config: %d", resp.StatusCode)
	}
	stored, _ := config.Load(filepath.Join(e.data, "config.json"))
	if len(stored.SourceTypes) != 3 || stored.SourceTypes["suwayomi"].Command == "/bin/sh" || stored.SourceTypes["evil"].Command != "" {
		t.Fatalf("source types changed: %+v", stored.SourceTypes)
	}

	// A required setting must be there; unknown types are refused.
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "a", Type: "suwayomi", Name: "a"}}, nil); resp.StatusCode != 400 {
		t.Fatalf("missing url: %d", resp.StatusCode)
	}
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "a", Type: "evil", Name: "a"}}, nil); resp.StatusCode != 400 {
		t.Fatalf("unknown type: %d", resp.StatusCode)
	}
	// Non-secret settings come back as they are.
	var srcs []config.Source
	e.json("PUT", "/api/sources", []config.Source{suwa("home", "家裡", fake.URL, true)}, &srcs)
	if s := srcs[0].Settings; s["url"] != fake.URL || s["username"] != "me" || s["password"] != keepPassword {
		t.Fatalf("settings %+v", s)
	}
}

// A plugin may suggest the values of a field and add fields as the settings
// are filled in.
func TestSettingsSuggestAndFields(t *testing.T) {
	e := newEnv(t)
	var types []sourceTypeInfo
	e.json("GET", "/api/source-types", nil, &types)
	if types[0].ID != "comics" || !slices.Equal(types[0].Features, []string{"suggest", "fields"}) || types[2].Features != nil {
		t.Fatalf("types %+v", types)
	}

	var sug plugin.SuggestResult
	if resp := e.json("POST", "/api/source-types/comics/suggest", settingsRequest{Key: "books", Query: "三"}, &sug); resp.StatusCode != 200 {
		t.Fatalf("suggest: %d", resp.StatusCode)
	}
	if len(sug.Options) != 1 || sug.Options[0].Value != "3" || sug.Options[0].Detail != "多一本" {
		t.Fatalf("options %+v", sug.Options)
	}

	var fr plugin.FieldsResult
	e.json("POST", "/api/source-types/comics/fields", settingsRequest{Settings: map[string]string{"books": "2"}}, &fr)
	if fr.Fields == nil || len(fr.Fields) != 0 {
		t.Fatalf("fields for two books %+v", fr.Fields)
	}
	e.json("POST", "/api/source-types/comics/fields", settingsRequest{Settings: map[string]string{"books": "3"}}, &fr)
	if len(fr.Fields) != 3 || fr.Fields[0].Type != plugin.FieldSelect || len(fr.Fields[0].Options) != 2 {
		t.Fatalf("fields for three books %+v", fr.Fields)
	}
	// Lorek hides only the password fields it knows from initialize.
	if fr.Fields[1].Type != plugin.FieldText || fr.Fields[2].Type != plugin.FieldPassword {
		t.Fatalf("added password fields %+v", fr.Fields[1:])
	}

	// The values of other fields reach open as they are.
	if resp := e.json("PUT", "/api/sources", []config.Source{{ID: "cm", Type: "comics", Name: "漫畫站", Settings: map[string]string{"books": "3", "pref.order": "old", "pref.login": "hunter2"}}}, nil); resp.StatusCode != 200 {
		t.Fatalf("save: %d", resp.StatusCode)
	}
	var list []config.Source
	e.json("GET", "/api/sources", nil, &list)
	if list[0].Settings["pref.order"] != "old" || list[0].Settings["pref.login"] != keepPassword {
		t.Fatalf("saved %+v", list[0].Settings)
	}
	// Saving the hidden value keeps the stored one.
	if resp := e.json("PUT", "/api/sources", list, nil); resp.StatusCode != 200 {
		t.Fatalf("save again: %d", resp.StatusCode)
	}
	if v := e.s.config().Sources[0].Settings["pref.login"]; v != "hunter2" {
		t.Fatalf("stored login %q", v)
	}

	if resp := e.json("POST", "/api/source-types/suwayomi/suggest", settingsRequest{Key: "url"}, nil); resp.StatusCode != 400 {
		t.Fatalf("suggest of a plugin without it: %d", resp.StatusCode)
	}
	if resp := e.json("POST", "/api/source-types/nope/fields", settingsRequest{}, nil); resp.StatusCode != 404 {
		t.Fatalf("unknown type: %d", resp.StatusCode)
	}
}

// The list of sources comes from config.json alone: after a restart, showing
// it, removing a source or saving other settings starts no plugin.
func TestSourceSummary(t *testing.T) {
	e := newEnv(t)
	fake := fakeSuwayomi(t)
	src := []config.Source{suwa("home", "家裡", fake.URL, true), suwa("nas", "NAS", fake.URL, false)}
	src[0].Summary = "made up"
	if resp := e.json("PUT", "/api/sources", src, nil); resp.StatusCode != 200 {
		t.Fatalf("save: %d", resp.StatusCode)
	}
	want := "Suwayomi ・ " + fake.URL + " ・ me"
	file := filepath.Join(e.data, "config.json")
	stored, _ := config.Load(file)
	if got := stored.Sources[0].Summary; got != want {
		t.Fatalf("stored summary %q, want %q", got, want)
	}

	// One saved without a summary gets it with the next save of any source.
	stored.Sources[1].Summary = ""
	if err := config.Save(file, stored); err != nil {
		t.Fatal(err)
	}
	restart(t, e)
	idle := func(what string) {
		t.Helper()
		for id, h := range e.s.hosts {
			if h.CachedInfo() != nil {
				t.Fatalf("%s started plugin %s", what, id)
			}
		}
	}
	var list []config.Source
	e.json("GET", "/api/sources", nil, &list)
	idle("listing")
	if list[0].Summary != want || list[0].Settings["url"] != keepPassword || list[0].Settings["password"] != keepPassword {
		t.Fatalf("listed %+v", list[0])
	}
	list[0].Name = "新名字"
	if resp := e.json("PUT", "/api/sources", list, &list); resp.StatusCode != 200 {
		t.Fatalf("rename: %d", resp.StatusCode)
	}
	if resp := e.json("PUT", "/api/config", map[string]any{"novel": stored.Novel, "comic": stored.Comic, "listen": stored.Listen, "maxUploadMB": 512}, nil); resp.StatusCode != 200 {
		t.Fatalf("other settings: %d", resp.StatusCode)
	}
	idle("saving without changed settings")
	stored, _ = config.Load(file)
	if s := stored.Sources[0]; s.Name != "新名字" || s.Summary != want || s.Settings["password"] != "secret" || s.Settings["url"] != fake.URL {
		t.Fatalf("stored %+v", s)
	}

	list[0].Settings["username"] = "you"
	if resp := e.json("PUT", "/api/sources", []config.Source{list[1], list[0]}, nil); resp.StatusCode != 200 {
		t.Fatalf("edit: %d", resp.StatusCode)
	}
	stored, _ = config.Load(file)
	if a, b := stored.Sources[1].Summary, stored.Sources[0].Summary; a != "Suwayomi ・ "+fake.URL+" ・ you" || b != "Suwayomi ・ "+fake.URL {
		t.Fatalf("summaries %q %q", a, b)
	}
}
