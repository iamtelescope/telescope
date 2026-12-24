package serviceaccounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

var (
	ErrNotFound  = errors.New("serviceaccounts: not found")
	ErrForbidden = errors.New("serviceaccounts: forbidden")
	ErrNoOwner   = errors.New("serviceaccounts: user or group not found")
	ErrDisabled  = errors.New("serviceaccounts: the service account is disabled")
	ErrSlugTaken = errors.New("serviceaccounts: a user or service account with this slug already exists")
)

type FieldErrors = map[string]string

const descriptionMaxLen = 1000

type Service interface {
	ListPage(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[ServiceAccount], error)
	Get(ctx context.Context, caller model.Principal, name string) (ServiceAccount, error)
	Create(ctx context.Context, caller model.Principal, in CreateInput) (ServiceAccount, FieldErrors, error)
	Update(ctx context.Context, caller model.Principal, name string, in UpdateInput) (ServiceAccount, FieldErrors, error)
	Delete(ctx context.Context, caller model.Principal, name, etag string) error

	ListRoleBindings(ctx context.Context, caller model.Principal, name string, q RoleBindingQuery) (listing.Result[RoleBinding], error)
	GrantableRoles(ctx context.Context, caller model.Principal, name string) ([]rbac.GrantableRole, error)
	GrantRole(ctx context.Context, caller model.Principal, name string, in RoleMutationInput) (RoleBinding, bool, FieldErrors, error)
	RevokeRole(ctx context.Context, caller model.Principal, name string, in RoleMutationInput) (bool, FieldErrors, error)
	SetRoleBindings(ctx context.Context, caller model.Principal, name string, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error)
	SetRoleBindingManager(ctx context.Context, caller model.Principal, name, uid, manager string) (rolebinding.Binding, error)
	SetRoleManager(ctx context.Context, caller model.Principal, name string, in RoleMutationInput, manager string) (rolebinding.Binding, error)
	RoleBindingRevision(ctx context.Context, caller model.Principal, name string) (string, error)

	ListGrants(ctx context.Context, caller model.Principal, name string, q GrantQuery) (listing.Result[Grant], error)

	ListTokens(ctx context.Context, caller model.Principal, name string, q tokensdomain.ListQuery) (listing.Result[tokensdomain.Token], error)
	CreateToken(ctx context.Context, caller model.Principal, name string, in tokensdomain.CreateInput) (tokensdomain.Token, FieldErrors, error)
	DeleteTokens(ctx context.Context, caller model.Principal, name string, slugs []string) error
	DeleteToken(ctx context.Context, caller model.Principal, name, slug, uid string) error

	OrphanedBy(ctx context.Context, caller model.Principal, q OrphanQuery) (Orphans, error)
	OrphanedByChange(ctx context.Context, caller model.Principal, name string, change AccountChange) (Orphans, error)
}

