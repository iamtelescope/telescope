package rbac

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

var globalToSource = map[string]string{
	PermGlobalUseSource:                    PermSourceUse,
	PermGlobalReadSource:                   PermSourceRead,
	PermGlobalEditSource:                   PermSourceEdit,
	PermGlobalGrantSource:                  PermSourceGrant,
	PermGlobalDeleteSource:                 PermSourceDelete,
	PermGlobalRawQuerySource:               PermSourceRawQuery,
	PermGlobalViewRequestDiagnosticsSource: PermSourceViewRequestDiagnostics,

	PermGlobalManageGuardrailsSource: PermSourceManageGuardrails,
	PermGlobalManageSavedViewsSource: PermSourceManageSavedViews,
}

type SourceRBACStore interface {
	GlobalRBACStore
	ListSourceRoleBindingsBySource(ctx context.Context, sourceID int64) ([]store.SourceRoleBinding, error)
}

func SourcePermissionsFor(ctx context.Context, s SourceRBACStore, caller model.Principal, sourceID int64) ([]string, error) {
	perms := map[string]struct{}{}

	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	for _, gp := range globalPerms {
		if sp, ok := globalToSource[gp]; ok {
			perms[sp] = struct{}{}
		}
	}

	bindings, err := s.ListSourceRoleBindingsBySource(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if len(bindings) > 0 {
		groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if !sourceBindingApplies(b, caller.ID, groupIDs) {
				continue
			}
			if err := expandRole(ctx, s, RoleKindSource, b.Role, perms); err != nil {
				return nil, err
			}
		}
	}

	return scopeObjectPermissions(caller, RoleKindSource, sourceID, sortedSet(perms)), nil
}

func RequireSourcePermission(ctx context.Context, s SourceRBACStore, caller model.Principal, sourceID int64, perm string) error {
	perms, err := SourcePermissionsFor(ctx, s, caller, sourceID)
	if err != nil {
		return err
	}
	if slices.Contains(perms, perm) {
		return nil
	}
	return Deny(ctx, caller, perm, !slices.Contains(perms, PermSourceRead), func(c model.Principal) ([]string, error) {
		return SourcePermissionsFor(ctx, s, c, sourceID)
	})
}

func sourceBindingApplies(b store.SourceRoleBinding, userID int64, groupIDs []int64) bool {
	if b.UserID != nil && *b.UserID == userID {
		return true
	}
	if b.GroupID != nil && slices.Contains(groupIDs, *b.GroupID) {
		return true
	}
	return false
}

func SourceVisibility(ctx context.Context, s GlobalRBACStore, caller model.Principal, perm string) (store.Visibility, error) {
	return visibility(ctx, s, caller, globalToSource, RoleKindSource, perm)
}

func visibility(ctx context.Context, s GlobalRBACStore, caller model.Principal, fromGlobal map[string]string, kind, perm string) (store.Visibility, error) {
	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return store.Visibility{}, err
	}
	for _, gp := range globalPerms {
		if fromGlobal[gp] == perm {
			return scopeVisibility(caller, kind, perm, store.Visibility{All: true}), nil
		}
	}
	groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
	if err != nil {
		return store.Visibility{}, err
	}
	roles, err := rolesGranting(ctx, s, kind, perm)
	if err != nil {
		return store.Visibility{}, err
	}
	return scopeVisibility(caller, kind, perm, store.Visibility{
		UserID:   caller.ID,
		GroupIDs: groupIDs,
		Roles:    roles,
	}), nil
}

type BulkSourceRBACStore interface {
	GlobalRBACStore
	ListSourceRoleBindingsBySources(ctx context.Context, sourceIDs []int64) ([]store.SourceRoleBinding, error)
}

func ComputeSourcePermissionsBulk(ctx context.Context, s BulkSourceRBACStore, caller model.Principal, sourceIDs []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(sourceIDs))
	if len(sourceIDs) == 0 {
		return out, nil
	}

	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	seed := map[string]struct{}{}
	for _, gp := range globalPerms {
		if sp, ok := globalToSource[gp]; ok {
			seed[sp] = struct{}{}
		}
	}

	perSource := make(map[int64]map[string]struct{}, len(sourceIDs))
	for _, id := range sourceIDs {
		set := make(map[string]struct{}, len(seed))
		for p := range seed {
			set[p] = struct{}{}
		}
		perSource[id] = set
	}

	bindings, err := s.ListSourceRoleBindingsBySources(ctx, sourceIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) > 0 {
		groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if !sourceBindingApplies(b, caller.ID, groupIDs) {
				continue
			}
			set, ok := perSource[b.SourceID]
			if !ok {
				continue
			}
			if err := expandRole(ctx, s, RoleKindSource, b.Role, set); err != nil {
				return nil, err
			}
		}
	}

	for id, set := range perSource {
		out[id] = scopeObjectPermissions(caller, RoleKindSource, id, sortedSet(set))
	}
	return out, nil
}
