package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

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

const SlugTakenMessage = "Connection with that slug already exist"

const NotFoundMessage = "connection not found or you have no permission to read it"

var (
	ErrNotFound = errors.New("connections: not found")

	ErrSlugTaken = errors.New("connections: slug taken")

	ErrInsufficientPermissions = errors.New("connections: insufficient permissions")

	ErrInUse = errors.New("connections: in use by sources")
)

type FieldErrors = map[string]string

type Service interface {
	ListPage(ctx context.Context, u model.Principal, q ListQuery) (listing.Result[Connection], error)
	Get(ctx context.Context, u model.Principal, slug string) (Connection, error)
	Create(ctx context.Context, u model.Principal, in Input) (Connection, FieldErrors, error)
	Update(ctx context.Context, u model.Principal, slug string, in Input, m patch.Mask, rt Retarget) (Connection, FieldErrors, error)
	Delete(ctx context.Context, u model.Principal, slug, etag string) (sourceCount int, err error)

	ListRoleBindings(ctx context.Context, u model.Principal, slug string, q RoleBindingQuery) (listing.Result[RoleBinding], error)
	GrantableRoles(ctx context.Context, u model.Principal, slug string) ([]rbac.GrantableRole, error)

	GrantRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (RoleBinding, bool, FieldErrors, error)

	RevokeRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (deleted bool, fieldErrs FieldErrors, err error)
	SetRoleBindings(ctx context.Context, u model.Principal, slug string, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error)
	SetRoleBindingManager(ctx context.Context, u model.Principal, slug, uid, manager string) (rolebinding.Binding, error)
	SetRoleManager(ctx context.Context, u model.Principal, slug string, in RoleMutationInput, manager string) (rolebinding.Binding, error)
	RoleBindingRevision(ctx context.Context, u model.Principal, slug string) (string, error)
}

type Store interface {
	rbac.BulkConnectionRBACStore
	rbac.ConnectionRBACStore

	ListConnectionsPage(ctx context.Context, in store.ConnectionListParams) ([]store.Connection, int, error)
	GetConnection(ctx context.Context, id int64) (store.Connection, error)
	GetConnectionBySlug(ctx context.Context, slug string) (store.Connection, error)
	GetConnectionForUpdate(ctx context.Context, id int64) (store.Connection, error)
	CreateConnection(ctx context.Context, in store.CreateConnectionParams) (store.Connection, error)
	UpdateConnection(ctx context.Context, in store.UpdateConnectionParams) error
	UpdateConnectionSecrets(ctx context.Context, id int64, secrets []byte) error
	DeleteConnection(ctx context.Context, id int64) error
	CountSourcesByConnection(ctx context.Context, connectionID int64) (int, error)
	GrantConnectionRoleToUser(ctx context.Context, connectionID, userID int64, role string) error
	GrantConnectionRoleToGroup(ctx context.Context, connectionID, groupID int64, role string) error
	RevokeConnectionRoleFromUser(ctx context.Context, connectionID, userID int64, role string) (int, error)
	RevokeConnectionRoleFromGroup(ctx context.Context, connectionID, groupID int64, role string) (int, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	GetUserByID(ctx context.Context, id int64) (store.User, error)
	GetGroupBySlug(ctx context.Context, slug string) (store.Group, error)
	GetGroupByID(ctx context.Context, id int64) (store.Group, error)
	ListConnectionRoleBindingsByConnection(ctx context.Context, connectionID int64) ([]store.ConnectionRoleBinding, error)
	ListConnectionRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error)
	RoleBindingRevision(ctx context.Context, object store.RoleBindingObject, objectID int64) (string, error)
	GrantRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error)

	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

func NewService(s Store, secrets *Secrets, rec *audit.Recorder) Service {
	return &service{store: s, secrets: secrets, audit: rec}
}

type service struct {
	store   Store
	secrets *Secrets
	audit   *audit.Recorder
}

func (svc *service) resolve(ctx context.Context, slug string) (store.Connection, error) {
	row, err := svc.store.GetConnectionBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Connection{}, ErrNotFound
		}
		return store.Connection{}, err
	}
	return row, nil
}

var listSortKeys = []store.ConnectionSort{
	store.ConnectionSortName,
	store.ConnectionSortSlug,
	store.ConnectionSortKind,
	store.ConnectionSortDescription,
	store.ConnectionSortCreatedAt,
	store.ConnectionSortUpdatedAt,
}

