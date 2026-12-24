package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

var (
	ErrUnsupportedKind = errors.New("services: unsupported source kind")

	ErrConnectionNotFound = errors.New("services: connection not found")

	ErrInsufficientPermissions = errors.New("services: insufficient permissions")
)

type DataSourceError struct{ Err error }

func (e *DataSourceError) Error() string { return e.Err.Error() }
func (e *DataSourceError) Unwrap() error { return e.Err }

type Service interface {
	TestConnection(ctx context.Context, caller model.Principal, kind string, payload json.RawMessage) (any, datasources.FieldErrors, error)
	TestExistingConnection(ctx context.Context, caller model.Principal, slug string, in ConnectionOverrides, rt connections.Retarget) (datasources.TestConnectionResult, datasources.FieldErrors, error)
	TestDraftConnection(ctx context.Context, caller model.Principal, kind string, in ConnectionOverrides) (datasources.TestConnectionResult, datasources.FieldErrors, error)
	ListContexts(ctx context.Context, caller model.Principal, target ContextTarget) (datasources.ContextList, datasources.FieldErrors, error)
	TestContext(ctx context.Context, caller model.Principal, target ContextTarget, name string) (datasources.ContextTestResult, datasources.FieldErrors, error)
	PreviewNamespaces(ctx context.Context, caller model.Principal, kind string, in NamespacePreviewInput) (datasources.NamespacePreview, datasources.FieldErrors, error)
	GetSchema(ctx context.Context, caller model.Principal, kind string, in SchemaInput) (any, datasources.FieldErrors, error)
	ListDatabases(ctx context.Context, caller model.Principal, in BrowseInput) ([]string, datasources.FieldErrors, error)
	ListTables(ctx context.Context, caller model.Principal, in BrowseInput) ([]string, datasources.FieldErrors, error)
	GetTable(ctx context.Context, caller model.Principal, in BrowseInput) ([]datasources.SchemaColumn, datasources.FieldErrors, error)
	ConnectionStatus(ctx context.Context, caller model.Principal, slug string) (datasources.Status, error)
}

type Store interface {
	rbac.ConnectionRBACStore
	GetConnectionBySlug(ctx context.Context, slug string) (store.Connection, error)
	CountRunningQueries(ctx context.Context, connectionID int64, sourceID *int64) (int, error)
	GetMaxConcurrentQueries(ctx context.Context, connectionID int64, sourceID *int64) (*int, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type SecretResolver interface {
	ResolveSecrets(ctx context.Context, conn store.Connection) (json.RawMessage, error)
	ResolveSecretsWithOverrides(ctx context.Context, conn store.Connection, data connections.Data, secrets connections.SecretInput, retargetPermitted bool) (json.RawMessage, *connections.Retargeted, datasources.FieldErrors, error)
}

func NewService(s Store, secrets SecretResolver, rec *audit.Recorder) Service {
	return &service{store: s, secrets: secrets, audit: rec}
}

type service struct {
	store   Store
	secrets SecretResolver
	audit   *audit.Recorder
}

func (svc *service) TestConnection(ctx context.Context, caller model.Principal, kind string, payload json.RawMessage) (any, datasources.FieldErrors, error) {
	if err := svc.requireGlobal(ctx, caller, rbac.PermGlobalCreateConnection); err != nil {
		return nil, nil, err
	}
	ds, err := datasources.Get(kind)
	if err != nil {
		return nil, nil, mapKindErr(err)
	}
	res, fieldErrs, err := ds.TestConnection(ctx, payload)
	if err != nil {
		return nil, nil, &DataSourceError{Err: err}
	}
	if len(fieldErrs) > 0 {
		return nil, fieldErrs, nil
	}
	return res, nil, nil
}

func (svc *service) TestExistingConnection(ctx context.Context, caller model.Principal, slug string, in ConnectionOverrides, rt connections.Retarget) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	target, fieldErrs, err := svc.existingTarget(ctx, caller, slug, in, rt)
	if err != nil || len(fieldErrs) > 0 {
		return datasources.TestConnectionResult{}, fieldErrs, err
	}
	if err := svc.recordRetarget(ctx, caller, target); err != nil {
		return datasources.TestConnectionResult{}, nil, err
	}
	return testTarget(ctx, target.ds, target.connData)
}

func (svc *service) TestDraftConnection(ctx context.Context, caller model.Principal, kind string, in ConnectionOverrides) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	target, fieldErrs, err := svc.draftTarget(ctx, caller, kind, in)
	if err != nil || len(fieldErrs) > 0 {
		return datasources.TestConnectionResult{}, fieldErrs, err
	}
	return testTarget(ctx, target.ds, target.connData)
}

