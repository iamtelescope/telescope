package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type FacetsRequest struct {
	Source    string
	Query     *HistogramQuery
	SavedView string
	Start     string
	End       string
	Columns   []string
	Limit     *int
	MaxKeys   int
	Key       *string
	Search    string
	Like      bool
	Narrow    string
}

type Facets struct {
	Window   datasources.TimeRange
	Total    int64
	Columns  []datasources.FacetColumn
	MoreKeys []string

	Narrowed      bool
	NarrowedTotal int64
}

func (svc *service) ReadFacets(ctx context.Context, u model.Principal, req FacetsRequest) (Facets, map[string]string, error) {
	sr := specRequest{source: req.Source, savedView: req.SavedView, start: req.Start, end: req.End}
	if req.Query != nil {
		sr.query = &LogQuery{Query: req.Query.Query, RawQuery: req.Query.RawQuery, ContextColumns: req.Query.ContextColumns}
	}
	sp, inputErrs, err := svc.resolveSpec(ctx, u, sr)
	if err != nil {
		return Facets{}, nil, err
	}
	window, windowErrs := svc.firstWindow(sp)
	inputErrs = merge(inputErrs, windowErrs)

	limit := 0
	if req.Limit != nil {
		limit = *req.Limit
		if limit < 1 || limit > datasources.MaxFacetLimit {
			inputErrs = merge(inputErrs, map[string]string{"facet_limit": fmt.Sprintf("Set a number from 1 to %d.", datasources.MaxFacetLimit)})
		}
	}

	f, fe, err := svc.sources.ReadFacets(ctx, u, req.Source, sourcesdomain.FacetsRequest{
		Input: datasources.ReadInput{
			Query:           sp.query,
			RawQuery:        sp.rawQuery,
			Range:           window,
			ContextColumns:  contextColumns(sp.contextColumns),
			FacetColumns:    req.Columns,
			FacetLimit:      limit,
			FacetKeys:       req.MaxKeys,
			FacetKey:        req.Key,
			FacetSearch:     req.Search,
			FacetSearchLike: req.Like,
			NarrowQuery:     strings.TrimSpace(req.Narrow),
		},
		InputErrs: inputErrs,
	})
	if err != nil || fe != nil {
		return Facets{}, fe, err
	}
	return Facets{
		Window: window, Total: f.Total, Columns: f.Columns, MoreKeys: f.MoreKeys,
		Narrowed: f.Narrowed, NarrowedTotal: f.NarrowedTotal,
	}, nil, nil
}