type Store interface {
	rbac.ServiceAccountRBACStore
	rbac.BulkServiceAccountRBACStore
	CreateServiceAccount(ctx context.Context, in store.CreateServiceAccountParams) (store.ServiceAccount, error)
	GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error)
	UpdateServiceAccount(ctx context.Context, in store.UpdateServiceAccountParams) error
	ListServiceAccountsPage(ctx context.Context, in store.ServiceAccountListParams) ([]store.ServiceAccountListRow, int, error)
	ListServiceAccountRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error)
	RoleBindingRevision(ctx context.Context, object store.RoleBindingObject, objectID int64) (string, error)
	GrantRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error)
	GrantServiceAccountRoleToUser(ctx context.Context, accountID, userID int64, role string) error
	GrantServiceAccountRoleToGroup(ctx context.Context, accountID, groupID int64, role string) error
	RevokeServiceAccountRoleFromUser(ctx context.Context, accountID, userID int64, role string) (int, error)
	RevokeServiceAccountRoleFromGroup(ctx context.Context, accountID, groupID int64, role string) (int, error)
	ListServiceAccountGrantsPage(ctx context.Context, in store.ServiceAccountGrantListParams) ([]store.ServiceAccountGrant, int, error)
	ListServiceAccountsOrphanedBy(ctx context.Context, in store.OwnerLoss) ([]store.ServiceAccountRef, error)
	ServiceAccountHasActiveOwner(ctx context.Context, accountID int64) (bool, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetGroupBySlug(ctx context.Context, slug string) (store.Group, error)
	DeleteUser(ctx context.Context, id int64) error
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

func NewService(s Store, tokens tokensdomain.Service, rec *audit.Recorder) Service {
	return &service{store: s, tokens: tokens, audit: rec}
}

type service struct {
	store  Store
	tokens tokensdomain.Service
	audit  *audit.Recorder
}

var listSortKeys = []store.ServiceAccountSort{
	store.ServiceAccountSortName, store.ServiceAccountSortCreated, store.ServiceAccountSortLastUsed,
}

func (svc *service) ListPage(ctx context.Context, caller model.Principal, q ListQuery) (listing.Result[ServiceAccount], error) {
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, listSortKeys, store.ServiceAccountSortName)
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	fq, err := Filter.Compile(q.Filter, q.OrderBy)
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	visibility := rbac.ServiceAccountVisibility
	if q.Mine {
		visibility = rbac.ServiceAccountBindingVisibility
	}
	vis, err := visibility(ctx, svc.store, caller, rbac.PermServiceAccountRead)
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	rows, total, err := svc.store.ListServiceAccountsPage(ctx, store.ServiceAccountListParams{
		Visibility:  vis,
		Search:      search,
		Where:       fq.Where,
		Sort:        sortKey,
		OrderColumn: fq.OrderColumn,
		Desc:        fq.DescOr(q.Sort.Desc),
		Window:      store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	out, err := svc.withDetails(ctx, caller, rows)
	if err != nil {
		return listing.Result[ServiceAccount]{}, err
	}
	return listing.Result[ServiceAccount]{Items: out, Total: total}, nil
}

type accountReader interface {
	rbac.BulkServiceAccountRBACStore
	ListServiceAccountsPage(ctx context.Context, in store.ServiceAccountListParams) ([]store.ServiceAccountListRow, int, error)
	ServiceAccountHasActiveOwner(ctx context.Context, accountID int64) (bool, error)
}

func (svc *service) withDetails(ctx context.Context, caller model.Principal, rows []store.ServiceAccountListRow) ([]ServiceAccount, error) {
	return withDetails(ctx, svc.store, caller, rows)
}

func withDetails(ctx context.Context, s accountReader, caller model.Principal, rows []store.ServiceAccountListRow) ([]ServiceAccount, error) {
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	perms, err := rbac.ComputeServiceAccountPermissionsBulk(ctx, s, caller, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ServiceAccount, 0, len(rows))
	for _, r := range rows {
		out = append(out, accountFromStore(r, perms[r.ID]))
	}
	return out, nil
}

func (svc *service) Get(ctx context.Context, caller model.Principal, name string) (ServiceAccount, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountRead, audit.AttemptFrom(ctx))
	if err != nil {
		return ServiceAccount{}, err
	}
	return load(ctx, svc.store, caller, sa)
}

func load(ctx context.Context, s accountReader, caller model.Principal, sa store.ServiceAccount) (ServiceAccount, error) {
	rows, _, err := s.ListServiceAccountsPage(ctx, store.ServiceAccountListParams{
		Visibility: store.Visibility{All: true, Restrict: true, IDs: []int64{sa.ID}},
		Window:     store.Window{Limit: 1},
	})
	if err != nil {
		return ServiceAccount{}, err
	}
	if len(rows) == 0 {
		return ServiceAccount{}, ErrNotFound
	}
	out, err := withDetails(ctx, s, caller, rows)
	if err != nil {
		return ServiceAccount{}, err
	}
	backed, err := s.ServiceAccountHasActiveOwner(ctx, sa.ID)
	if err != nil {
		return ServiceAccount{}, err
	}
	out[0].HasActiveOwner = &backed
	return out[0], nil
}

func (svc *service) Create(ctx context.Context, caller model.Principal, in CreateInput) (ServiceAccount, FieldErrors, error) {
	if err := rbac.RequireGlobalPermission(ctx, svc.store, caller, rbac.PermGlobalCreateServiceAccount); err != nil {
		svc.audit.Refuse(ctx, svc.store, err, caller, audit.ServiceAccountCreate, audit.Requested(audit.TargetServiceAccount, strings.TrimSpace(in.Slug)))
		if errors.Is(err, rbac.ErrForbidden) {
			return ServiceAccount{}, nil, ErrForbidden
		}
		return ServiceAccount{}, nil, err
	}
	slug := strings.TrimSpace(in.Slug)
	description := strings.TrimSpace(in.Description)
	errs := FieldErrors{}
	if err := common.ValidateSlug(slug); err != nil {
		errs["slug"] = err.Error()
	}
	if len(description) > descriptionMaxLen {
		errs["description"] = fmt.Sprintf("description must be at most %d characters", descriptionMaxLen)
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		errs[managed.Field] = err.Error()
	}
	if len(errs) > 0 {
		return ServiceAccount{}, errs, nil
	}
	var out ServiceAccount
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		sa, err := tx.CreateServiceAccount(ctx, store.CreateServiceAccountParams{
			Username:    slug,
			Description: description,
			CreatedBy:   caller.ID,
			OwnerRole:   rbac.RoleServiceAccountOwner,
			ManagedBy:   managed.Initial(in.ManagedBy),
		})
		if err != nil {
			return err
		}
		actor, target := audit.ActorFrom(caller), accountTarget(sa)
		if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.ServiceAccountCreate, Actor: actor, Target: target},
			nil, projectAccount(sa)); err != nil {
			return err
		}
		_, err = svc.audit.Record(ctx, tx, audit.Event{
			Action:  audit.ServiceAccountRoleGrant,
			Actor:   actor,
			Target:  target,
			Subject: audit.SubjectOf(caller.Kind, caller.ID, caller.Username),
			Details: map[string]any{"role": rbac.RoleServiceAccountOwner},
		})
		if err != nil {
			return err
		}
		out, err = load(ctx, tx, caller, sa)
		return err
	})
	if errors.Is(err, store.ErrUsernameTaken) {
		return ServiceAccount{}, nil, ErrSlugTaken
	}
	if err != nil {
		return ServiceAccount{}, nil, err
	}
	return out, nil, nil
}