func listAccessPerm(a ListAccess) (string, error) {
	switch a {
	case "", ListAccessRead:
		return rbac.PermConnectionRead, nil
	case ListAccessUse:
		return rbac.PermConnectionUse, nil
	default:
		return "", listing.Invalid("access", "unknown value %q", string(a))
	}
}

func (svc *service) ListPage(ctx context.Context, u model.Principal, q ListQuery) (listing.Result[Connection], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, listSortKeys, store.ConnectionSortName)
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	perm, err := listAccessPerm(q.Access)
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	if q.Kind != "" && !slices.Contains(datasources.Kinds(), q.Kind) {
		return listing.Result[Connection]{}, listing.Invalid("kind", "unknown value %q", q.Kind)
	}
	fq, err := Filter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	vis, err := rbac.ConnectionVisibility(ctx, svc.store, u, perm)
	if err != nil {
		return listing.Result[Connection]{}, err
	}

	rows, total, err := svc.store.ListConnectionsPage(ctx, store.ConnectionListParams{
		Visibility:  vis,
		Search:      search,
		Kind:        q.Kind,
		Where:       fq.Where,
		Sort:        sortKey,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.DescOr(q.Sort.Desc),
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	if len(rows) == 0 {
		return listing.Result[Connection]{Items: []Connection{}, Total: total}, nil
	}

	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	permsByID, err := rbac.ComputeConnectionPermissionsBulk(ctx, svc.store, u, ids)
	if err != nil {
		return listing.Result[Connection]{}, err
	}
	items := make([]Connection, 0, len(rows))
	for _, r := range rows {
		conn, err := connectionFromStore(r, permsByID[r.ID])
		if err != nil {
			return listing.Result[Connection]{}, err
		}
		items = append(items, conn)
	}
	return listing.Result[Connection]{Items: items, Total: total}, nil
}

func (svc *service) Get(ctx context.Context, u model.Principal, slug string) (Connection, error) {
	row, err := svc.resolve(ctx, slug)
	if err != nil {
		return Connection{}, err
	}
	perms, err := rbac.ConnectionPermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return Connection{}, err
	}
	if !containsString(perms, rbac.PermConnectionRead) {
		if a := audit.AttemptFrom(ctx); a != "" {
			svc.audit.Refuse(ctx, svc.store, rbac.Deny(ctx, u, rbac.PermConnectionRead, true, nil), u, a, connectionTarget(row))
		}
		return Connection{}, ErrNotFound
	}
	return connectionFromStore(row, perms)
}

func (svc *service) Create(ctx context.Context, u model.Principal, in Input) (Connection, FieldErrors, error) {
	if err := rbac.RequireGlobalPermission(ctx, svc.store, u, rbac.PermGlobalCreateConnection); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.ConnectionCreate, audit.Requested(audit.TargetConnection, in.Slug))
		if errors.Is(err, rbac.ErrForbidden) {
			return Connection{}, nil, ErrInsufficientPermissions
		}
		return Connection{}, nil, err
	}
	var unchecked FieldErrors
	if in.Secrets, unchecked = withUnchecked(ctx, in.Secrets, in.Unchecked); unchecked != nil {
		return Connection{}, unchecked, nil
	}

	if in.Slug == "" {
		generated, err := common.GenerateSlug(ctx, in.Name, "conn", svc.slugTaken)
		if err != nil {
			return Connection{}, nil, err
		}
		in.Slug = generated
	}
	if errs := validateTopLevel(in); len(errs) > 0 {
		return Connection{}, errs, nil
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		return Connection{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	if errs := validateData(in.Kind, in.Data); len(errs) > 0 {
		return Connection{}, errs, nil
	}
	if errs, err := ValidateSecretInput(in.Kind, in.Secrets); err != nil {
		return Connection{}, nil, err
	} else if len(errs) > 0 {
		return Connection{}, errs, nil
	}
	if errs := foreignSecrets(in.Kind, in.Data, in.Secrets); len(errs) > 0 {
		return Connection{}, errs, nil
	}
	bag := mergeSecrets(in.Kind, in.Data, nil, in.Secrets)
	if errs := validateSecretBag(in.Kind, in.Data, bag); len(errs) > 0 {
		return Connection{}, errs, nil
	}
	data, err := encodeData(in.Data)
	if err != nil {
		return Connection{}, nil, err
	}

	var out Connection
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		row, err := tx.CreateConnection(ctx, store.CreateConnectionParams{
			Kind:        in.Kind,
			Slug:        in.Slug,
			Name:        in.Name,
			Description: in.Description,
			Data:        data,
			ManagedBy:   managed.Initial(in.ManagedBy),
		})
		if err != nil {
			return err
		}
		sealed, err := svc.secrets.seal(ctx, row.ID, row.Kind, bag, nextRevisions(nil, nil, false, bag, time.Now()))
		if err != nil {
			return err
		}
		if len(sealed) > 0 {
			if err := tx.UpdateConnectionSecrets(ctx, row.ID, sealed); err != nil {
				return err
			}
		}
		if err := tx.GrantConnectionRoleToUser(ctx, row.ID, u.ID, rbac.RoleConnectionOwner); err != nil {
			return fmt.Errorf("grant owner role: %w", err)
		}
		actor, target := audit.ActorFrom(u), connectionTarget(row)
		if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.ConnectionCreate, Actor: actor, Target: target},
			nil, projectConnection(row.Kind, row.Name, row.Description, row.ManagedBy, in.Data, bag)); err != nil {
			return err
		}
		if _, err := svc.audit.Record(ctx, tx, audit.Event{
			Action:  audit.ConnectionRoleGrant,
			Actor:   actor,
			Target:  target,
			Subject: audit.SubjectOf(u.Kind, u.ID, u.Username),
			Details: map[string]any{"role": rbac.RoleConnectionOwner},
		}); err != nil {
			return err
		}
		tx.AfterCommit(datasources.NotifyConfigChanged)
		out, err = load(ctx, tx, u, row.ID)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrConnectionSlugTaken) {
			return Connection{}, nil, ErrSlugTaken
		}
		return Connection{}, nil, err
	}
	return out, nil, nil
}

