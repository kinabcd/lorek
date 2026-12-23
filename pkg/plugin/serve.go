package plugin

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
	"strings"
	"sync"

	"github.com/kinabcd/lorek/pkg/source"
)

// Plugin describes a source plugin written in Go.
type Plugin struct {
	Name     string
	Settings []Field
	// Open starts an instance with its settings. When the instance also
	// implements io.Closer, Close is called when Lorek closes it.
	Open func(ctx context.Context, instance string, settings map[string]string) (source.Online, error)
	// Suggest, when set, suggests values of a field marked Suggest.
	Suggest func(ctx context.Context, key, query string, settings map[string]string) ([]Option, error)
	// Fields, when set, gives the fields that the settings filled in so
	// far add.
	Fields func(ctx context.Context, settings map[string]string) ([]Field, error)
	// Secrets are the keys of the password fields that Fields may add.
	Secrets []string
}

// Locator may be implemented by an instance whose images Lorek can download
// itself: cover and page then answer with an address instead of the bytes.
type Locator interface {
	CoverBlob(ctx context.Context, seriesID string) (*Blob, error)
	PageBlob(ctx context.Context, seriesID, bookID, unitID string, index int) (*Blob, error)
}

// AssetLocator is Locator for asset.
type AssetLocator interface {
	AssetBlob(ctx context.Context, seriesID, bookID, unitID, path string) (*Blob, error)
}

// Serve runs p on the standard input and output until Lorek sends shutdown
// or closes the input. Anything else the program prints to os.Stdout goes to
// the standard error instead, so it cannot break the protocol.
func Serve(p Plugin) error {
	out := os.Stdout
	os.Stdout = os.Stderr
	return ServeIO(context.Background(), p, os.Stdin, out)
}