func (svc *service) Update(ctx context.Context, caller model.Principal, name string, in UpdateInput) (ServiceAccount, FieldErrors, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountEdit, audit.ServiceAccountUpdate)
	if err != nil {
		return ServiceAccount{}, nil, err
	}
	if in.Description != nil {
		trimmed := strings.TrimSpace(*in.Description)
		if len(trimmed) > descriptionMaxLen {
			return ServiceAccount{}, FieldErrors{"description": fmt.Sprintf("description must be at most %d characters", descriptionMaxLen)}, nil
		}
		in.Description = &trimmed
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		return ServiceAccount{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	var out ServiceAccount
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, sa.ID); err != nil {
			return err
		}
		before, err := tx.GetServiceAccountByUsername(ctx, sa.Username)
		if err != nil {
			return err
		}
		if err := conditional.Check(in.Etag, before.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, before.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		in.ManagedBy = &label
		if err := svc.writeUpdate(ctx, tx, caller, before, in); err != nil {
			return err
		}
		out, err = load(ctx, tx, caller, before)
		return err
	})
	if err != nil {
		return ServiceAccount{}, nil, err
	}
	return out, nil, nil
}

func (svc *service) writeUpdate(ctx context.Context, tx store.Store, caller model.Principal, before store.ServiceAccount, in UpdateInput) error {
	if (in.Description == nil || *in.Description == before.Description) && (in.IsActive == nil || *in.IsActive == before.IsActive) && (in.ManagedBy == nil || *in.ManagedBy == before.ManagedBy) {
		return nil
	}
	if err := tx.UpdateServiceAccount(ctx, store.UpdateServiceAccountParams{
		ID: before.ID, Description: in.Description, IsActive: in.IsActive, ManagedBy: in.ManagedBy,
	}); err != nil {
		return err
	}
	after := before
	if in.Description != nil {
		after.Description = *in.Description
	}
	if in.ManagedBy != nil {
		after.ManagedBy = *in.ManagedBy
	}
	actor, target := audit.ActorFrom(caller), accountTarget(before)
	if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.ServiceAccountUpdate, Actor: actor, Target: target},
		projectAccount(before), projectAccount(after)); err != nil {
		return err
	}
	if in.IsActive == nil || *in.IsActive == before.IsActive {
		return nil
	}
	action := audit.ServiceAccountDeactivate
	if *in.IsActive {
		action = audit.ServiceAccountActivate
	}
	_, err := svc.audit.Record(ctx, tx, audit.Event{Action: action, Actor: actor, Target: target})
	return err
}