func load(ctx context.Context, s store.Store, u model.Principal, id int64) (Connection, error) {
	row, err := s.GetConnection(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Connection{}, ErrNotFound
		}
		return Connection{}, err
	}
	perms, err := rbac.ConnectionPermissionsFor(ctx, s, u, id)
	if err != nil {
		return Connection{}, err
	}
	return connectionFromStore(row, perms)
}

func (svc *service) slugTaken(ctx context.Context, slug string) (bool, error) {
	_, err := svc.store.GetConnectionBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (svc *service) Update(ctx context.Context, u model.Principal, slug string, in Input, m patch.Mask, rt Retarget) (Connection, FieldErrors, error) {
	current, err := svc.resolve(ctx, slug)
	if err != nil {
		return Connection{}, nil, err
	}
	id := current.ID
	if err := rbac.RequireConnectionPermission(ctx, svc.store, u, id, rbac.PermConnectionEdit); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.ConnectionUpdate, connectionTarget(current))
		if errors.Is(err, rbac.ErrHidden) {
			return Connection{}, nil, ErrNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return Connection{}, nil, ErrInsufficientPermissions
		}
		return Connection{}, nil, err
	}
	if _, errs := withUnchecked(ctx, nil, in.Unchecked); errs != nil {
		return Connection{}, errs, nil
	}
	if in.Slug != "" && in.Slug != current.Slug {
		return Connection{}, FieldErrors{"slug": common.SlugImmutableMessage}, nil
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		return Connection{}, FieldErrors{managed.Field: err.Error()}, nil
	}

	var fieldErrs FieldErrors
	var out Connection
	etag, unchecked, sentLabel := in.Etag, in.Unchecked, in.ManagedBy
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		existing, err := tx.GetConnectionForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, existing.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, existing.ManagedBy, sentLabel)
		if err != nil {
			return err
		}
		storedData, _ := decodeStoredData(existing.Kind, existing.Data)
		merged, errs := applyPatch(existing, storedData, in, m)
		if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		in = merged
		in.Secrets, _ = withUnchecked(ctx, in.Secrets, unchecked)
		if errs, err := checkAuthModeSwitch(ctx, tx, u, storedData, in.Data); err != nil {
			return err
		} else if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		if errs := validateTopLevel(in); len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		if errs := validateData(in.Kind, in.Data); len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		incoming := in.Secrets
		if errs, err := ValidateSecretInput(in.Kind, incoming); err != nil {
			return err
		} else if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		if errs := foreignSecrets(in.Kind, in.Data, incoming); len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		retargeted, errs := checkRetarget(existing, storedData, in.Data, incoming, false)
		if len(errs) > 0 && rt == RetargetIfPermitted {
			permitted, err := mayRetarget(ctx, tx, u, id)
			if err != nil {
				return err
			}
			if permitted {
				retargeted, errs = checkRetarget(existing, storedData, in.Data, incoming, true)
			}
		}
		if len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		var stored secretBag
		reseal := patchCoversEverySecret(in.Kind, in.Data, incoming)
		if !reseal {
			stored, err = svc.secrets.open(ctx, existing)
			if err != nil {
				return err
			}
		}
		bag := mergeSecrets(in.Kind, in.Data, stored, incoming)
		if errs := validateSecretBag(in.Kind, in.Data, bag); len(errs) > 0 {
			fieldErrs = errs
			return nil
		}
		data, err := encodeData(in.Data)
		if err != nil {
			return err
		}
		before := stored
		beforeReadable := true
		if reseal {
			if before, err = svc.secrets.open(ctx, existing); err != nil {
				before = unreadableSecrets(bag)
				beforeReadable = false
			}
		}
		before = secretsBefore(ctx, before, incoming)
		sealed := existing.Secrets
		if reseal || !maps.Equal(bag, before) {
			_, prevRevs, _ := storedSecretState(existing.Secrets)
			sealed, err = svc.secrets.seal(ctx, id, in.Kind, bag, nextRevisions(prevRevs, before, beforeReadable, bag, time.Now()))
			if err != nil {
				return err
			}
		}
		if beforeReadable && existing.ManagedBy == label && unchanged(existing, in, data, before, bag) {
			out, err = load(ctx, tx, u, id)
			return err
		}
		if err := tx.UpdateConnection(ctx, store.UpdateConnectionParams{
			ID:          id,
			Kind:        in.Kind,
			Name:        in.Name,
			Description: in.Description,
			Data:        data,
			Secrets:     sealed,
			ManagedBy:   label,
		}); err != nil {
			return err
		}
		if err := RecordRetarget(ctx, svc.audit, tx, u, existing, RetargetOnUpdate, retargeted); err != nil {
			return err
		}
		if err := svc.audit.Change(ctx, tx,
			audit.Event{Action: audit.ConnectionUpdate, Actor: audit.ActorFrom(u), Target: connectionTarget(existing)},
			projectConnection(existing.Kind, existing.Name, existing.Description, existing.ManagedBy, storedData, before),
			projectConnection(in.Kind, in.Name, in.Description, label, in.Data, bag)); err != nil {
			return err
		}
		tx.AfterCommit(datasources.NotifyConfigChanged)
		out, err = load(ctx, tx, u, id)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Connection{}, nil, ErrNotFound
		}
		return Connection{}, nil, err
	}
	if len(fieldErrs) > 0 {
		return Connection{}, fieldErrs, nil
	}
	return out, nil, nil
}

