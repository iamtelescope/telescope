package sources

import (
	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type explorerFacets struct {
	Total   int64                 `json:"total"`
	Columns []explorerFacetColumn `json:"columns"`
}

type explorerFacetColumn struct {
	Name      string               `json:"name"`
	Values    []explorerFacetValue `json:"values"`
	Other     int64                `json:"other"`
	Truncated bool                 `json:"truncated"`
}

type explorerFacetValue struct {
	Value *string `json:"value"`
	Count int64   `json:"count"`
}

func explorerFacetsView(f datasources.Facets) explorerFacets {
	out := explorerFacets{Total: f.Total, Columns: make([]explorerFacetColumn, 0, len(f.Columns))}
	for _, c := range f.Columns {
		col := explorerFacetColumn{Name: c.Name, Other: c.Other, Truncated: c.Truncated, Values: make([]explorerFacetValue, 0, len(c.Values))}
		for _, v := range c.Values {
			col.Values = append(col.Values, explorerFacetValue{Value: v.Value, Count: v.Count})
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
	h.writeFetch(c, gin.H{"facets": explorerFacetsView(data)}, fieldErrs, err)
}