func testTarget(ctx context.Context, ds datasources.DataSource, connData json.RawMessage) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	res, fieldErrs, err := ds.TestConnection(ctx, connData)
	if err != nil {
		return datasources.TestConnectionResult{}, nil, &DataSourceError{Err: err}
	}
	if len(fieldErrs) > 0 {
		return datasources.TestConnectionResult{}, fieldErrs, nil
	}
	return res, nil, nil
}

type testedConnection struct {
	ds         datasources.DataSource
	connData   json.RawMessage
	conn       store.Connection
	retargeted *connections.Retargeted
}

func (svc *service) existingTarget(ctx context.Context, caller model.Principal, slug string, in ConnectionOverrides, rt connections.Retarget) (testedConnection, datasources.FieldErrors, error) {
	none := testedConnection{}
	conn, err := svc.store.GetConnectionBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return none, nil, ErrConnectionNotFound
		}
		return none, nil, err
	}
	if err := rbac.RequireConnectionPermission(ctx, svc.store, caller, conn.ID, rbac.PermConnectionEdit); err != nil {
		if errors.Is(err, rbac.ErrHidden) {
			return none, nil, ErrConnectionNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return none, nil, ErrInsufficientPermissions
		}
		return none, nil, err
	}
	ds, err := datasources.Get(conn.Kind)
	if err != nil {
		return none, nil, mapKindErr(err)
	}
	permitted := false
	if in.Data != nil {
		if errs, err := connections.CheckAuthModeSwitch(ctx, svc.store, caller, conn, in.Data); err != nil || len(errs) > 0 {
			return none, errs, err
		}
		if permitted, err = connections.MayRetarget(ctx, svc.store, caller, conn.ID, rt); err != nil {
			return none, nil, err
		}
	}
	connData, retargeted, mergeErrs, err := svc.secrets.ResolveSecretsWithOverrides(ctx, conn, in.Data, in.Secrets, permitted)
	if err != nil || len(mergeErrs) > 0 {
		return none, mergeErrs, err
	}
	return testedConnection{ds: ds, connData: connData, conn: conn, retargeted: retargeted}, nil, nil
}

func (svc *service) recordRetarget(ctx context.Context, caller model.Principal, target testedConnection) error {
	if target.retargeted == nil {
		return nil
	}
	return audit.InTx(ctx, svc.store, func(tx store.Store) error {
		return connections.RecordRetarget(ctx, svc.audit, tx, caller, target.conn, connections.RetargetOnTest, target.retargeted)
	})
}

func (svc *service) draftTarget(ctx context.Context, caller model.Principal, kind string, in ConnectionOverrides) (testedConnection, datasources.FieldErrors, error) {
	none := testedConnection{}
	if err := svc.requireGlobal(ctx, caller, rbac.PermGlobalCreateConnection); err != nil {
		return none, nil, err
	}
	ds, err := datasources.Get(kind)
	if err != nil {
		return none, nil, mapKindErr(err)
	}
	connData, fieldErrs, err := connections.DraftData(kind, in.Data, in.Secrets)
	if err != nil || len(fieldErrs) > 0 {
		return none, fieldErrs, err
	}
	return testedConnection{ds: ds, connData: connData}, nil, nil
}

func (svc *service) GetSchema(ctx context.Context, caller model.Principal, kind string, in SchemaInput) (any, datasources.FieldErrors, error) {
	ds, err := datasources.Get(kind)
	if err != nil {
		return nil, nil, mapKindErr(err)
	}
	if in.Connection == "" {
		return nil, datasources.FieldErrors{"connection": "This field is required."}, nil
	}
	conn, err := svc.usableConnection(ctx, caller, in.Connection)
	if err != nil {
		return nil, nil, err
	}

	// The adapter came from the caller and the connection from a slug, so
	// nothing so far has established that they belong together. Asking a
	// ClickHouse adapter to describe a Kubernetes connection would hand it
	// decrypted credentials of a shape it cannot read, and report the failure
	// as a schema error.
	if conn.Kind != kind {
		return nil, datasources.FieldErrors{"connection": fmt.Sprintf(
			"connection %q is a %s connection and cannot answer a %s schema request",
			conn.Slug, conn.Kind, kind)}, nil
	}
	return svc.schema(ctx, ds, conn, in.Payload)
}

func (svc *service) schema(ctx context.Context, ds datasources.DataSource, conn store.Connection, payload json.RawMessage) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return nil, nil, err
	}
	cols, fieldErrs, err := ds.GetSchema(ctx, connData, payload)
	if err != nil {
		return nil, nil, &DataSourceError{Err: err}
	}
	if len(fieldErrs) > 0 {
		return nil, fieldErrs, nil
	}
	return cols, nil, nil
}

func (svc *service) usableConnection(ctx context.Context, caller model.Principal, slug string) (store.Connection, error) {
	conn, err := svc.store.GetConnectionBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Connection{}, ErrConnectionNotFound
		}
		return store.Connection{}, err
	}
	if err := rbac.RequireConnectionPermission(ctx, svc.store, caller, conn.ID, rbac.PermConnectionUse); err != nil {
		if errors.Is(err, rbac.ErrHidden) {
			return store.Connection{}, ErrConnectionNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return store.Connection{}, ErrInsufficientPermissions
		}
		return store.Connection{}, err
	}
	return conn, nil
}

