// Package server serves the HTTP API, under /api/, and the embedded frontend.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/kinabcd/lorek/internal/config"
	"github.com/kinabcd/lorek/internal/library"
	"github.com/kinabcd/lorek/internal/pluginhost"
	"github.com/kinabcd/lorek/internal/source/local"
	"github.com/kinabcd/lorek/pkg/source"
	"github.com/kinabcd/lorek/web"
)

type Server struct {
	dataDir string
	lib     *library.Library
	src     source.Source

	cfgMu sync.Mutex
	cfg   config.Config

	rem    remotes
	hosts  map[string]*pluginhost.Host // source plugins by type
	dl     downloads
	cache  cacheState
	images images
	upd    updater
	hist   history
	hub    hub
	cancel context.CancelFunc

	handler http.Handler
}

// New returns a server for the data directory dataDir. The frontend is served
// from the embedded bundle, or from the directory in LOREK_UI when set.
func New(dataDir string, lib *library.Library, cfg config.Config) (*Server, error) {
	ui, dev, err := uiFS()
	if err != nil {
		return nil, err
	}
	s := &Server{dataDir: dataDir, lib: lib, src: local.New(lib), cfg: cfg, hosts: newHosts(cfg.SourceTypes, cfg.FlareSolverr)}
	s.setRemotes(cfg.Sources)
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.images.ctx = ctx
	s.startWorker(ctx)
	s.startUpdater(ctx)
	mux := http.NewServeMux()
	s.routes(mux)
	s.remoteRoutes(mux)
	s.updateRoutes(mux)
	s.onlineRoutes(mux)
	s.mergeRoutes(mux)
	s.linkRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	static, err := newStatic(ui, dev)
	if err != nil {
		return nil, err
	}
	mux.Handle("/", static)
	s.handler = mux
	return s, nil
}

// Close stops the downloads and waits for the running one to end.
func (s *Server) Close() {
	s.cancel()
	s.dl.mu.Lock()
	for _, j := range s.dl.jobs {
		j.cancel()
	}
	s.dl.mu.Unlock()
	s.dl.wg.Wait()
	s.images.wg.Wait()
	for _, h := range s.hosts {
		h.Close()
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) config() config.Config {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg
}

func (s *Server) configPath() string {
	return filepath.Join(s.dataDir, "config.json")
}

func uiFS() (fs.FS, bool, error) {
	if dir := os.Getenv("LOREK_UI"); dir != "" {
		slog.Info("serving UI from disk", "dir", dir)
		return os.DirFS(dir), true, nil
	}
	ui, err := fs.Sub(web.FS, "dist")
	return ui, false, err
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response", "err", err)
	}
}

// writeError writes {"error": msg}, the body of every failed API request.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail maps library and source errors to HTTP statuses.
func fail(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, library.ErrNotFound), errors.Is(err, source.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, library.ErrExists):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, library.ErrConflict):
		writeError(w, http.StatusPreconditionFailed, err.Error())
	case errors.Is(err, library.ErrInvalid), errors.Is(err, library.ErrWrongKind), errors.Is(err, source.ErrWrongKind), errors.Is(err, source.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "upload too large")
	default:
		slog.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