func (svc *service) Delete(ctx context.Context, caller model.Principal, name, etag string) error {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountDelete, audit.ServiceAccountDelete)
	if err != nil {
		return err
	}
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockUser(ctx, sa.ID); err != nil {
			return err
		}
		current, err := tx.GetServiceAccountByUsername(ctx, sa.Username)
		if err != nil {
			return err
		}
		if err := conditional.Check(etag, current.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, current.ManagedBy); err != nil {
			return err
		}
		actor := audit.ActorFrom(caller)
		self := &audit.Subject{Kind: audit.TargetServiceAccount, ID: sa.ID, Name: sa.Username}
		reason := "service_account " + sa.Username + " deleted"
		if err := rolebinding.HeldGone(ctx, svc.audit, tx, actor, self, reason); err != nil {
			return err
		}
		if err := rolebinding.MembershipsGone(ctx, svc.audit, tx, actor, self, reason); err != nil {
			return err
		}
		if err := guardrails.OverridesGone(ctx, svc.audit, tx, actor, self, reason); err != nil {
			return err
		}
		if err := svc.audit.TokenScopesGone(ctx, tx, actor, audit.TargetServiceAccount, sa.ID, sa.Username); err != nil {
			return err
		}
		if err := tx.DeleteUser(ctx, sa.ID); err != nil {
			return err
		}
		if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.ServiceAccountDelete, Actor: actor, Target: accountTarget(current)},
			projectAccount(current), nil); err != nil {
			return err
		}
		return svc.audit.Deleted(ctx, tx, audit.TargetServiceAccount, sa.ID)
	})
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

type accountSnapshot struct {
	Description string  `json:"description"`
	IsActive    bool    `json:"is_active"`
	Manager     *string `json:"manager,omitempty"`
}

func projectAccount(sa store.ServiceAccount) accountSnapshot {
	return accountSnapshot{Description: sa.Description, IsActive: sa.IsActive, Manager: managed.Audit(sa.ManagedBy)}
}

func accountTarget(sa store.ServiceAccount) audit.Target {
	return audit.TargetOf(audit.TargetServiceAccount, sa.ID, sa.Username)
}

func (svc *service) require(ctx context.Context, caller model.Principal, name, perm string, action audit.Action) (store.ServiceAccount, error) {
	sa, err := svc.store.GetServiceAccountByUsername(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return store.ServiceAccount{}, ErrNotFound
	}
	if err != nil {
		return store.ServiceAccount{}, err
	}
	if _, err := allowed(ctx, svc.store, caller, sa.ID, perm); err != nil {
		if action != "" {
			svc.audit.Refuse(ctx, svc.store, err, caller, action, accountTarget(sa))
		}
		return store.ServiceAccount{}, grantError(err)
	}
	return sa, nil
}

