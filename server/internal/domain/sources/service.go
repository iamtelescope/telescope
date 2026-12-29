package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const SlugTakenMessage = "Source with that slug already exist"

const NotFoundMessage = "source not found or you have no permission to read it"

const connectionNotFoundMessage = "connection not found or you have no permission to read it"

var (
	ErrNotFound = errors.New("sources: not found")

	ErrSlugTaken = errors.New("sources: slug taken")

	ErrInsufficientPermissions = errors.New("sources: insufficient permissions")

	ErrUsedByScope = errors.New("sources: used by the scope of another source")
)

type Service interface {
	ListPage(ctx context.Context, u model.Principal, q ListQuery) (listing.Result[Source], error)
	Get(ctx context.Context, u model.Principal, slug string) (Source, error)
	Create(ctx context.Context, u model.Principal, in Input) (Source, FieldErrors, error)
	Update(ctx context.Context, u model.Principal, slug string, in Input, m patch.Mask) (Source, FieldErrors, error)
	Delete(ctx context.Context, u model.Principal, slug, etag string) error

	ListRoleBindings(ctx context.Context, u model.Principal, slug string, q RoleBindingQuery) (listing.Result[RoleBinding], error)
	GrantableRoles(ctx context.Context, u model.Principal, slug string) ([]rbac.GrantableRole, error)
	GrantRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (RoleBinding, bool, FieldErrors, error)
	RevokeRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (deleted bool, fieldErrs FieldErrors, err error)
	SetRoleBindings(ctx context.Context, u model.Principal, slug string, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error)
	SetRoleBindingManager(ctx context.Context, u model.Principal, slug, uid, manager string) (rolebinding.Binding, error)
	SetRoleManager(ctx context.Context, u model.Principal, slug string, in RoleMutationInput, manager string) (rolebinding.Binding, error)
	RoleBindingRevision(ctx context.Context, u model.Principal, slug string) (string, error)

	ResolveForFetch(ctx context.Context, u model.Principal, slug string) (raw store.Source, conn store.Connection, perms []string, err error)

	FetchData(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (data datasources.ReadResult, fieldErrs map[string]string, err error)
	FetchGraphData(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (data Histogram, fieldErrs map[string]string, err error)
	Autocomplete(ctx context.Context, u model.Principal, slug string, body []byte) (data any, fieldErrs map[string]string, err error)
	DiscoverJSONKeys(ctx context.Context, u model.Principal, slug string, body []byte) (data any, fieldErrs map[string]string, err error)
	FetchDataAndGraph(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (data datasources.DataAndGraph, fieldErrs map[string]string, err error)
	FetchFacets(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (data datasources.Facets, fieldErrs map[string]string, err error)
	ReadPage(ctx context.Context, u model.Principal, slug string, req PageRequest) (Page, map[string]string, error)
	PrepareTail(ctx context.Context, u model.Principal, slug string, req TailInput) (*Tail, map[string]string, error)
	ReadHistogram(ctx context.Context, u model.Principal, slug string, req HistogramRequest) (Histogram, map[string]string, error)
	ReadFacets(ctx context.Context, u model.Principal, slug string, req FacetsRequest) (datasources.Facets, map[string]string, error)
	SampleColumn(ctx context.Context, u model.Principal, slug string, req ColumnSampleRequest) (ColumnSample, map[string]string, error)
	ValidateQuery(ctx context.Context, u model.Principal, slug string, in datasources.QueryCheck) ([]datasources.Diagnostic, error)
	ScopeValues(ctx context.Context, u model.Principal, slug string, req ScopeValuesRequest) (datasources.DistinctResult, map[string]string, error)
	ListScope(ctx context.Context, u model.Principal, slug string, req datasources.ScopeListQuery) (datasources.ScopeList, map[string]string, error)
	ListStreams(ctx context.Context, u model.Principal, slug string, req datasources.StreamListQuery) (datasources.StreamList, error)
	ListContainers(ctx context.Context, u model.Principal, slug string) ([]datasources.Container, error)
	GetContextColumnData(ctx context.Context, u model.Principal, slug string, body []byte) (data any, fieldErrs map[string]string, err error)
	GetAllContextColumnsData(ctx context.Context, u model.Principal, slug string) (data any, err error)
	GetMetadataStatus(ctx context.Context, u model.Principal, slug string) (*datasources.MetadataStatus, error)
	GetCollectionStatus(ctx context.Context, u model.Principal, slug string) (datasources.CollectionStatus, error)
	ListCollectedPods(ctx context.Context, u model.Principal, slug string, q datasources.CollectedPodsQuery) (listing.Result[datasources.CollectedPod], error)
	GetStatus(ctx context.Context, u model.Principal, slug string) (datasources.Status, error)
}

type Store interface {
	rbac.BulkSourceRBACStore
	rbac.SourceRBACStore
	rbac.ConnectionRBACStore
	rbac.BulkConnectionRBACStore

	ListSourcesPage(ctx context.Context, in store.SourceListParams) ([]store.SourceListRow, int, error)
	GetSourceBySlug(ctx context.Context, slug string) (store.Source, error)
	GetConnection(ctx context.Context, id int64) (store.Connection, error)
	GetConnectionBySlug(ctx context.Context, slug string) (store.Connection, error)
	GetGuardrails(ctx context.Context, owner store.GuardrailsOwner) (store.Guardrails, error)
	CountRunningQueries(ctx context.Context, connectionID int64, sourceID *int64) (int, error)
	GetMaxConcurrentQueries(ctx context.Context, connectionID int64, sourceID *int64) (*int, error)
	CreateSource(ctx context.Context, in store.CreateSourceParams) (store.Source, error)
	UpdateSource(ctx context.Context, in store.UpdateSourceParams) error
	DeleteSourceBySlug(ctx context.Context, slug string) error
	GrantSourceRoleToUser(ctx context.Context, sourceID, userID int64, role string) error
	GrantSourceRoleToGroup(ctx context.Context, sourceID, groupID int64, role string) error
	RevokeSourceRoleFromUser(ctx context.Context, sourceID, userID int64, role string) (int, error)
	RevokeSourceRoleFromGroup(ctx context.Context, sourceID, groupID int64, role string) (int, error)
	ListSourceRoleBindingsBySource(ctx context.Context, sourceID int64) ([]store.SourceRoleBinding, error)
	ListSourceRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error)
	RoleBindingRevision(ctx context.Context, object store.RoleBindingObject, objectID int64) (string, error)
	GrantRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	GetUserByID(ctx context.Context, id int64) (store.User, error)
	GetGroupBySlug(ctx context.Context, slug string) (store.Group, error)
	GetGroupByID(ctx context.Context, id int64) (store.Group, error)

	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type SecretResolver interface {
	ResolveSecrets(ctx context.Context, conn store.Connection) (json.RawMessage, error)
}

func NewService(s Store, secrets SecretResolver, limiter Limiter, rec *audit.Recorder) Service {
	return &service{store: s, secrets: secrets, limiter: limiter, audit: rec}
}

type service struct {
	store   Store
	secrets SecretResolver
	limiter Limiter
	audit   *audit.Recorder
}

var listSortKeys = []store.SourceSort{
	store.SourceSortName,
	store.SourceSortSlug,
	store.SourceSortKind,
	store.SourceSortType,
	store.SourceSortConnection,
	store.SourceSortDescription,
	store.SourceSortCreatedAt,
	store.SourceSortUpdatedAt,
}

func listAccessPerm(a ListAccess) (string, error) {
	switch a {
	case "", ListAccessRead:
		return rbac.PermSourceRead, nil
	case ListAccessUse:
		return rbac.PermSourceUse, nil
	default:
		return "", listing.Invalid("access", "unknown value %q", string(a))
	}
}

func (svc *service) ListPage(ctx context.Context, u model.Principal, q ListQuery) (listing.Result[Source], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Source]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Source]{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, listSortKeys, store.SourceSortName)
	if err != nil {
		return listing.Result[Source]{}, err
	}
	if q.Type != "" && q.Type != TypeLogs && q.Type != TypeGeneric {
		return listing.Result[Source]{}, listing.Invalid("type", "unknown value %q", q.Type)
	}
	perm, err := listAccessPerm(q.Access)
	if err != nil {
		return listing.Result[Source]{}, err
	}
	fq, err := Filter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Source]{}, err
	}
	vis, err := rbac.SourceVisibility(ctx, svc.store, u, perm)
	if err != nil {
		return listing.Result[Source]{}, err
	}
	var connVis store.Visibility
	if fq.Where != "" || fq.Ordered || sortKey == store.SourceSortConnection {
		if connVis, err = rbac.ConnectionVisibility(ctx, svc.store, u, rbac.PermConnectionRead); err != nil {
			return listing.Result[Source]{}, err
		}
	}

	rows, total, err := svc.store.ListSourcesPage(ctx, store.SourceListParams{
		Visibility:           vis,
		ConnectionVisibility: connVis,
		Search:               search,
		Type:                 q.Type,
		Where:                fq.Where,
		Sort:                 sortKey,
		OrderColumn:          fq.OrderColumn,
		Desc:                 fq.DescOr(q.Sort.Desc),
		Window:               store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[Source]{}, err
	}
	if len(rows) == 0 {
		return listing.Result[Source]{Items: []Source{}, Total: total}, nil
	}

	ids := make([]int64, len(rows))
	var connIDs []int64
	for i, r := range rows {
		ids[i] = r.ID
		if r.ConnectionID != nil && !slices.Contains(connIDs, *r.ConnectionID) {
			connIDs = append(connIDs, *r.ConnectionID)
		}
	}
	permsByID, err := rbac.ComputeSourcePermissionsBulk(ctx, svc.store, u, ids)
	if err != nil {
		return listing.Result[Source]{}, err
	}
	connPerms, err := rbac.ComputeConnectionPermissionsBulk(ctx, svc.store, u, connIDs)
	if err != nil {
		return listing.Result[Source]{}, err
	}

	items := make([]Source, 0, len(rows))
	for _, r := range rows {
		entry, err := sourceFromStore(r.Source, permsByID[r.ID])
		if err != nil {
			return listing.Result[Source]{}, err
		}
		if r.ConnectionID != nil && r.ConnectionSlug != nil &&
			contains(connPerms[*r.ConnectionID], rbac.PermConnectionRead) {
			entry.Connection = &ConnectionRef{Slug: *r.ConnectionSlug, Name: *r.ConnectionName}
		}
		items = append(items, entry)
	}
	return listing.Result[Source]{Items: items, Total: total}, nil
}

func (svc *service) Get(ctx context.Context, u model.Principal, slug string) (Source, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Source{}, ErrNotFound
		}
		return Source{}, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return Source{}, err
	}
	if !contains(perms, rbac.PermSourceRead) {
		if a := audit.AttemptFrom(ctx); a != "" {
			svc.audit.Refuse(ctx, svc.store, rbac.Deny(ctx, u, rbac.PermSourceRead, true, nil), u, a, sourceTarget(row))
		}
		return Source{}, ErrNotFound
	}
	out, err := sourceFromStore(row, perms)
	if err != nil {
		return Source{}, err
	}
	if out.Connection, err = connectionRef(ctx, svc.store, u, row.ConnectionID); err != nil {
		return Source{}, err
	}
	return out, nil
}

