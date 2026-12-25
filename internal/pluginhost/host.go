// Package pluginhost runs source plugins, programs that speak the protocol
// of pkg/plugin, and serves each of their instances as a source.Online.
//
// A plugin process starts when one of its instances is first used. Each
// instance is opened on first use and closed after it has been idle for the
// configured time; when no instance is open any more, the process is
// stopped.
package pluginhost

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// startTimeout is how long a plugin has to answer initialize. Plugins on the
// JVM may take a few seconds.
const startTimeout = 30 * time.Second

// closeTimeout is how long close may take.
const closeTimeout = 10 * time.Second

// Config is how to run a plugin.
type Config struct {
	Command string
	Args    []string
	Env     map[string]string
	Dir     string
	// Idle is how long an instance stays open without requests; 0 keeps it
	// open, and the process running, until Close.
	Idle time.Duration
}

// Host runs the plugin of one source type.
type Host struct {
	typ string
	cfg Config

	startMu sync.Mutex // held while starting the process

	mu        sync.Mutex
	proc      *proc
	info      *plugin.InitializeResult
	inflight  int // requests in progress over all instances
	instances map[string]*Instance
	failures  int       // starts or early exits in a row
	retryAt   time.Time // no new start before this, after failures
	lastErr   error
	closed    bool
	tests     int
	services  *plugin.Services // sent in open; nil when none is set
}

func New(typ string, cfg Config) *Host {
	return &Host{typ: typ, cfg: cfg, instances: map[string]*Instance{}}
}

// Type is the source type this host runs.
func (h *Host) Type() string { return h.typ }

// Info returns what the plugin says about itself, starting it if it has not
// answered before.
func (h *Host) Info(ctx context.Context) (*plugin.InitializeResult, error) {
	h.mu.Lock()
	info := h.info
	h.mu.Unlock()
	if info != nil {
		return info, nil
	}
	h.mu.Lock()
	h.inflight++
	h.mu.Unlock()
	defer h.release(nil)
	if _, err := h.process(ctx); err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.info, nil
}

// CachedInfo returns the plugin's answer to initialize when it has given one.
func (h *Host) CachedInfo() *plugin.InitializeResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.info
}

// process returns the running process, starting one when needed. The caller
// must count itself in h.inflight, so that the process is not stopped under
// it.
func (h *Host) process(ctx context.Context) (*proc, error) {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	p, closed := h.proc, h.closed
	retryAt, lastErr := h.retryAt, h.lastErr
	h.mu.Unlock()
	if closed {
		return nil, &source.RemoteError{Msg: "plugin " + h.typ + ": closed"}
	}
	if p != nil && p.alive() {
		return p, nil
	}
	if time.Now().Before(retryAt) {
		return nil, &source.RemoteError{Msg: fmt.Sprintf("%v (retrying in %s)", lastErr, time.Until(retryAt).Round(time.Second))}
	}
	p, info, err := h.start()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		h.failed(err)
		return nil, err
	}
	h.proc, h.info = p, info
	h.failures = 0
	go h.watch(p)
	if h.cfg.Idle > 0 {
		// A process started only for Info stops after a while too.
		time.AfterFunc(h.cfg.Idle, func() { h.stopIfUnused(p) })
	}
	return p, nil
}

func (h *Host) start() (*proc, *plugin.InitializeResult, error) {
	p, err := start(h.typ, h.cfg)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	var info plugin.InitializeResult
	err = p.call(ctx, plugin.MethodInitialize, plugin.InitializeParams{Protocol: plugin.ProtocolVersion}, &info)
	if err == nil && info.Protocol != plugin.ProtocolVersion {
		err = fmt.Errorf("protocol %d, expected %d", info.Protocol, plugin.ProtocolVersion)
	}
	if err != nil {
		go p.stop()
		if ctx.Err() != nil {
			err = fmt.Errorf("no answer to initialize in %s", startTimeout)
		}
		if !source.IsRemote(err) {
			err = &source.RemoteError{Msg: fmt.Sprintf("plugin %s: %v", h.typ, err)}
		}
		return nil, nil, err
	}
	if info.Settings == nil {
		info.Settings = []plugin.Field{}
	}
	return p, &info, nil
}

// failed backs off after a failed start or an early exit. Callers hold h.mu.
func (h *Host) failed(err error) {
	h.failures++
	h.lastErr = err
	wait := min(time.Second<<min(h.failures-1, 6), time.Minute)
	h.retryAt = time.Now().Add(wait)
	slog.Warn("plugin failed", "type", h.typ, "err", err, "retry", wait)
}

// watch notes a process that exits on its own.
func (h *Host) watch(p *proc) {
	<-p.done
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.proc != p {
		return // stopped on purpose
	}
	h.proc = nil
	if time.Since(p.started) < 10*time.Second {
		h.failed(p.err)
	}
}