func allowed(ctx context.Context, s rbac.ServiceAccountRBACStore, caller model.Principal, id int64, perm string) ([]string, error) {
	perms, err := rbac.ServiceAccountPermissionsFor(ctx, s, caller, id)
	if err != nil {
		return nil, err
	}
	readable := slices.Contains(perms, rbac.PermServiceAccountRead)
	if readable && slices.Contains(perms, perm) {
		return perms, nil
	}
	return nil, rbac.Deny(ctx, caller, perm, !readable, func(c model.Principal) ([]string, error) {
		return rbac.ServiceAccountPermissionsFor(ctx, s, c, id)
	})
}

func grantError(err error) error {
	var denied *rbac.DeniedError
	switch {
	case !errors.As(err, &denied):
		return cycleError(err)
	case errors.Is(err, rbac.ErrHidden):
		return ErrNotFound
	default:
		return ErrForbidden
	}
}

func authority(caller model.Principal, id int64) rolebinding.Authority {
	return rolebinding.Authority{Caller: caller, Held: func(ctx context.Context, tx store.Store) ([]string, error) {
		return allowed(ctx, tx, caller, id, rbac.PermServiceAccountGrant)
	}}
}

func (svc *service) GrantableRoles(ctx context.Context, caller model.Principal, name string) ([]rbac.GrantableRole, error) {
	row, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, "")
	if err != nil {
		return nil, err
	}
	held, err := rbac.ServiceAccountPermissionsFor(ctx, svc.store, caller, row.ID)
	if err != nil {
		return nil, err
	}
	if held, err = rbac.ObjectHeldForCoverage(ctx, svc.store, caller, held); err != nil {
		return nil, err
	}
	return rbac.GrantableRoles(ctx, svc.store, rbac.RoleKindServiceAccount, held)
}

func (svc *service) ListRoleBindings(ctx context.Context, caller model.Principal, name string, q RoleBindingQuery) (listing.Result[RoleBinding], error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, "")
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	params, err := rolebinding.Params(store.RoleBindingObjectServiceAccount, sa.ID, q)
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	rows, total, err := svc.store.ListServiceAccountRoleBindingsPage(ctx, params)
	if err != nil {
		return listing.Result[RoleBinding]{}, err
	}
	out := make([]RoleBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, roleBindingFromStore(r))
	}
	return listing.Result[RoleBinding]{Items: out, Total: total}, nil
}

func (svc *service) roleKey(ctx context.Context, caller model.Principal, name string, in RoleMutationInput, action audit.Action) (store.ServiceAccount, store.RoleBindingKey, FieldErrors, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, action)
	if err != nil {
		return store.ServiceAccount{}, store.RoleBindingKey{}, nil, err
	}
	_, known, err := rbac.ResolveRole(ctx, svc.store, rbac.RoleKindServiceAccount, in.Role)
	if err != nil {
		return store.ServiceAccount{}, store.RoleBindingKey{}, nil, err
	}
	if errs := validateMutation(in, known); len(errs) > 0 {
		return store.ServiceAccount{}, store.RoleBindingKey{}, errs, nil
	}
	key, msg, err := rolebinding.Resolve(ctx, svc.store, sa.ID, in.Subject, in.Role)
	if err != nil {
		return store.ServiceAccount{}, store.RoleBindingKey{}, nil, err
	}
	if msg != "" {
		return store.ServiceAccount{}, store.RoleBindingKey{}, FieldErrors{"subject": msg}, nil
	}
	return sa, key, nil, nil
}

func roleMutation(caller model.Principal, sa store.ServiceAccount, key store.RoleBindingKey, in RoleMutationInput) rolebinding.Mutation {
	return rolebinding.Mutation{
		Object:  store.RoleBindingObjectServiceAccount,
		Key:     key,
		Slug:    sa.Username,
		Subject: in.Subject,
		Actor:   audit.ActorFrom(caller),
		Options: in.Options,
	}
}

