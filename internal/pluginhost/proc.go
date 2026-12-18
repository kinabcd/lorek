package pluginhost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// stopWait is how long a plugin has to exit after shutdown before it is
// killed.
const stopWait = 5 * time.Second

// tailLines is how many lines of standard error are kept for error messages.
const tailLines = 5

// proc is one running plugin process.
type proc struct {
	typ     string
	cmd     *exec.Cmd
	started time.Time

	wmu   sync.Mutex
	stdin io.WriteCloser

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan plugin.Message
	tail    []string // last lines of standard error

	done chan struct{} // closed when the process has exited
	err  error         // why it exited; set before done is closed
}

func start(typ string, c Config) (*proc, error) {
	cmd := exec.Command(c.Command, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = os.Environ()
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	setProcAttr(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, &source.RemoteError{Msg: fmt.Sprintf("plugin %s: %v", typ, err)}
	}
	p := &proc{
		typ: typ, cmd: cmd, started: time.Now(), stdin: stdin,
		pending: map[int64]chan plugin.Message{}, done: make(chan struct{}),
	}
	slog.Info("plugin started", "type", typ, "pid", cmd.Process.Pid)
	var wg sync.WaitGroup
	wg.Go(func() { p.readStderr(stderr) })
	go func() {
		p.readStdout(stdout)
		wg.Wait()
		err := cmd.Wait()
		clean := err == nil
		p.mu.Lock()
		if err == nil {
			err = errors.New("exited")
		}
		if t := p.tail; len(t) > 0 {
			err = fmt.Errorf("%w: %s", err, t[len(t)-1])
		}
		p.err = &source.RemoteError{Msg: fmt.Sprintf("plugin %s %v", typ, err)}
		pending := p.pending
		p.pending = nil
		p.mu.Unlock()
		close(p.done)
		for _, ch := range pending {
			close(ch)
		}
		if clean {
			slog.Info("plugin stopped", "type", typ, "pid", cmd.Process.Pid)
		} else {
			slog.Warn("plugin stopped", "type", typ, "pid", cmd.Process.Pid, "err", err)
		}
	}()
	return p, nil
}

func (p *proc) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// readStdout delivers responses. Lines that are not JSON-RPC messages are
// logged and skipped, so stray output of a plugin does not break the
// protocol.
func (p *proc) readStdout(r io.Reader) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if t := bytes.TrimSpace(line); len(t) > 0 {
			p.dispatch(t)
		}
		if err != nil {
			return
		}
	}
}

func (p *proc) dispatch(line []byte) {
	var m plugin.Message
	if err := json.Unmarshal(line, &m); err != nil || m.JSONRPC != "2.0" {
		slog.Info("plugin output", "type", p.typ, "line", truncate(string(line)))
		return
	}
	if m.Method != "" {
		// Plugins do not send requests.
		if len(m.ID) > 0 {
			p.send(plugin.Message{JSONRPC: "2.0", ID: m.ID, Error: &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "unknown method " + m.Method}})
		}
		return
	}
	id, err := strconv.ParseInt(string(m.ID), 10, 64)
	if err != nil {
		return
	}
	p.mu.Lock()
	ch, ok := p.pending[id]
	delete(p.pending, id)
	p.mu.Unlock()
	if ok {
		ch <- m
	}
}

func (p *proc) readStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		slog.Info("plugin", "type", p.typ, "log", line)
		p.mu.Lock()
		p.tail = append(p.tail, truncate(line))
		if len(p.tail) > tailLines {
			p.tail = p.tail[1:]
		}
		p.mu.Unlock()
	}
}

func truncate(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

func (p *proc) send(m plugin.Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

func (p *proc) notify(method string, params any) {
	raw, _ := json.Marshal(params)
	p.send(plugin.Message{JSONRPC: "2.0", Method: method, Params: raw})
}

// call sends a request and decodes the result into out (when not nil).
// When ctx ends first, the plugin is told to cancel the request.
// markBackground adds "background": true to the params object raw.
func markBackground(raw json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw // not an object: leave it
	}
	m["background"] = json.RawMessage("true")
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

func (p *proc) call(ctx context.Context, method string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if source.IsBackground(ctx) {
		raw = markBackground(raw)
	}
	ch := make(chan plugin.Message, 1)
	p.mu.Lock()
	if p.pending == nil {
		p.mu.Unlock()
		<-p.done
		return p.err
	}
	p.nextID++
	id := p.nextID
	p.pending[id] = ch
	p.mu.Unlock()
	idRaw := json.RawMessage(strconv.FormatInt(id, 10))
	if err := p.send(plugin.Message{JSONRPC: "2.0", ID: idRaw, Method: method, Params: raw}); err != nil {
		p.forget(id)
		select {
		case <-p.done:
			return p.err
		case <-time.After(time.Second):
			return &source.RemoteError{Msg: fmt.Sprintf("plugin %s: %v", p.typ, err)}
		}
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return p.err
		}
		if m.Error != nil {
			return toError(m.Error)
		}
		if out != nil && len(m.Result) > 0 {
			if err := json.Unmarshal(m.Result, out); err != nil {
				return &source.RemoteError{Msg: fmt.Sprintf("plugin %s: bad %s result: %v", p.typ, method, err)}
			}
		}
		return nil
	case <-ctx.Done():
		p.forget(id)
		p.notify(plugin.MethodCancel, plugin.CancelParams{ID: idRaw})
		return ctx.Err()
	}
}

func (p *proc) forget(id int64) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

// stop asks the plugin to exit and kills it when it does not.
func (p *proc) stop() {
	p.notify(plugin.MethodShutdown, nil)
	p.wmu.Lock()
	p.stdin.Close()
	p.wmu.Unlock()
	select {
	case <-p.done:
	case <-time.After(stopWait):
		p.cmd.Process.Kill()
		<-p.done
	}
}

// toError maps a plugin error to the errors of package source. Failures the
// plugin does not classify count as failures of the remote side.
func toError(e *plugin.Error) error {
	switch e.Code {
	case plugin.CodeNotFound:
		return fmt.Errorf("%w: %s", source.ErrNotFound, e.Message)
	case plugin.CodeInvalid, plugin.CodeInvalidParams:
		return fmt.Errorf("%w: %s", source.ErrInvalid, e.Message)
	case plugin.CodeWrongKind:
		return fmt.Errorf("%w: %s", source.ErrWrongKind, e.Message)
	case plugin.CodeCancelled:
		return context.Canceled
	}
	return &source.RemoteError{Msg: e.Message}
}
