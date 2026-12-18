// Command lorek-sources runs Lorek's built-in source plugins. The first
// argument picks the source; Lorek starts it as the command of a source type
// in config.json, for example
//
//	"sourceTypes": {"suwayomi": {"command": "/usr/lib/lorek/lorek-sources", "args": ["suwayomi"]}}
//
// and talks to it over the standard input and output (docs/source-plugin.md).
package main

import (
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"

	"github.com/kinabcd/lorek/internal/source/folder"
	"github.com/kinabcd/lorek/internal/source/suwayomi"
	"github.com/kinabcd/lorek/pkg/plugin"
)

// Set by go tool make.
var (
	goversion = ""
	buildtime = ""
	buildtag  = "dev"
)

// sources are the built-in plugins by the argument that picks them.
var sources = map[string]plugin.Plugin{
	"suwayomi": suwayomi.Plugin,
	"folder":   folder.Plugin,
}

func main() {
	names := slices.Sorted(maps.Keys(sources))
	if len(os.Args) > 1 && os.Args[1] == "-version" {
		fmt.Printf("lorek-sources %s (built %s, %s)\n", buildtag, buildtime, goversion)
		return
	}
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "usage: lorek-sources <source>\nsources: %v\n", names)
		os.Exit(2)
	}
	p, ok := sources[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "lorek-sources: unknown source %q; sources: %v\n", os.Args[1], names)
		os.Exit(2)
	}
	if err := plugin.Serve(p); err != nil {
		slog.Error("lorek-sources", "source", os.Args[1], "err", err)
		os.Exit(1)
	}
}