type connectionReader interface {
	rbac.ConnectionRBACStore
	GetConnection(ctx context.Context, id int64) (store.Connection, error)
}

func connectionRef(ctx context.Context, s connectionReader, u model.Principal, id *int64) (*ConnectionRef, error) {
	if id == nil {
		return nil, nil
	}
	perms, err := rbac.ConnectionPermissionsFor(ctx, s, u, *id)
	if err != nil {
		return nil, err
	}
	if !contains(perms, rbac.PermConnectionRead) {
		return nil, nil
	}
	conn, err := s.GetConnection(ctx, *id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &ConnectionRef{Slug: conn.Slug, Name: conn.Name}, nil
}

// A foreign key proves the connection exists, not that it can serve this kind
// of source. Without this check a ClickHouse source can be bound to a
// Kubernetes connection: it persists, then fails later inside a query or a
// collector reconcile with an error about the configuration rather than about
// the pairing. The kind pair is a domain invariant, not a UI convenience, so
// it belongs here rather than in the wizard that happens to get it right.
func (svc *service) requireConnectionKind(ctx context.Context, s Store, u model.Principal, sourceKind string, connectionSlug string, current *int64) (int64, FieldErrors, error) {
	conn, err := s.GetConnectionBySlug(ctx, connectionSlug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, FieldErrors{"connection": connectionNotFoundMessage}, nil
		}
		return 0, nil, err
	}
	if current != nil && *current == conn.ID {
		return conn.ID, nil, nil
	}
	if err := rbac.RequireConnectionPermission(ctx, s, u, conn.ID, rbac.PermConnectionUse); err != nil {
		switch {
		case errors.Is(err, rbac.ErrHidden):
			return 0, FieldErrors{"connection": connectionNotFoundMessage}, nil
		case errors.Is(err, rbac.ErrForbidden):
		default:
			return 0, nil, err
		}
		if conn.Kind == sourceKind {
			return 0, FieldErrors{"connection": "insufficient permissions on connection"}, nil
		}
	}
	if conn.Kind != sourceKind {
		return 0, FieldErrors{"connection": fmt.Sprintf(
			"connection %q is a %s connection and cannot serve a %s source",
			conn.Slug, conn.Kind, sourceKind)}, nil
	}
	return conn.ID, nil, nil
}

