package query

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

type ColumnValuesRequest struct {
	Source         string
	Column         string
	Search         string
	ContextColumns map[string]string
	Start          string
	End            string
}

type ColumnValues struct {
	Values     []string
	Incomplete bool
}

func (svc *service) ReadColumnValues(ctx context.Context, u model.Principal, req ColumnValuesRequest) (ColumnValues, map[string]string, error) {
	window, inputErrs := svc.firstWindow(spec{start: req.Start, end: req.End})
	if len(inputErrs) > 0 {
		return ColumnValues{}, inputErrs, nil
	}
	body, err := json.Marshal(map[string]any{
		"column":          req.Column,
		"value":           req.Search,
		"from":            window.From.UnixMilli(),
		"to":              window.To.UnixMilli(),
		"context_columns": contextColumns(req.ContextColumns),
	})
	if err != nil {
		return ColumnValues{}, nil, err
	}
	res, fe, err := svc.sources.Autocomplete(ctx, u, req.Source, body)
	if err != nil || fe != nil {
		return ColumnValues{}, fe, err
	}
	out, ok := res.(datasources.AutocompleteResult)
	if !ok {
		return ColumnValues{}, nil, fmt.Errorf("query: autocomplete returned %T", res)
	}
	return ColumnValues{Values: out.Items, Incomplete: out.Incomplete}, nil, nil
}

type StreamsRequest struct {
	Source         string
	ContextColumns map[string]string
	Limit          int
	Offset         int
}

func (svc *service) ReadKubernetesStreams(ctx context.Context, u model.Principal, req StreamsRequest) (datasources.StreamList, error) {
	return svc.sources.ListStreams(ctx, u, req.Source, datasources.StreamListQuery{
		ContextColumns: contextColumns(req.ContextColumns), Limit: req.Limit, Offset: req.Offset,
	})
}

func (svc *service) ReadDockerContainers(ctx context.Context, u model.Principal, source string) ([]datasources.Container, error) {
	return svc.sources.ListContainers(ctx, u, source)
}
