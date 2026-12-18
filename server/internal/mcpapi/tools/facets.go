package tools

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/model"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	"github.com/iamtelescope/telescope/internal/mcpapi"
)

const (
	defaultFacetValues = 20
	maxFacetValues     = 100
	maxFacetMapKeys    = 30

	facetSearchContains = "contains"
	facetSearchLike     = "like"
)

var facetsFieldNames = map[string]string{"from": "start", "to": "end", "spec": "query", "facet_columns": "columns", "facet_limit": "max_values", "facet_key": "key", "facet_search": "search", "narrow_query": "narrow_query"}

type listFacetsIn struct {
	Source         string            `json:"source" jsonschema:"the slug of the source"`
	Columns        []string          `json:"columns,omitempty" jsonschema:"the columns to count, each one that get_source shows with facet: true; all of them when not given"`
	Query          string            `json:"query,omitempty" jsonschema:"a FlyQL filter over the columns of the source; every row when it is not given"`
	RawQuery       string            `json:"raw_query,omitempty" jsonschema:"a raw SQL condition in the language of the data source, in place of query"`
	SavedView      string            `json:"saved_view,omitempty" jsonschema:"the slug of a saved view whose query and time range to use, in place of query"`
	Start          string            `json:"start,omitempty" jsonschema:"the start of the time range: now-15m, now-1h, now-7d, or an RFC 3339 time; now-5m by default"`
	End            string            `json:"end,omitempty" jsonschema:"the end of the time range: now, or an RFC 3339 time; now by default"`
	ContextColumns map[string]string `json:"context_columns,omitempty" jsonschema:"what part of the source to read, by the names in context_columns of get_source; a source without them takes none"`
	MaxValues      int               `json:"max_values,omitempty" jsonschema:"how many of the most frequent values of each column to return: 20 by default, 100 at most"`
	Search         string            `json:"search,omitempty" jsonschema:"return only the values that contain this text, in upper or lower case"`
	SearchMode     string            `json:"search_mode,omitempty" jsonschema:"how search is matched: contains (the default), or like - search is then a pattern for the whole value, where % is any text and _ is one character"`
	Key            *string           `json:"key,omitempty" jsonschema:"count only this key of a Map column; columns must then have that one column"`
	NarrowQuery    string            `json:"narrow_query,omitempty" jsonschema:"a second FlyQL filter: narrowed is the part of each count that also matches it; not for Docker and Kubernetes sources"`
}

type facetValueOut struct {
	Value    *string `json:"value"`
	Count    int64   `json:"count"`
	Narrowed *int64  `json:"narrowed,omitempty"`
}

type facetOut struct {
	Column    string          `json:"column"`
	Key       *string         `json:"key,omitempty"`
	Values    []facetValueOut `json:"values"`
	Other     int64           `json:"other,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
}

type listFacetsOut struct {
	Source     string     `json:"source"`
	TimeRange  windowOut  `json:"time_range"`
	ServerTime string     `json:"server_time"`
	Total      int64      `json:"total"`
	Facets     []facetOut `json:"facets"`
	Notes      []string   `json:"notes,omitempty"`
}

func (d Deps) listFacets(ctx context.Context, caller model.Principal, in listFacetsIn) (string, error) {
	if in.SavedView != "" && (in.Query != "" || in.RawQuery != "") {
		return "", mcpapi.Refuse("Give saved_view or a query, not the two.")
	}
	if in.SavedView != "" && len(in.ContextColumns) > 0 {
		return "", mcpapi.Refuse("A saved view has its own context columns. Give saved_view or context_columns, not the two.")
	}
	if in.Query != "" && in.RawQuery != "" {
		return "", mcpapi.Refuse("Give query or raw_query, not the two.")
	}
	limit := in.MaxValues
	switch {
	case limit < 0:
		return "", mcpapi.Refuse("The argument max_values must not be negative.")
	case limit == 0:
		limit = defaultFacetValues
	case limit > maxFacetValues:
		return "", mcpapi.Refuse("The argument max_values must be at most %d.", maxFacetValues)
	}

	if in.SearchMode != "" && in.SearchMode != facetSearchContains && in.SearchMode != facetSearchLike {
		return "", mcpapi.Refuse("The argument search_mode must be %s or %s.", facetSearchContains, facetSearchLike)
	}

	req := querydomain.FacetsRequest{
		Source: in.Source, SavedView: in.SavedView, Start: in.Start, End: in.End,
		Columns: in.Columns, Limit: &limit, MaxKeys: maxFacetMapKeys, Key: in.Key, Search: in.Search, Like: in.SearchMode == facetSearchLike, Narrow: in.NarrowQuery,
	}
	if in.SavedView == "" {
		req.Query = &querydomain.HistogramQuery{Query: in.Query, RawQuery: in.RawQuery, ContextColumns: in.ContextColumns}
	}
	f, fieldErrs, err := d.Query.ReadFacets(ctx, caller, req)
	if err != nil {
		return "", refuseQuery(err)
	}
	if len(fieldErrs) > 0 {
		return "", refuseFields(fieldErrs, facetsFieldNames)
	}

	out := listFacetsOut{
		Source:     in.Source,
		TimeRange:  windowOut{Start: timeText(f.Window.From), End: timeText(f.Window.To)},
		ServerTime: timeText(time.Now()),
		Total:      f.Total,
		Facets:     make([]facetOut, 0, len(f.Columns)),
	}
	cutter := &cellCutter{}
	truncated := false
	for _, c := range f.Columns {
		facet := facetOut{Column: c.Name, Key: c.Key, Other: c.Other, Truncated: c.Truncated, Values: make([]facetValueOut, 0, len(c.Values))}
		for _, v := range c.Values {
			value := v.Value
			if value != nil {
				cut := cutter.text(strings.ToValidUTF8(*value, "�"))
				value = &cut
			}
			got := facetValueOut{Value: value, Count: v.Count}
			if f.Narrowed {
				got.Narrowed = &v.Narrowed
			}
			facet.Values = append(facet.Values, got)
		}
		truncated = truncated || c.Truncated
		out.Facets = append(out.Facets, facet)
	}
	if len(f.Columns) == 0 {
		out.Notes = append(out.Notes, "The source has no facet columns: get_source shows them with facet: true. count_logs with group_by counts the values of one column.")
	}
	if truncated {
		out.Notes = append(out.Notes, "A column with truncated has more values than max_values; other counts the rows of the rest. search finds a value among them.")
	}
	if len(f.MoreKeys) > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("Only the %d keys in the most rows are listed for: %s. list_column_keys gives the rest.", maxFacetMapKeys, strings.Join(f.MoreKeys, ", ")))
	}
	mcpapi.Record(ctx,
		slog.String("source", in.Source), slog.Int64("rows", f.Total), slog.Int("columns", len(f.Columns)),
		slog.Bool("raw_query", in.RawQuery != ""), slog.Bool("saved_view", in.SavedView != ""))
	return asJSON(out)
}