func (svc *service) Create(ctx context.Context, u model.Principal, in Input) (Source, FieldErrors, error) {
	if err := rbac.RequireGlobalPermission(ctx, svc.store, u, rbac.PermGlobalCreateSource); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.SourceCreate, audit.Requested(audit.TargetSource, in.Slug))
		if errors.Is(err, rbac.ErrForbidden) {
			return Source{}, nil, ErrInsufficientPermissions
		}
		return Source{}, nil, err
	}

	if in.Slug == "" {
		generated, err := common.GenerateSlug(ctx, in.Name, "src", svc.sourceSlugTaken)
		if err != nil {
			return Source{}, nil, err
		}
		in.Slug = generated
	}

	if err := managed.Clean(in.ManagedBy); err != nil {
		return Source{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	label := managed.Initial(in.ManagedBy)
	in, fieldErrs := fitFixedSchema(in)
	if len(fieldErrs) > 0 {
		return Source{}, fieldErrs, nil
	}
	validated, fieldErrs := ValidateCreate(in.Kind, in)
	if len(fieldErrs) > 0 {
		return Source{}, fieldErrs, nil
	}

	if existing, err := svc.store.GetSourceBySlug(ctx, validated.Slug); err == nil && existing.ID != 0 {
		return Source{}, nil, ErrSlugTaken
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Source{}, nil, err
	}

	connectionID, fieldErrs, err := svc.requireConnectionKind(ctx, svc.store, u, validated.Kind, validated.Connection, nil)
	if err != nil {
		return Source{}, nil, err
	} else if len(fieldErrs) > 0 {
		return Source{}, fieldErrs, nil
	}
	if fieldErrs, err = svc.checkRowFilter(ctx, *validated, connectionID, 0); err != nil || len(fieldErrs) > 0 {
		return Source{}, fieldErrs, err
	}

	var out Source
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if fieldErrs, err = svc.checkScopeLinks(ctx, tx, u, validated.Scope, nil); err != nil || len(fieldErrs) > 0 {
			return err
		}
		params, err := createParams(*validated, connectionID)
		if err != nil {
			return err
		}
		params.ManagedBy = label
		created, err := tx.CreateSource(ctx, params)
		if err != nil {
			return err
		}
		if err := tx.GrantSourceRoleToUser(ctx, created.ID, u.ID, rbac.RoleSourceOwner); err != nil {
			return err
		}
		after, err := projectSource(ctx, tx, created)
		if err != nil {
			return err
		}
		actor, target := audit.ActorFrom(u), sourceTarget(created)
		if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.SourceCreate, Actor: actor, Target: target}, nil, after); err != nil {
			return err
		}
		if _, err := svc.audit.Record(ctx, tx, audit.Event{
			Action:  audit.SourceRoleGrant,
			Actor:   actor,
			Target:  target,
			Subject: audit.SubjectOf(u.Kind, u.ID, u.Username),
			Details: map[string]any{"role": rbac.RoleSourceOwner},
		}); err != nil {
			return err
		}
		tx.AfterCommit(datasources.NotifyConfigChanged)
		out, err = load(ctx, tx, u, created.Slug)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrSourceSlugTaken) {
			return Source{}, nil, ErrSlugTaken
		}
		return Source{}, nil, err
	}
	if len(fieldErrs) > 0 {
		return Source{}, fieldErrs, nil
	}
	return out, nil, nil
}

