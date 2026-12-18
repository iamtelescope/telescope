package sources

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

func sourceFacetColumns(t fetchTarget) ([]string, map[string]bool, error) {
	cols, err := decodeStoredColumns(t.src.Columns)
	if err != nil {
		return nil, nil, err
	}
	cols, _ = alignFixedColumns(t.src.Kind, cols, false)
	out := []string{}
	byKey := map[string]bool{}
	for _, c := range cols {
		if c.Facet && c.Name != t.src.TimeColumn && datasources.Facetable(c.Type, c.JSONString) {
			out = append(out, c.Name)
			byKey[c.Name] = datasources.FacetByKey(c.Type)
		}
	}
	return out, byKey, nil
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

func validateFacetKey(key *string, limit int, picked []string, byKey map[string]bool) (string, string) {
	one := len(picked) == 1
	if key != nil && (!one || !byKey[picked[0]]) {
		return "facet_key", "A key needs one column, and that column must be a Map."
	}
	if limit > datasources.MaxManyFacetLimit && limit <= datasources.MaxFacetLimit && (!one || (byKey[picked[0]] && key == nil)) {
		return "facet_limit", fmt.Sprintf("A limit over %d needs one column, and the key of a Map column.", datasources.MaxManyFacetLimit)
	}
	return "", ""
}

func (svc *service) FetchFacets(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (datasources.Facets, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	fe := bindScope(&t, in.ContextColumns, validateReadInput(in, false, inputErrs))
	return svc.facets(ctx, u, t, in, fe, false)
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
	fe := withContextCheck(&t, in, validateReadInput(in, false, req.InputErrs))
	return svc.facets(ctx, u, t, in, fe, true)
}

func (svc *service) facets(ctx context.Context, u model.Principal, t fetchTarget, in ReadInput, fe map[string]string, check bool) (datasources.Facets, map[string]string, error) {
	allowed, byKey, err := sourceFacetColumns(t)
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
	if utf8.RuneCountInString(in.FacetSearch) > datasources.MaxFacetSearch {
		fe = withFieldError(fe, "facet_search", fmt.Sprintf("Ensure this value has at most %d characters.", datasources.MaxFacetSearch))
	}
	if field, msg := validateFacetKey(in.FacetKey, in.FacetLimit, picked, byKey); msg != "" && fe["facet_columns"] == "" {
		fe = withFieldError(fe, field, msg)
	}
	if check && in.NarrowQuery != "" && (t.src.Kind == "docker" || t.src.Kind == "kubernetes") {
		fe = withFieldError(fe, "narrow_query", "A Docker or Kubernetes source has no narrowed counts.")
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
	if in.FacetWindows && !datasources.IsLocal(t.ds, datasources.OperationFacets) {
		return windowedFacets(run, t, in)
	}
	res, queries, fieldErrs, err := readFacets(run.ctx, t, in)
	if err != nil {
		return datasources.Facets{Queries: queries}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return datasources.Facets{}, fieldErrs, nil
	}
	res.Queries = queries
	return res, nil, nil
}

func readFacets(ctx context.Context, t fetchTarget, in ReadInput) (datasources.Facets, []datasources.SentQuery, map[string]string, error) {
	queries := func() []datasources.SentQuery { return nil }
	if t.requestDiagnostics {
		ctx, queries = datasources.RecordQueries(ctx)
	}
	res, fieldErrs, err := t.ds.FetchFacets(ctx, t.src, t.connData, in)
	return res, queries(), fieldErrs, err
}

var facetsBudget = datasources.FacetsBudget

const facetWindowGrowth = 3

func windowedFacets(run *fetchRun, t fetchTarget, in ReadInput) (datasources.Facets, map[string]string, error) {
	whole, began := in.Range, time.Now()
	out := datasources.Facets{Columns: []datasources.FacetColumn{}, From: whole.To}
	var windows []datasources.ReadWindow
	var prev *datasources.TimeRange
	for {
		window := datasources.NextFacetWindow(whole, in.FacetAnchor, prev)
		in.Range = window
		ctx, cancel := run.ctx, context.CancelFunc(func() {})
		if prev != nil {
			ctx, cancel = context.WithDeadline(run.ctx, began.Add(facetsBudget))
		}
		started := time.Now()
		res, queries, fieldErrs, err := readFacets(ctx, t, in)
		took := time.Since(started)
		cut := err != nil && ctx.Err() != nil && run.ctx.Err() == nil
		cancel()
		if cut {
			break
		}
		if err == nil && len(fieldErrs) > 0 {
			run.invalid()
			return datasources.Facets{}, fieldErrs, nil
		}
		windows = append(windows, datasources.ReadWindow{Range: window, Took: took, Rows: int(res.Total), Failed: err != nil, Queries: queries})
		if err != nil {
			failure := run.fail(err)
			if prev == nil {
				return datasources.Facets{Windows: windows}, nil, failure
			}
			out.Stopped = failure.Error()
			break
		}
		if prev == nil {
			out = res
		} else {
			out = datasources.MergeFacets(out, res)
		}
		out.From = window.From
		if !window.From.After(whole.From) {
			break
		}
		prev = &window
		if elapsed := time.Since(began); elapsed+took*facetWindowGrowth > facetsBudget {
			break
		}
	}
	out.Windows = windows
	return out, nil, nil
}

func withFieldError(fe map[string]string, field, msg string) map[string]string {
	if fe == nil {
		fe = map[string]string{}
	}
	fe[field] = msg
	return fe
}
