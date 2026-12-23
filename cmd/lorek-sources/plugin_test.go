package main

import (
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// Picking a source gives its settings, whose passwords Lorek is told to hide.
func TestSettings(t *testing.T) {
	if len(builtin.Settings) != 1 {
		t.Fatalf("settings %+v", builtin.Settings)
	}
	if f := builtin.Settings[0]; f.Key != sourceKey || f.Type != plugin.FieldSelect || !f.Required || len(f.Options) != len(sources) {
		t.Fatalf("source field %+v", f)
	}
	for id, p := range sources {
		fields, err := builtin.Fields(t.Context(), map[string]string{sourceKey: id})
		if err != nil || len(fields) != len(p.Settings) {
			t.Fatalf("%s: fields %+v %v", id, fields, err)
		}
		for _, f := range fields {
			if f.Key == sourceKey {
				t.Errorf("%s: field %q is taken", id, f.Key)
			}
			if secret := slices.Contains(builtin.Secrets, f.Key); secret != (f.Type == plugin.FieldPassword) {
				t.Errorf("%s: field %+v, secret %v", id, f, secret)
			}
		}
	}
}

func TestOpen(t *testing.T) {
	for _, s := range []map[string]string{
		{sourceKey: "folder", "path": t.TempDir()},
		{sourceKey: "suwayomi"}, // the form leaves out a default not changed
	} {
		in, err := builtin.Open(t.Context(), "a", s)
		if err != nil {
			t.Errorf("open %v: %v", s, err)
		}
		if c, ok := in.(io.Closer); ok {
			c.Close()
		}
	}
	for _, s := range []map[string]string{nil, {sourceKey: "nope"}, {sourceKey: "folder"}, {sourceKey: "suwayomi", "url": "x"}} {
		if _, err := builtin.Open(t.Context(), "a", s); !errors.Is(err, source.ErrInvalid) {
			t.Errorf("open %v: %v", s, err)
		}
	}
	if _, err := builtin.Fields(t.Context(), nil); !errors.Is(err, source.ErrInvalid) {
		t.Errorf("fields: %v", err)
	}
}