func (svc *service) sourceSlugTaken(ctx context.Context, slug string) (bool, error) {
	_, err := svc.store.GetSourceBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (svc *service) Update(ctx context.Context, u model.Principal, slug string, in Input, m patch.Mask) (Source, FieldErrors, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Source{}, nil, ErrNotFound
		}
		return Source{}, nil, err
	}
	if err := rbac.RequireSourcePermission(ctx, svc.store, u, row.ID, rbac.PermSourceEdit); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.SourceUpdate, sourceTarget(row))
		if errors.Is(err, rbac.ErrHidden) {
			return Source{}, nil, ErrNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return Source{}, nil, ErrInsufficientPermissions
		}
		return Source{}, nil, err
	}
	if in.Slug != "" && in.Slug != row.Slug {
		return Source{}, FieldErrors{"slug": common.SlugImmutableMessage}, nil
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		return Source{}, FieldErrors{managed.Field: err.Error()}, nil
	}

	var fieldErrs FieldErrors
	var warnings []string
	var out Source
	var checked, unchecked rowFilterTarget
	var pending ValidatedInput
	save := func(tx store.Store) error {
		unchecked = rowFilterTarget{}
		existing, err := tx.GetSourceForUpdate(ctx, row.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(in.Etag, existing.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, existing.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		current, err := inputFromRow(ctx, tx, existing)
		if err != nil {
			return err
		}
		merged, errs := applyPatch(current, in, m)
		if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		merged, errs = fitFixedSchema(merged)
		if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		validated, errs := ValidateCreate(existing.Kind, merged)
		delete(errs, "slug")
		if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		connectionID, errs, err := svc.requireConnectionKind(ctx, tx, u, validated.Kind, validated.Connection, existing.ConnectionID)
		if err != nil {
			return err
		} else if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		if errs, err = svc.checkScopeLinks(ctx, tx, u, validated.Scope, current.Scope); err != nil {
			return err
		} else if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		if warnings, err = savedViewWarnings(ctx, tx, existing.ID, validated.Scope, current.Scope); err != nil {
			return err
		}
		stored := rowFilterTarget{}
		if existing.ConnectionID != nil {
			stored = rowFilterTargetOf(current.Data, *existing.ConnectionID)
		}
		next := rowFilterTargetOf(validated.Data, connectionID)
		if next.filter != "" && next.filter != rowFilterOf(current.Data) {
			perms, err := rbac.SourcePermissionsFor(ctx, tx, u, existing.ID)
			if err != nil {
				return err
			}
			if !contains(perms, rbac.PermSourceUse) {
				fieldErrs = FieldErrors{"row_filter": rowFilterNeedsUseMessage}
				return nil
			}
		}
		if next != (rowFilterTarget{}) && next != stored && next != checked {
			unchecked, pending = next, *validated
			return nil
		}
		params, err := updateParams(existing.ID, *validated, connectionID)
		if err != nil {
			return err
		}
		params.ManagedBy = label
		before, err := projectSource(ctx, tx, existing)
		if err != nil {
			return err
		}
		err = tx.KeepIf(ctx, func(tx store.Store) (bool, error) {
			if err := tx.UpdateSource(ctx, params); err != nil {
				return false, err
			}
			updated, err := tx.GetSourceForUpdate(ctx, row.ID)
			if err != nil {
				return false, err
			}
			if updated.Etag == existing.Etag {
				return false, nil
			}
			after, err := projectSource(ctx, tx, updated)
			if err != nil {
				return false, err
			}
			tx.AfterCommit(datasources.NotifyConfigChanged)
			return true, svc.audit.Change(ctx, tx,
				audit.Event{Action: audit.SourceUpdate, Actor: audit.ActorFrom(u), Target: sourceTarget(updated)}, before, after)
		})
		if err != nil {
			return err
		}
		out, err = load(ctx, tx, u, slug)
		return err
	}
	for {
		err = audit.InTx(ctx, svc.store, save)
		if err != nil || len(fieldErrs) > 0 || unchecked == (rowFilterTarget{}) {
			break
		}
		if fieldErrs, err = svc.checkRowFilter(ctx, pending, unchecked.connectionID, row.ID); err != nil || len(fieldErrs) > 0 {
			break
		}
		checked = unchecked
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Source{}, nil, ErrNotFound
		}
		return Source{}, nil, err
	}
	if len(fieldErrs) > 0 {
		return Source{}, fieldErrs, nil
	}
	out.Warnings = warnings
	return out, nil, nil
}