func unchanged(existing store.Connection, in Input, data []byte, before, after secretBag) bool {
	return existing.Kind == in.Kind && existing.Name == in.Name && existing.Description == in.Description &&
		sameData(existing.Data, data) && maps.Equal(before, after)
}

const droppedHashKey = "kubeconfig_hash"

func sameData(a, b []byte) bool {
	var x, y map[string]any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	delete(x, droppedHashKey)
	delete(y, droppedHashKey)
	return reflect.DeepEqual(x, y)
}

func (svc *service) Delete(ctx context.Context, u model.Principal, slug, etag string) (int, error) {
	row, err := svc.resolve(ctx, slug)
	if err != nil {
		return 0, err
	}
	id := row.ID
	if err := rbac.RequireConnectionPermission(ctx, svc.store, u, id, rbac.PermConnectionDelete); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, u, audit.ConnectionDelete, connectionTarget(row))
		if errors.Is(err, rbac.ErrHidden) {
			return 0, ErrNotFound
		}
		if errors.Is(err, rbac.ErrForbidden) {
			return 0, ErrInsufficientPermissions
		}
		return 0, err
	}

	var sourceCount int
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		existing, err := tx.GetConnectionForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, existing.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, existing.ManagedBy); err != nil {
			return err
		}
		n, err := tx.CountSourcesByConnection(ctx, id)
		if err != nil {
			return err
		}
		if n > 0 {
			sourceCount = n
			return ErrInUse
		}
		bag, err := svc.secrets.open(ctx, existing)
		if err != nil {
			bag = secretBag{}
		}
		storedData, _ := decodeStoredData(existing.Kind, existing.Data)
		actor := audit.ActorFrom(u)
		if err := svc.audit.TokenScopesGone(ctx, tx, actor, audit.TargetConnection, id, existing.Slug); err != nil {
			return err
		}
		if err := tx.DeleteConnection(ctx, id); err != nil {
			return err
		}
		if err := svc.audit.Change(ctx, tx,
			audit.Event{Action: audit.ConnectionDelete, Actor: actor, Target: connectionTarget(existing)},
			projectConnection(existing.Kind, existing.Name, existing.Description, existing.ManagedBy, storedData, bag), nil); err != nil {
			return err
		}
		tx.AfterCommit(datasources.NotifyConfigChanged)
		return svc.audit.Deleted(ctx, tx, audit.TargetConnection, id)
	})
	if err != nil {
		if errors.Is(err, ErrInUse) {
			return sourceCount, ErrInUse
		}
		if errors.Is(err, store.ErrNotFound) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return 0, nil
}

