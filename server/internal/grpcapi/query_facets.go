package grpcapi

import (
	"context"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
)

var facetsFieldPaths = map[string]string{
	"from":          "start",
	"to":            "end",
	"query":         "query.query",
	"raw_query":     "query.raw_query",
	"columns":       "columns",
	"facet_columns": "columns",
	"facet_limit":   "limit",
	"facet_search":  "search",
	"facet_key":     "key",
	"narrow_query":  "narrow_query",
}

func (s *queryService) QueryFacets(ctx context.Context, req *telescopev1.QueryFacetsRequest) (*telescopev1.QueryFacetsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := querydomain.FacetsRequest{
		Source:    req.GetSource(),
		SavedView: req.GetSavedView(),
		Start:     req.GetStart(),
		End:       req.GetEnd(),
		Columns:   req.GetColumns(),
		Key:       req.Key,
		Search:    req.GetSearch(),
		Like:      req.GetSearchMode() == telescopev1.FacetSearchMode_FACET_SEARCH_MODE_LIKE,
		Narrow:    req.GetNarrowQuery(),
	}
	if req.Limit != nil {
		n := int(req.GetLimit())
		in.Limit = &n
	}
	if q := req.GetQuery(); q != nil {
		in.Query = &querydomain.HistogramQuery{
			Query:          q.GetQuery(),
			RawQuery:       q.GetRawQuery(),
			ContextColumns: q.GetContextColumns(),
		}
	}

	f, fieldErrs, err := s.query.ReadFacets(ctx, caller, in)
	paths := specPaths(in.SavedView != "", facetsFieldPaths)
	if err != nil {
		return nil, s.readError(ctx, err, paths)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return pathOr(paths, k) })
	}

	out := &telescopev1.QueryFacetsResponse{Total: f.Total, MoreKeys: f.MoreKeys, Facets: make([]*telescopev1.Facet, 0, len(f.Columns))}
	narrowed := func(n int64) *int64 {
		if !f.Narrowed {
			return nil
		}
		return &n
	}
	out.NarrowedTotal = narrowed(f.NarrowedTotal)
	for _, c := range f.Columns {
		facet := &telescopev1.Facet{Column: c.Name, Key: c.Key, Other: c.Other, Truncated: c.Truncated, NarrowedOther: narrowed(c.NarrowedOther), Values: make([]*telescopev1.FacetValue, 0, len(c.Values))}
		for _, v := range c.Values {
			facet.Values = append(facet.Values, &telescopev1.FacetValue{Value: groupValue(v.Value), Count: v.Count, Narrowed: narrowed(v.Narrowed)})
		}
		out.Facets = append(out.Facets, facet)
	}
	return out, fitsClient(out, "ask for fewer columns or a smaller limit")
}
