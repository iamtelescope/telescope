package sources

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

func sourceFacetColumns(t fetchTarget) ([]string, error) {
	cols, err := decodeStoredColumns(t.src.Columns)
	if err != nil {
		return nil, err
	}
	cols, _ = alignFixedColumns(t.src.Kind, cols, false)
	out := []string{}
	for _, c := range cols {
		if c.Facet && c.Name != t.src.TimeColumn && datasources.Facetable(c.Type, c.JSONString) {
			out = append(out, c.Name)
		}
	}
	return out, nil
}

func pickFacetColumns(allowed, asked []string) ([]string, string) {
	if len(asked) == 0 {
		return allowed, ""
	}
	out := make([]string, 0, len(asked))
	for _, name := range asked {
		if !slices.Contains(allowed, name) {
			return nil, fmt.Sprintf("column %q is not a facet of the source", name)
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, ""
}

func validateFacetLimit(limit int) string {
	if limit < 0 || limit > datasources.MaxFacetLimit {
		return fmt.Sprintf("Ensure this value is between 1 and %d.", datasources.MaxFacetLimit)
	}
	return ""
}

func (svc *service) FetchFacets(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (datasources.Facets, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	return svc.facets(ctx, u, t, in, validateReadInput(in, false, inputErrs), false)
}

type FacetsRequest struct {
	Input     ReadInput
	InputErrs map[string]string
}

func (svc *service) ReadFacets(ctx context.Context, u model.Principal, slug string, req FacetsRequest) (datasources.Facets, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	in := req.Input
	if strings.TrimSpace(in.RawQuery) != "" && !t.src.HasRawQueryPerm {
		return datasources.Facets{}, nil, ErrInsufficientPermissions
	}
	return svc.facets(ctx, u, t, in, withContextCheck(t, in, validateReadInput(in, false, req.InputErrs)), true)
}

func (svc *service) facets(ctx context.Context, u model.Principal, t fetchTarget, in ReadInput, fe map[string]string, check bool) (datasources.Facets, map[string]string, error) {
	allowed, err := sourceFacetColumns(t)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	picked, msg := pickFacetColumns(allowed, in.FacetColumns)
	if msg != "" {
		fe = withFieldError(fe, "facet_columns", msg)
	}
	if msg := validateFacetLimit(in.FacetLimit); msg != "" {
		fe = withFieldError(fe, "facet_limit", msg)
	}
	if fe != nil {
		return datasources.Facets{}, fe, nil
	}
	if check {
		if err := precheck(t, datasources.QueryCheck{Query: in.Query}); err != nil {
			return datasources.Facets{}, nil, err
		}
	}
	if len(picked) == 0 {
		return datasources.Facets{Columns: []datasources.FacetColumn{}}, nil, nil
	}
	in.FacetColumns = picked
	run, fe, err := svc.start(ctx, u, t, datasources.OperationFacets, in.Range.Duration())
	if err != nil || fe != nil {
		return datasources.Facets{}, fe, err
	}
	defer run.end()
	res, fieldErrs, err := t.ds.FetchFacets(run.ctx, t.src, t.connData, in)
	if err != nil {
		return datasources.Facets{}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return datasources.Facets{}, fieldErrs, nil
	}
	return res, nil, nil
}

func withFieldError(fe map[string]string, field, msg string) map[string]string {
	if fe == nil {
		fe = map[string]string{}
	}
	fe[field] = msg
	return fe
}