func (svc *service) GrantRole(ctx context.Context, caller model.Principal, name string, in RoleMutationInput) (RoleBinding, bool, FieldErrors, error) {
	sa, key, errs, err := svc.roleKey(ctx, caller, name, in, audit.ServiceAccountRoleGrant)
	if errs != nil || err != nil {
		return RoleBinding{}, false, errs, err
	}
	stored, created, err := rolebinding.GrantAs(ctx, svc.audit, svc.store, authority(caller, sa.ID), roleMutation(caller, sa, key, in))
	if errors.Is(err, rolebinding.ErrRoleGone) {
		return RoleBinding{}, false, FieldErrors{"role": fmt.Sprintf("unknown service account role: %q", in.Role)}, nil
	}
	if err != nil {
		return RoleBinding{}, false, nil, grantError(err)
	}
	return roleBindingFromStore(stored), created, nil, nil
}

func (svc *service) RevokeRole(ctx context.Context, caller model.Principal, name string, in RoleMutationInput) (bool, FieldErrors, error) {
	sa, key, errs, err := svc.roleKey(ctx, caller, name, in, audit.ServiceAccountRoleRevoke)
	if errs != nil || err != nil {
		return false, errs, err
	}
	removed, err := rolebinding.RevokeAs(ctx, svc.audit, svc.store, authority(caller, sa.ID), roleMutation(caller, sa, key, in))
	return removed, nil, grantError(err)
}

func validateMutation(in RoleMutationInput, known bool) FieldErrors {
	errs := FieldErrors{}
	switch store.RoleBindingSubject(in.Subject.Kind) {
	case store.RoleBindingSubjectUser, store.RoleBindingSubjectGroup, store.RoleBindingSubjectServiceAccount:
	default:
		errs["subject"] = "subject must be a user, a group or a service account"
	}
	if in.Subject.Name == "" {
		errs["subject"] = "subject name is required"
	}
	if !known {
		errs["role"] = fmt.Sprintf("unknown service account role: %q", in.Role)
	}
	return errs
}

func (svc *service) resolveSubject(ctx context.Context, subject Subject) (int64, bool, FieldErrors, error) {
	switch store.RoleBindingSubject(subject.Kind) {
	case store.RoleBindingSubjectGroup:
		grp, err := svc.store.GetGroupBySlug(ctx, subject.Name)
		if errors.Is(err, store.ErrNotFound) {
			return 0, true, FieldErrors{"subject": fmt.Sprintf("group %q not found", subject.Name)}, nil
		}
		return grp.ID, true, nil, err
	case store.RoleBindingSubjectServiceAccount:
		sa, err := svc.store.GetServiceAccountByUsername(ctx, subject.Name)
		if errors.Is(err, store.ErrNotFound) {
			return 0, false, FieldErrors{"subject": fmt.Sprintf("service account %q not found", subject.Name)}, nil
		}
		return sa.ID, false, nil, err
	default:
		usr, err := svc.store.GetUserByUsername(ctx, subject.Name)
		if errors.Is(err, store.ErrNotFound) {
			return 0, false, FieldErrors{"subject": fmt.Sprintf("user %q not found", subject.Name)}, nil
		}
		return usr.ID, false, nil, err
	}
}

type CycleError struct {
	Message string
}

func (e *CycleError) Error() string { return e.Message }

func cycleError(err error) error {
	var cycle *store.ServiceAccountCycleError
	if errors.As(err, &cycle) {
		return &CycleError{Message: rbac.CycleMessage(cycle.Actor, cycle.Target)}
	}
	return err
}

var grantSortKeys = []store.ServiceAccountGrantSort{
	store.ServiceAccountGrantSortKind, store.ServiceAccountGrantSortObject, store.ServiceAccountGrantSortRole,
}