// stopIfUnused stops p when nothing uses it.
func (h *Host) stopIfUnused(p *proc) {
	h.mu.Lock()
	if h.proc != p || h.inflight > 0 {
		h.mu.Unlock()
		return
	}
	for _, in := range h.instances {
		if in.opened == p {
			h.mu.Unlock()
			return
		}
	}
	h.proc = nil
	h.mu.Unlock()
	go p.stop()
}

// Close stops the plugin. Its instances fail from then on.
func (h *Host) Close() {
	h.startMu.Lock()
	h.mu.Lock()
	h.closed = true
	p := h.proc
	h.proc = nil
	for _, in := range h.instances {
		in.stopTimer()
		in.opened = nil
	}
	h.mu.Unlock()
	h.startMu.Unlock()
	if p != nil {
		p.stop()
	}
}

// Instance returns the instance name, creating it, or updating the settings
// of an existing one: an open instance with other settings is opened again
// with the new ones on its next request.
func (h *Host) Instance(name, title string, settings map[string]string) *Instance {
	h.mu.Lock()
	defer h.mu.Unlock()
	in, ok := h.instances[name]
	if !ok {
		in = &Instance{h: h, name: name}
		h.instances[name] = in
	}
	// A removed instance that is still closing is used again, so that its
	// close cannot reach the plugin after the new open.
	in.removed = false
	in.info = source.Info{ID: name, Name: title, Online: true}
	if !maps.Equal(in.settings, settings) {
		in.settings = maps.Clone(settings)
		in.gen++
	}
	return in
}

// SetServices changes the services given to the plugin's instances: open
// instances are opened again with them on their next request.
func (h *Host) SetServices(svc plugin.Services) {
	var p *plugin.Services
	if svc != (plugin.Services{}) {
		p = &svc
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if (h.services == nil) == (p == nil) && (p == nil || *h.services == *p) {
		return
	}
	h.services = p
	for _, in := range h.instances {
		in.gen++
	}
}

// Remove closes the instance name and forgets it. Its requests in progress
// may finish; later ones fail.
func (h *Host) Remove(name string) {
	h.mu.Lock()
	in, ok := h.instances[name]
	if !ok || in.removed {
		h.mu.Unlock()
		return
	}
	in.removed = true
	in.stopTimer()
	busy := in.inflight > 0
	h.mu.Unlock()
	if !busy {
		go in.close()
	}
}

// Test opens a temporary instance with settings, lists its catalogs and
// closes it again.
func (h *Host) Test(ctx context.Context, settings map[string]string) (catalogs, categories int, err error) {
	h.mu.Lock()
	h.tests++
	name := "$test-" + strconv.Itoa(h.tests)
	h.mu.Unlock()
	in := h.Instance(name, name, settings)
	defer h.Remove(name)
	cats, cs, err := in.Catalogs(ctx)
	return len(cats), len(cs), err
}

// Suggest asks the plugin for the values of field key that match query,
// given the settings filled in so far (plugin.MethodSuggest).
func (h *Host) Suggest(ctx context.Context, key, query string, settings map[string]string) ([]plugin.Option, error) {
	var r plugin.SuggestResult
	if err := h.call(ctx, plugin.FeatureSuggest, plugin.SuggestParams{Key: key, Query: query, Settings: orEmptyMap(settings)}, &r); err != nil {
		return nil, err
	}
	if r.Options == nil {
		r.Options = []plugin.Option{}
	}
	return r.Options, nil
}

// Fields asks the plugin for the fields that settings add
// (plugin.MethodFields); none when it does not serve them.
func (h *Host) Fields(ctx context.Context, settings map[string]string) ([]plugin.Field, error) {
	var r plugin.FieldsResult
	if err := h.call(ctx, plugin.FeatureFields, plugin.FieldsParams{Settings: orEmptyMap(settings)}, &r); err != nil {
		return nil, err
	}
	// A password field not named in initialize would not be hidden: Lorek
	// knows the secrets of a type from there only.
	info, err := h.Info(ctx)
	if err != nil {
		return nil, err
	}
	fields := []plugin.Field{}
	for _, f := range r.Fields {
		if f.Type == plugin.FieldPassword && !slices.Contains(info.Secrets, f.Key) {
			f.Type = plugin.FieldText
		}
		fields = append(fields, f)
	}
	return fields, nil
}

// call sends a request that needs no instance: one of the optional features,
// which the plugin must have named in initialize.
func (h *Host) call(ctx context.Context, feature string, params, out any) error {
	info, err := h.Info(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(info.Features, feature) {
		return fmt.Errorf("%w: plugin %s does not serve %s", source.ErrInvalid, h.typ, feature)
	}
	h.mu.Lock()
	h.inflight++
	h.mu.Unlock()
	defer h.release(nil)
	p, err := h.process(ctx)
	if err != nil {
		return err
	}
	return p.call(ctx, feature, params, out)
}

func orEmptyMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// release ends a request of in (nil for one without an instance).
func (h *Host) release(in *Instance) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.inflight--
	if in == nil {
		return
	}
	in.inflight--
	if in.inflight > 0 {
		return
	}
	if in.removed {
		go in.close()
		return
	}
	in.idleLater()
}