func load(ctx context.Context, s store.Store, u model.Principal, slug string) (Source, error) {
	row, err := s.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Source{}, ErrNotFound
		}
		return Source{}, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, s, u, row.ID)
	if err != nil {
		return Source{}, err
	}
	out, err := sourceFromStore(row, perms)
	if err != nil {
		return Source{}, err
	}
	if out.Connection, err = connectionRef(ctx, s, u, row.ConnectionID); err != nil {
		return Source{}, err
	}
	return out, nil
}

func (svc *service) Delete(ctx context.Context, u model.Principal, slug, etag string) error {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	if err := rbac.RequireSourcePermission(ctx, svc.store, u, row.ID, rbac.PermSourceDelete); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.SourceDelete, sourceTarget(row))
		if errors.Is(err, rbac.ErrHidden) {
			return ErrNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return ErrInsufficientPermissions
		}
		return err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if _, err := tx.ListOAuthConnectionIDsOfSourceForUpdate(ctx, row.ID); err != nil {
			return err
		}
		existing, err := tx.GetSourceForUpdate(ctx, row.ID)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, existing.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, existing.ManagedBy); err != nil {
			return err
		}
		if used, err := tx.CountScopeReferences(ctx, existing.Slug); err != nil {
			return err
		} else if used > 0 {
			return ErrUsedByScope
		}
		before, err := projectSource(ctx, tx, existing)
		if err != nil {
			return err
		}
		actor := audit.ActorFrom(u)
		reason := "source " + existing.Slug + " deleted"
		views, err := tx.ListPersonalViewsBySource(ctx, existing.ID)
		if err != nil {
			return err
		}
		for _, v := range views {
			if _, err := svc.audit.Record(ctx, tx, audit.Event{
				Action:  audit.UserSavedViewDelete,
				Reason:  reason,
				Actor:   actor,
				Target:  audit.TargetOf(audit.TargetUser, v.OwnerID, v.OwnerName),
				Details: map[string]any{"saved_view": v.Slug, "name": v.Name, "source": existing.Slug},
			}); err != nil {
				return err
			}
		}
		if err := revokeGrantsOnlyFor(ctx, svc.audit, tx, actor, existing, reason); err != nil {
			return err
		}
		if err := svc.audit.TokenScopesGone(ctx, tx, actor, audit.TargetSource, existing.ID, existing.Slug); err != nil {
			return err
		}
		if err := tx.DeleteSourceBySlug(ctx, existing.Slug); err != nil {
			return err
		}
		if err := svc.audit.Change(ctx, tx,
			audit.Event{Action: audit.SourceDelete, Actor: actor, Target: sourceTarget(existing)}, before, nil); err != nil {
			return err
		}
		tx.AfterCommit(datasources.NotifyConfigChanged)
		return svc.audit.Deleted(ctx, tx, audit.TargetSource, existing.ID)
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func (svc *service) requireGrant(ctx context.Context, u model.Principal, slug string, action audit.Action) (store.Source, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Source{}, ErrNotFound
		}
		return store.Source{}, err
	}
	if err := rbac.RequireSourcePermission(ctx, svc.store, u, row.ID, rbac.PermSourceGrant); err != nil {
		if action != "" {
			svc.audit.Refuse(ctx, svc.store, err, u, action, sourceTarget(row))
		}
		return store.Source{}, grantError(err)
	}
	return row, nil
}

