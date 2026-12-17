package sources

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func (svc *service) ValidateQuery(ctx context.Context, u model.Principal, slug string, in datasources.QueryCheck) ([]datasources.Diagnostic, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return nil, err
	}
	if !contains(perms, rbac.PermSourceRead) {
		return nil, ErrNotFound
	}
	ds, err := datasources.Get(row.Kind)
	if err != nil {
		if errors.Is(err, datasources.ErrUnsupportedKind) {
			return nil, &UnsupportedKindError{Kind: row.Kind}
		}
		return nil, err
	}
	scope, err := decodeScope(row)
	if err != nil {
		return nil, err
	}
	src := datasources.SourceContext{
		ID:              row.ID,
		Slug:            row.Slug,
		Kind:            row.Kind,
		SupportRawQuery: row.SupportRawQuery,
		HasRawQueryPerm: contains(perms, rbac.PermSourceRawQuery),
		Columns:         row.Columns,
		Scope:           scopeFilters(scope),
	}
	return datasources.Diagnose(ds, src, in), nil
}

func precheck(t fetchTarget, in datasources.QueryCheck) error {
	if errs := datasources.Errors(datasources.Diagnose(t.ds, t.src, in)); len(errs) > 0 {
		return &datasources.InvalidQueryError{Diagnostics: errs}
	}
	return nil
}
