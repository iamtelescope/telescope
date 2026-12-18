package sources

import (
	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type explorerFacets struct {
	Total    int64                 `json:"total"`
	Columns  []explorerFacetColumn `json:"columns"`
	MoreKeys []string              `json:"more_keys,omitempty"`
}

type explorerFacetColumn struct {
	Name          string               `json:"name"`
	Key           *string              `json:"key,omitempty"`
	Values        []explorerFacetValue `json:"values"`
	Other         int64                `json:"other"`
	Truncated     bool                 `json:"truncated"`
	NarrowedOther *int64               `json:"narrowed_other,omitempty"`
}

type explorerFacetValue struct {
	Value    *string `json:"value"`
	Count    int64   `json:"count"`
	Narrowed *int64  `json:"narrowed,omitempty"`
}

type explorerFacetsAnswer struct {
	Facets    explorerFacets `json:"facets"`
	From      int64          `json:"from"`
	To        int64          `json:"to"`
	RangeFrom int64          `json:"range_from"`
	Stopped   string         `json:"stopped,omitempty"`
	explorerQueries
	explorerWindows
}

func explorerFacetsView(f datasources.Facets) explorerFacets {
	narrowed := func(n int64) *int64 {
		if !f.Narrowed {
			return nil
		}
		return &n
	}
	out := explorerFacets{Total: f.Total, MoreKeys: f.MoreKeys, Columns: make([]explorerFacetColumn, 0, len(f.Columns))}
	for _, c := range f.Columns {
		col := explorerFacetColumn{Name: c.Name, Key: c.Key, Other: c.Other, Truncated: c.Truncated, NarrowedOther: narrowed(c.NarrowedOther), Values: make([]explorerFacetValue, 0, len(c.Values))}
		for _, v := range c.Values {
			col.Values = append(col.Values, explorerFacetValue{Value: v.Value, Count: v.Count, Narrowed: narrowed(v.Narrowed)})
		}
		out.Columns = append(out.Columns, col)
	}
	return out
}

func (h *Handler) postFetchFacets(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, in, inputErrs, ok := h.readInput(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.FetchFacets(c.Request.Context(), u, slug, in, inputErrs)
	if err != nil && len(data.Windows) > 0 {
		h.writeReadErr(c, err, explorerWindowsView(data.Windows))
		return
	}
	if err != nil && len(data.Queries) > 0 {
		h.writeReadErr(c, err, explorerQueriesView(data.Queries))
		return
	}
	from := in.Range.FromMilli()
	if !data.From.IsZero() {
		from = data.From.UnixMilli()
	}
	h.writeFetch(c, explorerFacetsAnswer{
		Facets: explorerFacetsView(data), From: from, To: in.Range.ToMilli(), RangeFrom: in.Range.FromMilli(), Stopped: data.Stopped,
		explorerQueries: explorerQueriesView(data.Queries), explorerWindows: explorerWindowsView(data.Windows),
	}, fieldErrs, err)
}