func (svc *service) browser(ctx context.Context, caller model.Principal, slug string) (store.Connection, datasources.DataSource, datasources.Browser, datasources.FieldErrors, error) {
	conn, err := svc.usableConnection(ctx, caller, slug)
	if err != nil {
		return store.Connection{}, nil, nil, nil, err
	}
	ds, err := datasources.Get(conn.Kind)
	if err != nil {
		return store.Connection{}, nil, nil, nil, mapKindErr(err)
	}
	b, ok := ds.(datasources.Browser)
	if !ok {
		return store.Connection{}, nil, nil, datasources.FieldErrors{"connection": fmt.Sprintf(
			"a %s connection has no databases and tables", conn.Kind)}, nil
	}
	return conn, ds, b, nil, nil
}

func (svc *service) ListDatabases(ctx context.Context, caller model.Principal, in BrowseInput) ([]string, datasources.FieldErrors, error) {
	return svc.list(ctx, caller, in, func(b datasources.Browser, connData json.RawMessage) ([]string, datasources.FieldErrors, error) {
		return b.ListDatabases(ctx, connData, in.Catalog)
	})
}

func (svc *service) ListTables(ctx context.Context, caller model.Principal, in BrowseInput) ([]string, datasources.FieldErrors, error) {
	return svc.list(ctx, caller, in, func(b datasources.Browser, connData json.RawMessage) ([]string, datasources.FieldErrors, error) {
		return b.ListTables(ctx, connData, in.Catalog, in.Database)
	})
}

func (svc *service) list(ctx context.Context, caller model.Principal, in BrowseInput, read func(datasources.Browser, json.RawMessage) ([]string, datasources.FieldErrors, error)) ([]string, datasources.FieldErrors, error) {
	conn, _, b, fieldErrs, err := svc.browser(ctx, caller, in.Connection)
	if err != nil || len(fieldErrs) > 0 {
		return nil, fieldErrs, err
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return nil, nil, err
	}
	names, fieldErrs, err := read(b, connData)
	if err != nil {
		return nil, nil, &DataSourceError{Err: err}
	}
	if len(fieldErrs) > 0 {
		return nil, fieldErrs, nil
	}
	return names, nil, nil
}

func (svc *service) GetTable(ctx context.Context, caller model.Principal, in BrowseInput) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	conn, ds, _, fieldErrs, err := svc.browser(ctx, caller, in.Connection)
	if err != nil || len(fieldErrs) > 0 {
		return nil, fieldErrs, err
	}
	payload, err := json.Marshal(map[string]string{"catalog": in.Catalog, "database": in.Database, "table": in.Table})
	if err != nil {
		return nil, nil, err
	}
	return svc.schema(ctx, ds, conn, payload)
}

func (svc *service) ConnectionStatus(ctx context.Context, caller model.Principal, slug string) (datasources.Status, error) {
	conn, err := svc.store.GetConnectionBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return datasources.Status{}, ErrConnectionNotFound
		}
		return datasources.Status{}, err
	}
	if err := rbac.RequireConnectionPermission(ctx, svc.store, caller, conn.ID, rbac.PermConnectionEdit); err != nil {
		if errors.Is(err, rbac.ErrHidden) {
			return datasources.Status{}, ErrConnectionNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return datasources.Status{}, ErrInsufficientPermissions
		}
		return datasources.Status{}, err
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return datasources.Status{}, err
	}
	status, err := datasources.CollectStatus(ctx, conn.Kind, connData, datasources.InspectTarget{})
	if err != nil {
		if errors.Is(err, datasources.ErrUnsupportedKind) {
			return datasources.Status{}, ErrUnsupportedKind
		}
		return datasources.Status{}, &DataSourceError{Err: err}
	}
	status.RunningQueries, err = svc.store.CountRunningQueries(ctx, conn.ID, nil)
	if err != nil {
		return datasources.Status{}, err
	}
	status.MaxConcurrent, err = svc.store.GetMaxConcurrentQueries(ctx, conn.ID, nil)
	if err != nil {
		return datasources.Status{}, err
	}
	return status, nil
}

func (svc *service) requireGlobal(ctx context.Context, caller model.Principal, perm string) error {
	if err := rbac.RequireGlobalPermission(ctx, svc.store, caller, perm); err != nil {
		if errors.Is(err, rbac.ErrForbidden) {
			return ErrInsufficientPermissions
		}
		return err
	}
	return nil
}

func mapKindErr(err error) error {
	if errors.Is(err, datasources.ErrUnsupportedKind) {
		return ErrUnsupportedKind
	}
	return err
}