func validateTopLevel(in Input) FieldErrors {
	errs := FieldErrors{}
	if strings.TrimSpace(in.Name) == "" {
		errs["name"] = "name is required"
	}
	if errMsg := validateSlug(in.Slug); errMsg != "" {
		errs["slug"] = errMsg
	}
	if in.Kind == "" {
		errs["kind"] = "kind is required"
	} else if !containsString(SupportedKinds, in.Kind) {
		errs["kind"] = kindUnsupportedMessage
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateSlug(s string) string {
	if err := common.ValidateSlug(s); err != nil {
		return err.Error()
	}
	return ""
}

func containsString(s []string, target string) bool {
	return slices.Contains(s, target)
}

func (svc *service) requireGrant(ctx context.Context, u model.Principal, slug string, action audit.Action) (store.Connection, error) {
	row, err := svc.resolve(ctx, slug)
	if err != nil {
		return store.Connection{}, err
	}
	if err := rbac.RequireConnectionPermission(ctx, svc.store, u, row.ID, rbac.PermConnectionGrant); err != nil {
		if action != "" {
			svc.audit.Refuse(ctx, svc.store, err, u, action, connectionTarget(row))
		}
		return store.Connection{}, grantError(err)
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
		if err := rbac.RequireConnectionPermission(ctx, tx, u, id, rbac.PermConnectionGrant); err != nil {
			return nil, err
		}
		return rbac.ConnectionPermissionsFor(ctx, tx, u, id)
	}}
}

func (svc *service) GrantableRoles(ctx context.Context, u model.Principal, slug string) ([]rbac.GrantableRole, error) {
	row, err := svc.requireGrant(ctx, u, slug, "")
	if err != nil {
		return nil, err
	}
	held, err := rbac.ConnectionPermissionsFor(ctx, svc.store, u, row.ID)
	if err != nil {
		return nil, err
	}
	if held, err = rbac.ObjectHeldForCoverage(ctx, svc.store, u, held); err != nil {
		return nil, err
	}
	return rbac.GrantableRoles(ctx, svc.store, rbac.RoleKindConnection, held)
}

func (svc *service) ListRoleBindings(ctx context.Context, u model.Principal, slug string, q RoleBindingQuery) (listing.Result[RoleBinding], error) {
	row, err := svc.requireGrant(ctx, u, slug, "")
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	params, err := rolebinding.Params(store.RoleBindingObjectConnection, row.ID, q)
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	rows, total, err := svc.store.ListConnectionRoleBindingsPage(ctx, params)
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	out := make([]RoleBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, roleBindingFromRow(row.Slug, r))
	}
	return listing.Result[RoleBinding]{Items: out, Total: total}, nil
}

func roleBindingFromRow(connection string, r store.RoleBindingRow) RoleBinding {
	b := rolebinding.FromRow(r)
	rb := RoleBinding{Role: r.Role, Connection: connection, Subject: b.Subject, CreatedAt: b.CreatedAt, UID: r.UID, ManagedBy: r.ManagedBy}
	switch {
	case r.UserID != nil:
		rb.User = &RoleBindingUser{
			ID:        *r.UserID,
			Username:  deref(r.Username),
			Kind:      deref(r.UserKind),
			FirstName: deref(r.FirstName),
			LastName:  deref(r.LastName),
			LastLogin: r.UserLastLogin,
			IsActive:  r.UserIsActive != nil && *r.UserIsActive,
		}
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
		errs["role"] = fmt.Sprintf("unknown connection role: %q", in.Role)
	}
	return errs
}