func grantError(err error) error {
	var denied *rbac.DeniedError
	switch {
	case !errors.As(err, &denied):
		return err
	case errors.Is(err, rbac.ErrHidden):
		return ErrNotFound
	default:
		return ErrInsufficientPermissions
	}
}

func (svc *service) authority(u model.Principal, id int64) rolebinding.Authority {
	return rolebinding.Authority{Caller: u, Held: func(ctx context.Context, tx store.Store) ([]string, error) {
		if err := rbac.RequireSourcePermission(ctx, tx, u, id, rbac.PermSourceGrant); err != nil {
			return nil, err
		}
		return rbac.SourcePermissionsFor(ctx, tx, u, id)
	}}
}

func (svc *service) GrantableRoles(ctx context.Context, u model.Principal, slug string) ([]rbac.GrantableRole, error) {
	row, err := svc.requireGrant(ctx, u, slug, "")
	if err != nil {
		return nil, err
	}
	held, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return nil, err
	}
	if held, err = rbac.ObjectHeldForCoverage(ctx, svc.store, u, held); err != nil {
		return nil, err
	}
	return rbac.GrantableRoles(ctx, svc.store, rbac.RoleKindSource, held)
}

func (svc *service) ListRoleBindings(ctx context.Context, u model.Principal, slug string, q RoleBindingQuery) (listing.Result[RoleBinding], error) {
	row, err := svc.requireGrant(ctx, u, slug, "")
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	params, err := rolebinding.Params(store.RoleBindingObjectSource, row.ID, q)
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	rows, total, err := svc.store.ListSourceRoleBindingsPage(ctx, params)
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	out := make([]RoleBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, roleBindingFromRow(row.Slug, r))
	}
	return listing.Result[RoleBinding]{Items: out, Total: total}, nil
}

