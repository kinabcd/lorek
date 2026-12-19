package server

import (
	"os"
	"path/filepath"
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