func (svc *service) ListGrants(ctx context.Context, caller model.Principal, name string, q GrantQuery) (listing.Result[Grant], error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountRead, "")
	if err != nil {
		return listing.Result[Grant]{}, err
	}
	page, err := q.Page.Normalize()
	if err != nil {
		return listing.Result[Grant]{}, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return listing.Result[Grant]{}, err
	}
	sortKey, err := listing.SortKey(q.Sort, grantSortKeys, store.ServiceAccountGrantSortKind)
	if err != nil {
		return listing.Result[Grant]{}, err
	}
	rows, total, err := svc.store.ListServiceAccountGrantsPage(ctx, store.ServiceAccountGrantListParams{
		ServiceAccountID: sa.ID,
		Search:           search,
		Sort:             sortKey,
		Desc:             q.Sort.Desc,
		Window:           store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return listing.Result[Grant]{}, err
	}
	out := make([]Grant, 0, len(rows))
	for _, r := range rows {
		out = append(out, Grant{Kind: r.Kind, Slug: r.ObjectSlug, Name: r.ObjectName, Role: r.Role, ManagedBy: r.ManagedBy})
	}
	return listing.Result[Grant]{Items: out, Total: total}, nil
}

func (svc *service) ListTokens(ctx context.Context, caller model.Principal, name string, q tokensdomain.ListQuery) (listing.Result[tokensdomain.Token], error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountRead, "")
	if err != nil {
		return listing.Result[tokensdomain.Token]{}, err
	}
	return svc.tokens.ListFor(ctx, accountPrincipal(sa), q)
}

func (svc *service) CreateToken(ctx context.Context, caller model.Principal, name string, in tokensdomain.CreateInput) (tokensdomain.Token, FieldErrors, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountManageTokens, audit.ServiceAccountTokenCreate)
	if err != nil {
		return tokensdomain.Token{}, nil, err
	}
	if !sa.IsActive {
		return tokensdomain.Token{}, nil, ErrDisabled
	}
	return svc.tokens.CreateFor(ctx, caller, accountPrincipal(sa), in)
}

func (svc *service) DeleteTokens(ctx context.Context, caller model.Principal, name string, slugs []string) error {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountManageTokens, audit.ServiceAccountTokenRevoke)
	if err != nil {
		return err
	}
	return svc.tokens.DeleteFor(ctx, caller, accountPrincipal(sa), slugs)
}

func (svc *service) DeleteToken(ctx context.Context, caller model.Principal, name, slug, uid string) error {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountManageTokens, audit.ServiceAccountTokenRevoke)
	if err != nil {
		return err
	}
	return svc.tokens.DeleteOneFor(ctx, caller, accountPrincipal(sa), slug, uid)
}

func accountPrincipal(sa store.ServiceAccount) model.Principal {
	return model.Principal{ID: sa.ID, Username: sa.Username, Kind: store.UserKindServiceAccount}
}

func (svc *service) OrphanedBy(ctx context.Context, caller model.Principal, q OrphanQuery) (Orphans, error) {
	if (q.Username == "") == (q.GroupSlug == "") {
		return Orphans{}, listing.Invalid("user", "name exactly one of user and group")
	}
	perm := rbac.PermGlobalEditUser
	if q.GroupSlug != "" {
		perm = rbac.PermGlobalDeleteGroup
	}
	if err := rbac.RequireGlobalPermission(ctx, svc.store, caller, perm); err != nil {
		if errors.Is(err, rbac.ErrForbidden) {
			return Orphans{}, ErrForbidden
		}
		return Orphans{}, err
	}
	var loss store.OwnerLoss
	if q.Username != "" {
		usr, err := svc.store.GetUserByUsername(ctx, q.Username)
		if errors.Is(err, store.ErrNotFound) {
			return Orphans{}, ErrNoOwner
		}
		if err != nil {
			return Orphans{}, err
		}
		loss = store.OwnerLoss{MemberUserID: usr.ID}
	}
	if q.GroupSlug != "" {
		grp, err := svc.store.GetGroupBySlug(ctx, q.GroupSlug)
		if errors.Is(err, store.ErrNotFound) {
			return Orphans{}, ErrNoOwner
		}
		if err != nil {
			return Orphans{}, err
		}
		loss = store.OwnerLoss{GroupIDs: []int64{grp.ID}}
	}
	refs, err := svc.store.ListServiceAccountsOrphanedBy(ctx, loss)
	if err != nil {
		return Orphans{}, err
	}
	names := make([]string, 0, len(refs))
	for _, r := range refs {
		names = append(names, r.Username)
	}
	return Orphans{Names: names}, nil
}

