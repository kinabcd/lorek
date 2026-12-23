package main

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/kinabcd/lorek/internal/source/folder"
	"github.com/kinabcd/lorek/internal/source/suwayomi"
	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// sourceKey is the setting that picks the source of an instance.
const sourceKey = "source"

// sources are the plugins by the value of sourceKey that picks them.
var sources = map[string]plugin.Plugin{
	"folder":   folder.Plugin,
	"suwayomi": suwayomi.Plugin,
}

// builtin serves all the sources as one plugin.
var builtin = plugin.Plugin{
	Name:     "內建來源",
	Settings: []plugin.Field{sourceField()},
	Fields: func(ctx context.Context, settings map[string]string) ([]plugin.Field, error) {
		p, err := pick(settings)
		if err != nil {
			return nil, err
		}
		return p.Settings, nil
	},
	Secrets: secrets(),
	Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
		p, err := pick(settings)
		if err != nil {
			return nil, err
		}
		return p.Open(ctx, instance, settings)
	},
}

// sourceField is the choice of the source; Fields gives the settings of the
// chosen one.
func sourceField() plugin.Field {
	f := plugin.Field{Key: sourceKey, Label: "來源種類", Type: plugin.FieldSelect, Required: true}
	for _, id := range slices.Sorted(maps.Keys(sources)) {
		f.Options = append(f.Options, plugin.Option{Value: id, Label: sources[id].Name})
	}
	return f
}

// secrets are the keys of the password fields of all sources, which Lorek
// has to know from the start to hide their values.
func secrets() []string {
	var keys []string
	for _, p := range sources {
		for _, f := range p.Settings {
			if f.Type == plugin.FieldPassword {
				keys = append(keys, f.Key)
			}
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func pick(settings map[string]string) (plugin.Plugin, error) {
	p, ok := sources[settings[sourceKey]]
	if !ok {
		return p, fmt.Errorf("%w: 不認得的來源種類 %q", source.ErrInvalid, settings[sourceKey])
	}
	return p, nil
}
