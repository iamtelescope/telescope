package datasources

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	flyql "github.com/iamtelescope/flyql/golang/v2"
)

const (
	CaseLower = "lower"
	CaseUpper = "upper"
)

type ScopeFilter struct {
	Column string
	Case   string
	Values []string
}

type DistinctQuery struct {
	Column string
	Case   string
	Filter string
	Scope  []ScopeFilter
	Search string
	Limit  int
}

type DistinctResult struct {
	Items []string `json:"items"`
	Total int      `json:"total"`
}

type DistinctValuesReader interface {
	DistinctValues(ctx context.Context, src SourceContext, connData json.RawMessage, q DistinctQuery) (DistinctResult, FieldErrors, error)
}

func ScopeClause(scope []ScopeFilter, column func(ScopeFilter) string, literal func(string) string) string {
	parts := []string{}
	for _, f := range scope {
		if len(f.Values) == 0 {
			continue
		}
		values := make([]string, len(f.Values))
		for i, v := range f.Values {
			values[i] = literal(v)
		}
		condition := " IN (" + strings.Join(values, ", ") + ")"
		if len(values) == 1 {
			condition = " = " + values[0]
		}
		parts = append(parts, column(f)+condition)
	}
	return strings.Join(parts, " AND ")
}

func RefuseScopeColumn(query string, scope []ScopeFilter) FieldErrors {
	if len(scope) == 0 || strings.TrimSpace(query) == "" {
		return nil
	}
	res, err := flyql.Parse(query)
	if err != nil {
		return FieldErrors{"query": err.Error()}
	}
	if names := usedScopeColumns(res.Root, scope); len(names) > 0 {
		return FieldErrors{"query": fmt.Sprintf("The column %s is a scope field of this source: choose its values in the scope, not in the query.", names[0])}
	}
	return nil
}

func UsedScopeColumns(query string, scope []ScopeFilter) []string {
	if len(scope) == 0 || strings.TrimSpace(query) == "" {
		return nil
	}
	res, err := flyql.Parse(query)
	if err != nil {
		return nil
	}
	return usedScopeColumns(res.Root, scope)
}

func usedScopeColumns(n *flyql.Node, scope []ScopeFilter) []string {
	if n == nil {
		return nil
	}
	out := []string{}
	if e := n.Expression; e != nil {
		names := []string{strings.Join(e.Key.Segments, ".")}
		if len(e.Key.Segments) > 0 {
			names = append(names, e.Key.Segments[0])
		}
		for _, f := range scope {
			if slices.Contains(names, f.Column) {
				out = append(out, f.Column)
			}
		}
	}
	return append(append(out, usedScopeColumns(n.Left, scope)...), usedScopeColumns(n.Right, scope)...)
}

func SourceOrderBy(sourceData json.RawMessage) string {
	var d struct {
		OrderBy string `json:"order_by"`
	}
	if len(sourceData) == 0 || json.Unmarshal(sourceData, &d) != nil {
		return ""
	}
	return d.OrderBy
}