func roleBindingFromRow(source string, r store.RoleBindingRow) RoleBinding {
	b := rolebinding.FromRow(r)
	rb := RoleBinding{Role: r.Role, Source: source, Subject: b.Subject, CreatedAt: b.CreatedAt, UID: r.UID, ManagedBy: r.ManagedBy}
	switch {
	case r.UserID != nil:
		rb.User = &RoleBindingUser{ID: *r.UserID, Username: deref(r.Username), Kind: deref(r.UserKind), FirstName: deref(r.FirstName), LastName: deref(r.LastName)}
	case r.GroupID != nil:
		rb.Group = &RoleBindingGroup{ID: *r.GroupID, Slug: deref(r.GroupSlug), Name: deref(r.GroupName)}
	}
	return rb
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func validateRoleMutation(in RoleMutationInput, known bool) FieldErrors {
	errs := FieldErrors{}
	switch store.RoleBindingSubject(in.Subject.Kind) {
	case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount, store.RoleBindingSubjectGroup:
	default:
		errs["subject"] = "subject kind must be 'user', 'service_account' or 'group'"
	}
	if in.Subject.Name == "" {
		errs["subject"] = "subject name is required"
	}
	if in.Role == "" {
		errs["role"] = "role is required"
	} else if !known {
		errs["role"] = fmt.Sprintf("unknown source role: %q", in.Role)
	}
	return errs
}

func (svc *service) roleKey(ctx context.Context, u model.Principal, slug string, in RoleMutationInput, action audit.Action) (store.Source, store.RoleBindingKey, FieldErrors, error) {
	row, err := svc.requireGrant(ctx, u, slug, action)
	if err != nil {
		return store.Source{}, store.RoleBindingKey{}, nil, err
	}
	_, known, err := rbac.ResolveRole(ctx, svc.store, rbac.RoleKindSource, in.Role)
	if err != nil {
		return store.Source{}, store.RoleBindingKey{}, nil, err
	}
	if errs := validateRoleMutation(in, known); len(errs) > 0 {
		return store.Source{}, store.RoleBindingKey{}, errs, nil
	}
	key, msg, err := rolebinding.Resolve(ctx, svc.store, row.ID, in.Subject, in.Role)
	if err != nil {
		return store.Source{}, store.RoleBindingKey{}, nil, err
	}
	if msg != "" {
		return store.Source{}, store.RoleBindingKey{}, FieldErrors{"subject": msg}, nil
	}
	return row, key, nil, nil
}

func (svc *service) GrantRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (RoleBinding, bool, FieldErrors, error) {
	row, key, errs, err := svc.roleKey(ctx, u, slug, in, audit.SourceRoleGrant)
	if errs != nil || err != nil {
		return RoleBinding{}, false, errs, err
	}
	stored, created, err := rolebinding.GrantAs(ctx, svc.audit, svc.store, svc.authority(u, row.ID), svc.roleMutation(u, row, key, in))
	if errors.Is(err, rolebinding.ErrRoleGone) {
		return RoleBinding{}, false, FieldErrors{"role": fmt.Sprintf("unknown source role: %q", in.Role)}, nil
	}
	if err != nil {
		return RoleBinding{}, false, nil, grantError(err)
	}
	return roleBindingFromRow(row.Slug, stored), created, nil, nil
}

func (svc *service) RevokeRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (bool, FieldErrors, error) {
	row, key, errs, err := svc.roleKey(ctx, u, slug, in, audit.SourceRoleRevoke)
	if errs != nil || err != nil {
		return false, errs, err
	}
	removed, err := rolebinding.RevokeAs(ctx, svc.audit, svc.store, svc.authority(u, row.ID), svc.roleMutation(u, row, key, in))
	if err != nil {
		return false, nil, grantError(err)
	}
	return removed, nil, nil
}

func (svc *service) roleMutation(u model.Principal, row store.Source, key store.RoleBindingKey, in RoleMutationInput) rolebinding.Mutation {
	return rolebinding.Mutation{
		Object:  store.RoleBindingObjectSource,
		Key:     key,
		Slug:    row.Slug,
		Subject: in.Subject,
		Actor:   audit.ActorFrom(u),
		Options: in.Options,
	}
}

func (svc *service) ResolveForFetch(ctx context.Context, u model.Principal, slug string) (store.Source, store.Connection, []string, error) {
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Source{}, store.Connection{}, nil, ErrNotFound
		}
		return store.Source{}, store.Connection{}, nil, err
	}
	perms, err := rbac.SourcePermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return store.Source{}, store.Connection{}, nil, err
	}
	if !contains(perms, rbac.PermSourceRead) {
		return store.Source{}, store.Connection{}, nil, ErrNotFound
	}
	if !contains(perms, rbac.PermSourceUse) {
		return store.Source{}, store.Connection{}, nil, ErrInsufficientPermissions
	}
	if row.ConnectionID == nil {
		return store.Source{}, store.Connection{}, nil, ErrNotFound
	}
	conn, err := svc.store.GetConnection(ctx, *row.ConnectionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Source{}, store.Connection{}, nil, ErrNotFound
		}
		return store.Source{}, store.Connection{}, nil, err
	}
	return row, conn, perms, nil
}

