// Package plugin is the protocol between Lorek and source plugins: programs
// that serve an online source to Lorek over their standard input and output
// (docs/source-plugin.md). Serve runs a plugin written in Go; Lorek's side is
// internal/pluginhost.
//
// Messages are JSON-RPC 2.0, one JSON object per line. Lorek sends requests
// on the plugin's standard input and reads responses from its standard
// output; the plugin's standard error is Lorek's log.
package plugin

import (
	"encoding/json"

	"github.com/kinabcd/lorek/pkg/source"
)

// ProtocolVersion is the version of this protocol. Lorek sends it in
// initialize and refuses a plugin that answers with another one.
const ProtocolVersion = 1

// Methods. initialize, open, close and the source methods are requests;
// shutdown and $/cancelRequest are notifications (no id, no response).
const (
	MethodInitialize = "initialize"
	MethodOpen       = "open"
	MethodClose      = "close"
	MethodCatalogs   = "catalogs"
	MethodBrowse     = "browse"
	MethodSeries     = "series"
	MethodRefresh    = "refresh"
	MethodArticle    = "article"
	MethodPages      = "pages"
	MethodCover      = "cover"
	MethodPage       = "page"
	MethodAsset      = "asset"
	MethodSuggest    = "suggest"
	MethodFields     = "fields"
	MethodShutdown   = "shutdown"
	MethodCancel     = "$/cancelRequest"
)

// Error codes. The first ones are JSON-RPC's; the others say how Lorek
// reports the failure.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603

	CodeNotFound  = -32001 // the series, unit or page does not exist (404)
	CodeInvalid   = -32002 // a request the source cannot serve (400)
	CodeWrongKind = -32003 // article of a comic, pages of a novel (400)
	CodeRemote    = -32004 // the site or server behind the source failed (502)
	CodeNotOpen   = -32005 // the instance is not open
	CodeCancelled = -32800 // cancelled by $/cancelRequest
)

// Message is a request, a notification or a response.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// ---- initialize ----

type InitializeParams struct {
	Protocol int `json:"protocol"`
}

type InitializeResult struct {
	Protocol int    `json:"protocol"`
	Name     string `json:"name"`
	// Settings are the fields of an instance, asked for on Lorek's settings
	// page and sent in open.
	Settings []Field `json:"settings"`
	// Features are the optional methods the plugin serves: FeatureSuggest,
	// FeatureFields.
	Features []string `json:"features,omitempty"`
	// Secrets are the keys of the password fields that MethodFields may
	// add. Lorek hides the values of these and of the password fields in
	// Settings.
	Secrets []string `json:"secrets,omitempty"`
}

// Optional methods a plugin may serve, as named in InitializeResult.Features.
const (
	FeatureSuggest = MethodSuggest
	FeatureFields  = MethodFields
)

// Field types. Values are strings: a bool is "true" or "false", a
// multiselect a JSON array of the values picked.
const (
	FieldText        = "text"
	FieldURL         = "url"
	FieldPassword    = "password" // never sent back to the browser
	FieldSelect      = "select"
	FieldMultiSelect = "multiselect"
	FieldBool        = "bool"
)

// Field is one setting of an instance. Values are strings.
type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Type        string `json:"type"` // one of the Field types
	Required    bool   `json:"required,omitempty"`
	Default     string `json:"default,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Help        string `json:"help,omitempty"`
	// Options are the choices of a select or multiselect field.
	Options []Option `json:"options,omitempty"`
	// Suggest marks a text field whose values the plugin suggests as one
	// types (MethodSuggest).
	Suggest bool `json:"suggest,omitempty"`
}

// Option is a choice of a field: a value and how it is shown.
type Option struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

// ---- settings ----

// SuggestParams asks for the values of field Key that match Query, given
// the settings filled in so far. The answer is a SuggestResult.
type SuggestParams struct {
	Key      string            `json:"key"`
	Query    string            `json:"query"`
	Settings map[string]string `json:"settings"`
}

type SuggestResult struct {
	Options []Option `json:"options"`
}

// FieldsParams asks for the fields that the settings filled in so far
// add, such as the options of what they pick. The answer is a FieldsResult.
// Lorek treats one of type password as text unless its key is in
// InitializeResult.Secrets: it would not know to hide the value.
type FieldsParams struct {
	Settings map[string]string `json:"settings"`
}

type FieldsResult struct {
	Fields []Field `json:"fields"`
}

// ---- instances ----

// OpenParams starts an instance, or replaces the open one of that name.
type OpenParams struct {
	Instance string            `json:"instance"`
	Settings map[string]string `json:"settings"`
	// Services are what Lorek's own settings offer to every source, such as
	// a FlareSolverr server; absent from older hosts. A plugin built on Serve
	// reads them in Open with ServicesOf.
	Services *Services `json:"services,omitempty"`
}

// Services are shared helpers set once in Lorek and given to every source.
// Each field is empty when not configured.
type Services struct {
	// FlareSolverr is the address of a FlareSolverr endpoint, such as
	// http://localhost:8191/v1, for sites behind a Cloudflare challenge
	// (see pkg/flaresolverr).
	FlareSolverr string `json:"flaresolverr,omitempty"`
}

// BackgroundParams is in the params of every request of a source method:
// Background is set for background work such as downloads and automatic
// updates (see source.WithBackground), which the plugin may serve more
// slowly than what a person is reading.
type BackgroundParams struct {
	Background bool `json:"background,omitempty"`
}

// InstanceParams names the instance of a request.
type InstanceParams struct {
	Instance string `json:"instance"`
}

// ---- source methods ----

type CatalogsResult struct {
	Catalogs   []source.Catalog  `json:"catalogs"`
	Categories []source.Category `json:"categories"`
}

type BrowseParams struct {
	Instance string            `json:"instance"`
	Mode     source.BrowseMode `json:"mode"`
	Catalog  string            `json:"catalog,omitempty"`
	Category string            `json:"category,omitempty"`
	Query    string            `json:"query,omitempty"`
	Page     int               `json:"page"`
}

type BrowseResult struct {
	Items   []source.Item `json:"items"`
	HasMore bool          `json:"hasMore"`
}

// SeriesParams is the request of series, refresh and cover. series answers
// with a source.SeriesDetail, refresh with null and cover with a Blob.
type SeriesParams struct {
	Instance string `json:"instance"`
	Series   string `json:"series"`
}

// UnitParams is the request of article and pages.
type UnitParams struct {
	Instance string `json:"instance"`
	Series   string `json:"series"`
	Book     string `json:"book"`
	Unit     string `json:"unit"`
}

type ArticleResult struct {
	Markdown string `json:"markdown"`
}

type PagesResult struct {
	Pages []source.Page `json:"pages"`
}

type PageParams struct {
	Instance string `json:"instance"`
	Series   string `json:"series"`
	Book     string `json:"book"`
	Unit     string `json:"unit"`
	Index    int    `json:"index"` // from 0
}

// Blob is an image: either an address that Lorek downloads with the given
// headers, or the bytes themselves (base64 in JSON). Type is the content
// type; when empty, Lorek uses the one of the download.
type Blob struct {
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Data    []byte            `json:"data,omitempty"`
	Type    string            `json:"type,omitempty"`
}

// AssetParams asks for a file that the markdown of a unit refers to with a
// relative path, such as an illustration. The answer is a Blob.
type AssetParams struct {
	Instance string `json:"instance"`
	Series   string `json:"series"`
	Book     string `json:"book"`
	Unit     string `json:"unit"`
	Path     string `json:"path"`
}

type CancelParams struct {
	ID json.RawMessage `json:"id"`
}
