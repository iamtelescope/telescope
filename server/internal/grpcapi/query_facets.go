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

	out := &telescopev1.QueryFacetsResponse{Total: f.Total, Facets: make([]*telescopev1.Facet, 0, len(f.Columns))}
	for _, c := range f.Columns {
		facet := &telescopev1.Facet{Column: c.Name, Other: c.Other, Truncated: c.Truncated, Values: make([]*telescopev1.FacetValue, 0, len(c.Values))}
		for _, v := range c.Values {
			facet.Values = append(facet.Values, &telescopev1.FacetValue{Value: groupValue(v.Value), Count: v.Count})
		}
		out.Facets = append(out.Facets, facet)
	}
	return out, fitsClient(out, "ask for fewer columns or a smaller limit")
}