func (svc *service) roleKey(ctx context.Context, u model.Principal, slug string, in RoleMutationInput, action audit.Action) (store.Connection, store.RoleBindingKey, FieldErrors, error) {
	row, err := svc.requireGrant(ctx, u, slug, action)
	if err != nil {
		return store.Connection{}, store.RoleBindingKey{}, nil, err
	}
	_, known, err := rbac.ResolveRole(ctx, svc.store, rbac.RoleKindConnection, in.Role)
	if err != nil {
		return store.Connection{}, store.RoleBindingKey{}, nil, err
	}
	if errs := validateRoleMutation(in, known); len(errs) > 0 {
		return store.Connection{}, store.RoleBindingKey{}, errs, nil
	}
	key, msg, err := rolebinding.Resolve(ctx, svc.store, row.ID, in.Subject, in.Role)
	if err != nil {
		return store.Connection{}, store.RoleBindingKey{}, nil, err
	}
	if msg != "" {
		return store.Connection{}, store.RoleBindingKey{}, FieldErrors{"subject": msg}, nil
	}
	return row, key, nil, nil
}

func (svc *service) GrantRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (RoleBinding, bool, FieldErrors, error) {
	row, key, errs, err := svc.roleKey(ctx, u, slug, in, audit.ConnectionRoleGrant)
	if errs != nil || err != nil {
		return RoleBinding{}, false, errs, err
	}
	stored, created, err := rolebinding.GrantAs(ctx, svc.audit, svc.store, svc.authority(u, row.ID), svc.roleMutation(u, row, key, in))
	if errors.Is(err, rolebinding.ErrRoleGone) {
		return RoleBinding{}, false, FieldErrors{"role": fmt.Sprintf("unknown connection role: %q", in.Role)}, nil
	}
	if err != nil {
		return RoleBinding{}, false, nil, grantError(err)
	}
	return roleBindingFromRow(row.Slug, stored), created, nil, nil
}

func (svc *service) RevokeRole(ctx context.Context, u model.Principal, slug string, in RoleMutationInput) (bool, FieldErrors, error) {
	row, key, errs, err := svc.roleKey(ctx, u, slug, in, audit.ConnectionRoleRevoke)
	if errs != nil || err != nil {
		return false, errs, err
	}
	removed, err := rolebinding.RevokeAs(ctx, svc.audit, svc.store, svc.authority(u, row.ID), svc.roleMutation(u, row, key, in))
	if err != nil {
		return false, nil, grantError(err)
	}
	return removed, nil, nil
}

func (svc *service) roleMutation(u model.Principal, row store.Connection, key store.RoleBindingKey, in RoleMutationInput) rolebinding.Mutation {
	return rolebinding.Mutation{
		Object:  store.RoleBindingObjectConnection,
		Key:     key,
		Slug:    row.Slug,
		Subject: in.Subject,
		Actor:   audit.ActorFrom(u),
		Options: in.Options,
	}
}

func (svc *service) RoleBindingRevision(ctx context.Context, u model.Principal, slug string) (string, error) {
	row, err := svc.requireGrant(ctx, u, slug, "")
	if err != nil {
		return "", err
	}
	return svc.store.RoleBindingRevision(ctx, store.RoleBindingObjectConnection, row.ID)
}

func (svc *service) SetRoleBindings(ctx context.Context, u model.Principal, slug string, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error) {
	row, err := svc.requireGrant(ctx, u, slug, audit.ConnectionRoleGrant)
	if err != nil {
		return rolebinding.SetResult{}, nil, err
	}
	res, errs, err := rolebinding.Set(ctx, svc.audit, svc.store, svc.bindingSet(u, row), in)
	return res, errs, grantError(err)
}

func (svc *service) bindingSet(u model.Principal, row store.Connection) rolebinding.SetTarget {
	return rolebinding.SetTarget{
		Object:    store.RoleBindingObjectConnection,
		ObjectID:  row.ID,
		Slug:      row.Slug,
		Authority: svc.authority(u, row.ID),
		What:      "connection",
	}
}

func (svc *service) SetRoleBindingManager(ctx context.Context, u model.Principal, slug, uid, manager string) (rolebinding.Binding, error) {
	row, err := svc.requireGrant(ctx, u, slug, audit.ConnectionRoleGrant)
	if err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManager(ctx, svc.audit, svc.store, svc.bindingSet(u, row), uid, manager)
	return b, grantError(err)
}

func (svc *service) SetRoleManager(ctx context.Context, u model.Principal, slug string, in RoleMutationInput, manager string) (rolebinding.Binding, error) {
	row, err := svc.requireGrant(ctx, u, slug, audit.ConnectionRoleGrant)
	if err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManagerOf(ctx, svc.audit, svc.store, svc.bindingSet(u, row), in.Subject, in.Role, manager)
	return b, grantError(err)
}
