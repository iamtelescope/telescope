package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

type FieldErrors = map[string]string

var ErrUnsupportedKind = errors.New("datasources: unsupported source kind")

type DataSource interface {
	TestConnection(ctx context.Context, body json.RawMessage) (TestConnectionResult, FieldErrors, error)

	GetSchema(ctx context.Context, connData json.RawMessage, body json.RawMessage) ([]SchemaColumn, FieldErrors, error)

	FetchData(ctx context.Context, src SourceContext, connData json.RawMessage, in ReadInput) (ReadResult, FieldErrors, error)

	FetchGraphData(ctx context.Context, src SourceContext, connData json.RawMessage, in ReadInput) (Histogram, FieldErrors, error)

	FetchFacets(ctx context.Context, src SourceContext, connData json.RawMessage, in ReadInput) (Facets, FieldErrors, error)

	GetAllContextColumnsData(ctx context.Context, src SourceContext, connData json.RawMessage) (map[string]any, error)

	Autocomplete(ctx context.Context, src SourceContext, connData json.RawMessage, body json.RawMessage) (AutocompleteResult, FieldErrors, error)

	DiscoverJSONKeys(ctx context.Context, src SourceContext, connData json.RawMessage, body json.RawMessage) (JSONKeysResult, FieldErrors, error)

	FetchDataAndGraph(ctx context.Context, src SourceContext, connData json.RawMessage, in ReadInput) (DataAndGraph, FieldErrors, error)

	GetContextColumnData(ctx context.Context, src SourceContext, connData json.RawMessage, body json.RawMessage) (any, FieldErrors, error)
}

type AutocompleteResult struct {
	Items      []string `json:"items"`
	Incomplete bool     `json:"incomplete"`
}

type JSONKeysResult struct {
	Keys []JSONKeyEntry `json:"keys"`
}

type JSONKeyEntry struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	HasChildren bool   `json:"has_children"`
}

type SourceContext struct {
	ID              int64
	Slug            string
	Kind            string
	TimeColumn      string
	DateColumn      string
	UniqColumn      string
	SeverityColumn  string
	SeverityRules   json.RawMessage
	SupportRawQuery bool
	HasRawQueryPerm bool
	Data            json.RawMessage
	Columns         json.RawMessage
	ContextColumns  json.RawMessage
	DefaultColumns  []string
	Scope           []ScopeFilter
	RowFilter       string
}

type ParsedColumn struct {
	Name         string   `json:"name"`
	RootName     string   `json:"root_name"`
	Type         string   `json:"type"`
	JSONString   bool     `json:"jsonstring"`
	DisplayName  string   `json:"display_name"`
	Transformers []any    `json:"transformers"`
	Renderers    []any    `json:"renderers"`
	Segments     []string `json:"segments"`
	IsSegmented  bool     `json:"is_segmented"`
}

type TestConnectionResult struct {
	Result          bool             `json:"result"`
	Error           string           `json:"error"`
	MatchedContexts []MatchedContext `json:"matched_contexts,omitempty"`
	TotalContexts   int              `json:"total_contexts,omitempty"`
}

type ContextInspector interface {
	ListContexts(ctx context.Context, connData json.RawMessage) (ContextList, FieldErrors, error)

	TestContext(ctx context.Context, connData json.RawMessage, name string) (ContextTestResult, FieldErrors, error)
}

type ContextList struct {
	Contexts []ListedContext `json:"contexts"`
	Error    string          `json:"error,omitempty"`
}

type ListedContext struct {
	MatchedContext
	Matched bool `json:"matched"`
}

type ContextTestResult struct {
	Result bool   `json:"result"`
	Error  string `json:"error,omitempty"`
}

type NamespacePreviewer interface {
	PreviewNamespaces(ctx context.Context, connData json.RawMessage, body json.RawMessage) (NamespacePreview, FieldErrors, error)
}

type NamespacePreview struct {
	Contexts []ContextNamespaces `json:"contexts"`
	Error    string              `json:"error,omitempty"`
}

type ContextNamespaces struct {
	Context    string   `json:"context"`
	Namespaces []string `json:"namespaces"`
	Error      string   `json:"error,omitempty"`
}

type MatchedContext struct {
	Name      string `json:"name"`
	Cluster   string `json:"cluster"`
	User      string `json:"user"`
	Namespace string `json:"namespace"`
}

type SchemaColumn struct {
	Name         string `json:"name"`
	DisplayName  string `json:"display_name"`
	Values       string `json:"values"`
	Type         string `json:"type"`
	JSONString   bool   `json:"jsonstring"`
	Autocomplete bool   `json:"autocomplete"`
	Suggest      bool   `json:"suggest"`
	GroupBy      bool   `json:"group_by"`
	Facet        bool   `json:"facet"`
	Description  string `json:"description"`
}

const MaxColumnDescription = 1024

func ColumnComment(comment string) string {
	comment = strings.TrimSpace(comment)
	if utf8.RuneCountInString(comment) <= MaxColumnDescription {
		return comment
	}
	return strings.TrimSpace(string([]rune(comment)[:MaxColumnDescription]))
}

var (
	registryMu sync.RWMutex
	registry   = map[string]DataSource{}
)

func Register(kind string, ds DataSource) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[kind]; dup {
		panic("datasources: duplicate registration for kind " + kind)
	}
	registry[kind] = ds
}

func Get(kind string) (DataSource, error) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	ds, ok := registry[kind]
	if !ok {
		return nil, ErrUnsupportedKind
	}
	return ds, nil
}

type Browser interface {
	ListDatabases(ctx context.Context, connData json.RawMessage, catalog string) ([]string, FieldErrors, error)
	ListTables(ctx context.Context, connData json.RawMessage, catalog, database string) ([]string, FieldErrors, error)
}

type FixedSchema interface {
	FixedSchema() []SchemaColumn
}

func FixedSchemaOf(kind string) ([]SchemaColumn, bool) {
	ds, err := Get(kind)
	if err != nil {
		return nil, false
	}
	f, ok := ds.(FixedSchema)
	if !ok {
		return nil, false
	}
	return f.FixedSchema(), true
}

func Kinds() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	return out
}
