// Command lorek-sources is Lorek's built-in source plugin. It serves several
// kinds of source; the setting "source" of each instance, picked on Lorek's
// settings page, says which. Lorek starts it as the command of a source type
// in config.json, for example
//
//	"sourceTypes": {"builtin": {"command": "/usr/lib/lorek/lorek-sources"}}
//
// and talks to it over the standard input and output, in the protocol of
// pkg/plugin.
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/kinabcd/lorek/pkg/plugin"
)

// Set by go tool make.
var (
	goversion = ""
	buildtime = ""
	buildtag  = "dev"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-version" {
		fmt.Printf("lorek-sources %s (built %s, %s)\n", buildtag, buildtime, goversion)
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: lorek-sources [-version]\nIt takes no source name: remove args from config.json and pick the source on Lorek's settings page.")
		os.Exit(2)
	}
	if err := plugin.Serve(builtin); err != nil {
		slog.Error("lorek-sources", "err", err)
		os.Exit(1)
	}
}
