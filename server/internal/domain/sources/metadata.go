package sources

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type MetadataStatusProvider interface {
	GetMetadataStatus(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (datasources.MetadataStatus, error)
}

func (svc *service) GetMetadataStatus(ctx context.Context, u model.Principal, slug string) (*datasources.MetadataStatus, error) {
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
	provider, ok := ds.(MetadataStatusProvider)
	if !ok {
		return nil, nil
	}

	if row.ConnectionID == nil {
		return nil, ErrNotFound
	}
	conn, err := svc.store.GetConnection(ctx, *row.ConnectionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return nil, err
	}

	status, err := provider.GetMetadataStatus(ctx, datasources.SourceContext{
		ID:   row.ID,
		Slug: row.Slug,
		Kind: row.Kind,
		Data: row.Data,
	}, connData)
	if err != nil {
		return nil, dataSourceError(ctx, row.Slug, row.Kind, err)
	}
	return &status, nil
}

func (svc *service) GetStatus(ctx context.Context, u model.Principal, slug string) (datasources.Status, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return datasources.Status{}, ErrNotFound
		}
		return datasources.Status{}, err
	}
	if err := rbac.RequireSourcePermission(ctx, svc.store, u, row.ID, rbac.PermSourceEdit); err != nil {
		if errors.Is(err, rbac.ErrHidden) {
			return datasources.Status{}, ErrNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return datasources.Status{}, ErrInsufficientPermissions
		}
		return datasources.Status{}, err
	}
	if row.ConnectionID == nil {
		return datasources.Status{}, ErrNotFound
	}
	conn, err := svc.store.GetConnection(ctx, *row.ConnectionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return datasources.Status{}, ErrNotFound
		}
		return datasources.Status{}, err
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return datasources.Status{}, err
	}
	src := datasources.SourceContext{
		ID:         row.ID,
		Slug:       row.Slug,
		Kind:       row.Kind,
		TimeColumn: row.TimeColumn,
		Data:       row.Data,
	}
	status, err := datasources.CollectStatus(ctx, row.Kind, connData, datasources.InspectTarget{Source: &src})
	if err != nil {
		if errors.Is(err, datasources.ErrUnsupportedKind) {
			return datasources.Status{}, &UnsupportedKindError{Kind: row.Kind}
		}
		return datasources.Status{}, dataSourceError(ctx, row.Slug, row.Kind, err)
	}
	status.RunningQueries, err = svc.store.CountRunningQueries(ctx, conn.ID, &row.ID)
	if err != nil {
		return datasources.Status{}, err
	}
	status.MaxConcurrent, err = svc.store.GetMaxConcurrentQueries(ctx, conn.ID, &row.ID)
	if err != nil {
		return datasources.Status{}, err
	}
	connLimit, err := svc.store.GetMaxConcurrentQueries(ctx, conn.ID, nil)
	if err != nil {
		return datasources.Status{}, err
	}
	if connLimit != nil {
		running, err := svc.store.CountRunningQueries(ctx, conn.ID, nil)
		if err != nil {
			return datasources.Status{}, err
		}
		status.Connection = &datasources.ConnectionLoad{RunningQueries: running, MaxConcurrent: *connLimit}
	}
	return status, nil
}