func (svc *service) RoleBindingRevision(ctx context.Context, u model.Principal, slug string) (string, error) {
	row, err := svc.requireGrant(ctx, u, slug, "")
	if err != nil {
		return "", err
	}
	return svc.store.RoleBindingRevision(ctx, store.RoleBindingObjectSource, row.ID)
}

func (svc *service) SetRoleBindings(ctx context.Context, u model.Principal, slug string, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error) {
	row, err := svc.requireGrant(ctx, u, slug, audit.SourceRoleGrant)
	if err != nil {
		return rolebinding.SetResult{}, nil, err
	}
	res, errs, err := rolebinding.Set(ctx, svc.audit, svc.store, svc.bindingSet(u, row), in)
	return res, errs, grantError(err)
}

func (svc *service) bindingSet(u model.Principal, row store.Source) rolebinding.SetTarget {
	return rolebinding.SetTarget{
		Object:    store.RoleBindingObjectSource,
		ObjectID:  row.ID,
		Slug:      row.Slug,
		Authority: svc.authority(u, row.ID),
		What:      "source",
	}
}

func (svc *service) SetRoleBindingManager(ctx context.Context, u model.Principal, slug, uid, manager string) (rolebinding.Binding, error) {
	row, err := svc.requireGrant(ctx, u, slug, audit.SourceRoleGrant)
	if err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManager(ctx, svc.audit, svc.store, svc.bindingSet(u, row), uid, manager)
	return b, grantError(err)
}

func (svc *service) SetRoleManager(ctx context.Context, u model.Principal, slug string, in RoleMutationInput, manager string) (rolebinding.Binding, error) {
	row, err := svc.requireGrant(ctx, u, slug, audit.SourceRoleGrant)
	if err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManagerOf(ctx, svc.audit, svc.store, svc.bindingSet(u, row), in.Subject, in.Role, manager)
	return b, grantError(err)
}