func (svc *service) OrphanedByChange(ctx context.Context, caller model.Principal, name string, change AccountChange) (Orphans, error) {
	if change.Disable == (len(change.Owners) > 0) {
		return Orphans{}, listing.Invalid("change", "name either disable or the owners to revoke")
	}
	perm := rbac.PermServiceAccountEdit
	if !change.Disable {
		perm = rbac.PermServiceAccountGrant
	}
	sa, err := svc.require(ctx, caller, name, perm, "")
	if err != nil {
		return Orphans{}, err
	}
	loss := store.OwnerLoss{MemberUserID: sa.ID}
	if !change.Disable {
		loss = store.OwnerLoss{AccountID: sa.ID}
		for _, subject := range change.Owners {
			if errs := validateMutation(RoleMutationInput{Subject: subject, Role: rbac.RoleServiceAccountOwner}, true); len(errs) > 0 {
				return Orphans{}, listing.Invalid("owner", "%s", errs["subject"])
			}
			id, isGroup, errs, err := svc.resolveSubject(ctx, subject)
			if err != nil {
				return Orphans{}, err
			}
			if errs != nil {
				return Orphans{}, listing.Invalid("owner", "%s", errs["subject"])
			}
			if isGroup {
				loss.GroupIDs = append(loss.GroupIDs, id)
			} else {
				loss.OwnerUserIDs = append(loss.OwnerUserIDs, id)
			}
		}
	}
	refs, err := svc.store.ListServiceAccountsOrphanedBy(ctx, loss)
	if err != nil {
		return Orphans{}, err
	}
	ids := make([]int64, len(refs))
	for i, r := range refs {
		ids[i] = r.ID
	}
	perms, err := rbac.ComputeServiceAccountPermissionsBulk(ctx, svc.store, caller, ids)
	if err != nil {
		return Orphans{}, err
	}
	out := Orphans{Names: []string{}}
	for _, r := range refs {
		if slices.Contains(perms[r.ID], rbac.PermServiceAccountRead) {
			out.Names = append(out.Names, r.Username)
		} else {
			out.Hidden++
		}
	}
	return out, nil
}

func (svc *service) RoleBindingRevision(ctx context.Context, caller model.Principal, name string) (string, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, "")
	if err != nil {
		return "", err
	}
	return svc.store.RoleBindingRevision(ctx, store.RoleBindingObjectServiceAccount, sa.ID)
}

func (svc *service) SetRoleBindings(ctx context.Context, caller model.Principal, name string, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, audit.ServiceAccountRoleGrant)
	if err != nil {
		return rolebinding.SetResult{}, nil, err
	}
	res, errs, err := rolebinding.Set(ctx, svc.audit, svc.store, bindingSet(caller, sa), in)
	return res, errs, grantError(err)
}

func bindingSet(caller model.Principal, sa store.ServiceAccount) rolebinding.SetTarget {
	return rolebinding.SetTarget{
		Object:    store.RoleBindingObjectServiceAccount,
		ObjectID:  sa.ID,
		Slug:      sa.Username,
		Authority: authority(caller, sa.ID),
		What:      "service account",
	}
}

func (svc *service) SetRoleManager(ctx context.Context, caller model.Principal, name string, in RoleMutationInput, manager string) (rolebinding.Binding, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, audit.ServiceAccountRoleGrant)
	if err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManagerOf(ctx, svc.audit, svc.store, bindingSet(caller, sa), in.Subject, in.Role, manager)
	return b, grantError(err)
}

func (svc *service) SetRoleBindingManager(ctx context.Context, caller model.Principal, name, uid, manager string) (rolebinding.Binding, error) {
	sa, err := svc.require(ctx, caller, name, rbac.PermServiceAccountGrant, audit.ServiceAccountRoleGrant)
	if err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManager(ctx, svc.audit, svc.store, bindingSet(caller, sa), uid, manager)
	return b, grantError(err)
}
