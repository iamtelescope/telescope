package sources

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

const maxScopeFilterLength = 2048

func (svc *service) ListScope(ctx context.Context, u model.Principal, slug string, req datasources.ScopeListQuery) (datasources.ScopeList, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.ScopeList{}, nil, err
	}
	lister, ok := t.ds.(datasources.ScopeLister)
	if !ok {
		return datasources.ScopeList{}, nil, &UnsupportedKindError{Kind: t.src.Kind}
	}
	if utf8.RuneCountInString(req.Filter) > maxScopeFilterLength || !utf8.ValidString(req.Filter) {
		return datasources.ScopeList{}, map[string]string{"filter": fmt.Sprintf("The filter must be valid text of at most %d characters.", maxScopeFilterLength)}, nil
	}
	page, err := listing.Page{Limit: req.Limit, Offset: req.Offset}.Normalize()
	if err != nil {
		return datasources.ScopeList{}, nil, err
	}
	req.Limit, req.Offset = page.Limit, page.Offset
	run, fe, err := svc.start(ctx, u, t, datasources.OperationScope, 0)
	if err != nil || fe != nil {
		return datasources.ScopeList{}, fe, err
	}
	defer run.end()
	res, fe, err := lister.ListScope(run.ctx, t.src, t.connData, req)
	if err != nil {
		return datasources.ScopeList{}, nil, run.fail(err)
	}
	if len(fe) > 0 {
		run.invalid()
		return datasources.ScopeList{}, fe, nil
	}
	return res, nil, nil
}

func (svc *service) ListStreams(ctx context.Context, u model.Principal, slug string, req datasources.StreamListQuery) (datasources.StreamList, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.StreamList{}, err
	}
	lister, ok := t.ds.(datasources.StreamLister)
	if !ok {
		return datasources.StreamList{}, &UnsupportedKindError{Kind: t.src.Kind}
	}
	run, _, err := svc.start(ctx, u, t, datasources.OperationScope, 0)
	if err != nil {
		return datasources.StreamList{}, err
	}
	defer run.end()
	res, err := lister.ListStreams(run.ctx, t.src, t.connData, req)
	if err != nil {
		return datasources.StreamList{}, run.fail(err)
	}
	return res, nil
}

func (svc *service) ListContainers(ctx context.Context, u model.Principal, slug string) ([]datasources.Container, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return nil, err
	}
	lister, ok := t.ds.(datasources.ContainerLister)
	if !ok {
		return nil, &UnsupportedKindError{Kind: t.src.Kind}
	}
	run, _, err := svc.start(ctx, u, t, datasources.OperationScope, 0)
	if err != nil {
		return nil, err
	}
	defer run.end()
	res, err := lister.ListContainers(run.ctx, t.src, t.connData)
	if err != nil {
		return nil, run.fail(err)
	}
	return res, nil
}
