package sources

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type MetadataStatusProvider interface {
	GetMetadataStatus(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (datasources.MetadataStatus, error)
}

type CollectionProvider interface {
	CollectionStatus(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (datasources.CollectionStatus, error)
	CollectedPods(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, q datasources.CollectedPodsQuery) (listing.Result[datasources.CollectedPod], error)
}

func (svc *service) GetMetadataStatus(ctx context.Context, u model.Principal, slug string) (*datasources.MetadataStatus, error) {
	row, ds, err := svc.readableSource(ctx, u, slug)
	if err != nil {
		return nil, err
	}
	provider, ok := ds.(MetadataStatusProvider)
	if !ok {
		return nil, nil
	}
	connData, err := svc.connectionDataOf(ctx, row)
	if err != nil {
		return nil, err
	}
	status, err := provider.GetMetadataStatus(ctx, metadataContext(row), connData)
	if err != nil {
		return nil, dataSourceError(ctx, row.Slug, row.Kind, err)
	}
	return &status, nil
}

func (svc *service) GetCollectionStatus(ctx context.Context, u model.Principal, slug string) (datasources.CollectionStatus, error) {
	none := datasources.CollectionStatus{}
	row, provider, connData, err := svc.collection(ctx, u, slug)
	if err != nil {
		return none, err
	}
	status, err := provider.CollectionStatus(ctx, metadataContext(row), connData)
	if err != nil {
		return none, dataSourceError(ctx, row.Slug, row.Kind, err)
	}
	return status, nil
}

func (svc *service) ListCollectedPods(ctx context.Context, u model.Principal, slug string, q datasources.CollectedPodsQuery) (listing.Result[datasources.CollectedPod], error) {
	none := listing.Result[datasources.CollectedPod]{}
	row, provider, connData, err := svc.collection(ctx, u, slug)
	if err != nil {
		return none, err
	}
	pods, err := provider.CollectedPods(ctx, metadataContext(row), connData, q)
	if err != nil {
		var invalid *listing.InvalidError
		if errors.As(err, &invalid) {
			return none, err
		}
		return none, dataSourceError(ctx, row.Slug, row.Kind, err)
	}
	return pods, nil
}

func (svc *service) collection(ctx context.Context, u model.Principal, slug string) (store.Source, CollectionProvider, json.RawMessage, error) {
	row, ds, err := svc.readableSource(ctx, u, slug)
	if err != nil {
		return store.Source{}, nil, nil, err
	}
	provider, ok := ds.(CollectionProvider)
	if !ok {
		return store.Source{}, nil, nil, &UnsupportedKindError{Kind: row.Kind}
	}
	connData, err := svc.connectionDataOf(ctx, row)
	if err != nil {
		return store.Source{}, nil, nil, err
	}
	return row, provider, connData, nil
}

func (svc *service) readableSource(ctx context.Context, u model.Principal, slug string) (store.Source, datasources.DataSource, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Source{}, nil, ErrNotFound
		}
		return store.Source{}, nil, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return store.Source{}, nil, err
	}
	if !contains(perms, rbac.PermSourceRead) {
		return store.Source{}, nil, ErrNotFound
	}
	ds, err := datasources.Get(row.Kind)
	if err != nil {
		if errors.Is(err, datasources.ErrUnsupportedKind) {
			return store.Source{}, nil, &UnsupportedKindError{Kind: row.Kind}
		}
		return store.Source{}, nil, err
	}
	return row, ds, nil
}

func (svc *service) connectionDataOf(ctx context.Context, row store.Source) (json.RawMessage, error) {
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
	return svc.secrets.ResolveSecrets(ctx, conn)
}

func metadataContext(row store.Source) datasources.SourceContext {
	return datasources.SourceContext{ID: row.ID, Slug: row.Slug, Kind: row.Kind, Data: row.Data}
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
		Columns:    row.Columns,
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
