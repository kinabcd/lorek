// Command lorek serves the novel and comic bookshelf in a data directory.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/internal/server"
)

// Set by go tool make.
var (
	goversion = ""
	buildtime = ""
	buildtag  = "dev"
)

// logVersion is the version for the startup log. Preview builds all share the
// tag "preview", so their build time is added to tell them apart.
func logVersion() string {
	if buildtag == "preview" && buildtime != "" {
		return buildtag + " (" + buildtime + ")"
	}
	return buildtag
}

func main() {
	if err := run(); err != nil {
		slog.Error("lorek", "err", err)
		os.Exit(1)
	}
}

func run() error {
	dataDir := flag.String("data", "", "data directory (required)")
	listen := flag.String("listen", "", "listen address, overrides config.json")
	version := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *version {
		fmt.Printf("lorek %s (built %s, %s)\n", buildtag, buildtime, goversion)
		return nil
	}
	if *dataDir == "" {
		flag.Usage()
		return errors.New("-data is required")
	}
	dir, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "contents"), 0o755); err != nil {
		return err
	}
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Listen = *listen
	}

	lib, err := library.Open(filepath.Join(dir, "contents"))
	if err != nil {
		return err
	}
	defer lib.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	watching := make(chan struct{})
	go func() {
		lib.Watch(ctx)
		close(watching)
	}()
	defer func() {
		stop()
		<-watching
	}()

	srv, err := server.New(dir, lib, cfg)
	if err != nil {
		return err
	}
	// Runs after the HTTP server stopped: ends the running download.
	defer srv.Close()
	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		// cancelled on shutdown, which ends the SSE streams
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Listen, "data", dir, "version", logVersion())
		errc <- httpServer.ListenAndServe()
	}()
	select {
	case err := <-errc:
		stop()
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdownCtx)
}