// ServeIO runs p on r and w.
func ServeIO(ctx context.Context, p Plugin, r io.Reader, w io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{p: p, w: w, instances: map[string]source.Online{}, running: map[string]context.CancelFunc{}}
	defer s.closeAll()
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if s.handle(ctx, line) {
				break
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	cancel()
	s.wg.Wait()
	return nil
}

type server struct {
	p  Plugin
	wg sync.WaitGroup

	wmu sync.Mutex
	w   io.Writer

	mu        sync.Mutex
	instances map[string]source.Online
	running   map[string]context.CancelFunc // by request ID
}

// handle dispatches one message; it reports true for shutdown.
func (s *server) handle(ctx context.Context, line []byte) bool {
	var m Message
	if err := json.Unmarshal(line, &m); err != nil || m.Method == "" {
		slog.Warn("plugin: bad message", "line", string(line))
		if err != nil {
			s.reply(nil, nil, &Error{CodeParseError, "parse error"})
		}
		return false
	}
	switch m.Method {
	case MethodShutdown:
		return true
	case MethodCancel:
		var c CancelParams
		if json.Unmarshal(m.Params, &c) == nil {
			s.mu.Lock()
			if stop, ok := s.running[string(c.ID)]; ok {
				stop()
			}
			s.mu.Unlock()
		}
		return false
	}
	if len(m.ID) == 0 {
		return false // unknown notification
	}
	rctx, stop := context.WithCancel(ctx)
	var bg BackgroundParams
	if json.Unmarshal(m.Params, &bg) == nil && bg.Background {
		rctx = source.WithBackground(rctx)
	}
	key := string(m.ID)
	s.mu.Lock()
	s.running[key] = stop
	s.mu.Unlock()
	s.wg.Go(func() {
		defer func() {
			s.mu.Lock()
			delete(s.running, key)
			s.mu.Unlock()
			stop()
		}()
		result, err := s.call(rctx, m.Method, m.Params)
		if err != nil {
			s.reply(m.ID, nil, toError(err))
			return
		}
		s.reply(m.ID, result, nil)
	})
	return false
}

func (s *server) reply(id json.RawMessage, result any, e *Error) {
	if id == nil {
		id = json.RawMessage("null")
	}
	m := Message{JSONRPC: "2.0", ID: id, Error: e}
	if e == nil {
		b, err := json.Marshal(result)
		if err != nil {
			m.Error = &Error{CodeInternal, err.Error()}
		} else {
			m.Result = b
		}
	}
	b, _ := json.Marshal(m)
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.w.Write(append(b, '\n'))
}

// toError maps the errors of package source to error codes.
func toError(err error) *Error {
	code := CodeInternal
	switch {
	case errors.Is(err, context.Canceled):
		code = CodeCancelled
	case errors.Is(err, source.ErrNotFound):
		code = CodeNotFound
	case errors.Is(err, source.ErrInvalid):
		code = CodeInvalid
	case errors.Is(err, source.ErrWrongKind):
		code = CodeWrongKind
	case source.IsRemote(err):
		code = CodeRemote
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	// Lorek puts the sentinel back in front of the message.
	msg := err.Error()
	for _, s := range []error{source.ErrNotFound, source.ErrInvalid, source.ErrWrongKind} {
		msg = strings.TrimPrefix(msg, s.Error()+": ")
	}
	return &Error{code, msg}
}

func badParams(err error) error {
	return &Error{CodeInvalidParams, "invalid params: " + err.Error()}
}

func (s *server) instance(name string) (source.Online, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.instances[name]
	if !ok {
		return nil, &Error{CodeNotOpen, fmt.Sprintf("instance %q is not open", name)}
	}
	return in, nil
}

func (s *server) closeAll() {
	s.mu.Lock()
	list := s.instances
	s.instances = map[string]source.Online{}
	s.mu.Unlock()
	for _, in := range list {
		closeInstance(in)
	}
}

func closeInstance(in source.Online) {
	if c, ok := in.(io.Closer); ok {
		c.Close()
	}
}

// decode reads the params of a request about an instance and returns that
// instance.
func decode[T any](s *server, raw json.RawMessage, instance func(*T) string) (*T, source.Online, error) {
	p := new(T)
	if err := json.Unmarshal(raw, p); err != nil {
		return nil, nil, badParams(err)
	}
	in, err := s.instance(instance(p))
	return p, in, err
}

func (s *server) call(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case MethodInitialize:
		var p InitializeParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, badParams(err)
		}
		settings := s.p.Settings
		if settings == nil {
			settings = []Field{}
		}
		var features []string
		if s.p.Suggest != nil {
			features = append(features, FeatureSuggest)
		}
		if s.p.Fields != nil {
			features = append(features, FeatureFields)
		}
		return InitializeResult{Protocol: ProtocolVersion, Name: s.p.Name, Settings: settings, Features: features, Secrets: s.p.Secrets}, nil

	case MethodSuggest:
		var p SuggestParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, badParams(err)
		}
		if s.p.Suggest == nil {
			break
		}
		opts, err := s.p.Suggest(ctx, p.Key, p.Query, p.Settings)
		if err != nil {
			return nil, err
		}
		return SuggestResult{orEmpty(opts)}, nil

	case MethodFields:
		var p FieldsParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, badParams(err)
		}
		if s.p.Fields == nil {
			break
		}
		fields, err := s.p.Fields(ctx, p.Settings)
		if err != nil {
			return nil, err
		}
		return FieldsResult{orEmpty(fields)}, nil

	case MethodOpen:
		var p OpenParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, badParams(err)
		}
		var svc Services
		if p.Services != nil {
			svc = *p.Services
		}
		in, err := s.p.Open(context.WithValue(ctx, servicesKey{}, svc), p.Instance, p.Settings)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		old := s.instances[p.Instance]
		s.instances[p.Instance] = in
		s.mu.Unlock()
		if old != nil {
			closeInstance(old)
		}
		return nil, nil

	case MethodClose:
		var p InstanceParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, badParams(err)
		}
		s.mu.Lock()
		old := s.instances[p.Instance]
		delete(s.instances, p.Instance)
		s.mu.Unlock()
		if old != nil {
			closeInstance(old)
		}
		return nil, nil

	case MethodCatalogs:
		_, in, err := decode(s, raw, func(p *InstanceParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		cats, categories, err := in.Catalogs(ctx)
		if err != nil {
			return nil, err
		}
		return CatalogsResult{orEmpty(cats), orEmpty(categories)}, nil

	case MethodBrowse:
		p, in, err := decode(s, raw, func(p *BrowseParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		items, more, err := in.Browse(ctx, source.BrowseRequest{Mode: p.Mode, Catalog: p.Catalog, Category: p.Category, Query: p.Query, Page: p.Page})
		if err != nil {
			return nil, err
		}
		return BrowseResult{orEmpty(items), more}, nil

	case MethodSeries:
		p, in, err := decode(s, raw, func(p *SeriesParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		return in.Series(ctx, p.Series)

	case MethodRefresh:
		p, in, err := decode(s, raw, func(p *SeriesParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		return nil, in.Refresh(ctx, p.Series)

	case MethodArticle:
		p, in, err := decode(s, raw, func(p *UnitParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		md, err := in.Article(ctx, p.Series, p.Book, p.Unit)
		if err != nil {
			return nil, err
		}
		return ArticleResult{md}, nil

	case MethodPages:
		p, in, err := decode(s, raw, func(p *UnitParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		pages, err := in.Pages(ctx, p.Series, p.Book, p.Unit)
		if err != nil {
			return nil, err
		}
		return PagesResult{orEmpty(pages)}, nil

	case MethodCover:
		p, in, err := decode(s, raw, func(p *SeriesParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		if l, ok := in.(Locator); ok {
			return l.CoverBlob(ctx, p.Series)
		}
		return readBlob(in.Cover(ctx, p.Series))

	case MethodPage:
		p, in, err := decode(s, raw, func(p *PageParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		if l, ok := in.(Locator); ok {
			return l.PageBlob(ctx, p.Series, p.Book, p.Unit, p.Index)
		}
		return readBlob(in.OpenPage(ctx, p.Series, p.Book, p.Unit, p.Index))

	case MethodAsset:
		p, in, err := decode(s, raw, func(p *AssetParams) string { return p.Instance })
		if err != nil {
			return nil, err
		}
		if l, ok := in.(AssetLocator); ok {
			return l.AssetBlob(ctx, p.Series, p.Book, p.Unit, p.Path)
		}
		return readBlob(in.Asset(ctx, p.Series, p.Book, p.Unit, p.Path))
	}
	return nil, &Error{CodeMethodNotFound, "unknown method " + method}
}

func readBlob(rc io.ReadCloser, ct string, err error) (*Blob, error) {
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, &source.RemoteError{Msg: err.Error()}
	}
	return &Blob{Data: data, Type: ct}, nil
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

type servicesKey struct{}

// ServicesOf returns the services Lorek offers, in the context given to
// Plugin.Open; the zero value when none are set.
func ServicesOf(ctx context.Context) Services {
	svc, _ := ctx.Value(servicesKey{}).(Services)
	return svc
}
