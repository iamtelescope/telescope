package rbac

import (
	"context"
	"fmt"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

var globalToServiceAccount = map[string]string{
	PermGlobalReadServiceAccount:         PermServiceAccountRead,
	PermGlobalEditServiceAccount:         PermServiceAccountEdit,
	PermGlobalDeleteServiceAccount:       PermServiceAccountDelete,
	PermGlobalGrantServiceAccount:        PermServiceAccountGrant,
	PermGlobalManageTokensServiceAccount: PermServiceAccountManageTokens,
}

type ServiceAccountRBACStore interface {
	GlobalRBACStore
	ListServiceAccountRoleBindingsByAccount(ctx context.Context, accountID int64) ([]store.ServiceAccountRoleBinding, error)
}

func ServiceAccountPermissionsFor(ctx context.Context, s ServiceAccountRBACStore, caller model.Principal, accountID int64) ([]string, error) {
	perms := map[string]struct{}{}

	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	for _, gp := range globalPerms {
		if p, ok := globalToServiceAccount[gp]; ok {
			perms[p] = struct{}{}
		}
	}

	bindings, err := s.ListServiceAccountRoleBindingsByAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if len(bindings) > 0 {
		groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if !serviceAccountBindingApplies(b, caller.ID, groupIDs) {
				continue
			}
			if err := expandRole(ctx, s, RoleKindServiceAccount, b.Role, perms); err != nil {
				return nil, err
			}
		}
	}
	return scopeObjectPermissions(caller, RoleKindServiceAccount, accountID, sortedSet(perms)), nil
}

func RequireServiceAccountPermission(ctx context.Context, s ServiceAccountRBACStore, caller model.Principal, accountID int64, perm string) error {
	perms, err := ServiceAccountPermissionsFor(ctx, s, caller, accountID)
	if err != nil {
		return err
	}
	if slices.Contains(perms, perm) {
		return nil
	}
	return Deny(ctx, caller, perm, !slices.Contains(perms, PermServiceAccountRead), func(c model.Principal) ([]string, error) {
		return ServiceAccountPermissionsFor(ctx, s, c, accountID)
	})
}

func serviceAccountBindingApplies(b store.ServiceAccountRoleBinding, userID int64, groupIDs []int64) bool {
	if b.UserID != nil && *b.UserID == userID {
		return true
	}
	if b.GroupID != nil && slices.Contains(groupIDs, *b.GroupID) {
		return true
	}
	return false
}

func ServiceAccountVisibility(ctx context.Context, s GlobalRBACStore, caller model.Principal, perm string) (store.Visibility, error) {
	return visibility(ctx, s, caller, globalToServiceAccount, RoleKindServiceAccount, perm)
}

func ServiceAccountBindingVisibility(ctx context.Context, s GlobalRBACStore, caller model.Principal, perm string) (store.Visibility, error) {
	groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
	if err != nil {
		return store.Visibility{}, err
	}
	roles, err := rolesGranting(ctx, s, RoleKindServiceAccount, perm)
	if err != nil {
		return store.Visibility{}, err
	}
	return scopeVisibility(caller, RoleKindServiceAccount, perm, store.Visibility{
		UserID:   caller.ID,
		GroupIDs: groupIDs,
		Roles:    roles,
	}), nil
}

type BulkServiceAccountRBACStore interface {
	GlobalRBACStore
	ListServiceAccountRoleBindingsByAccounts(ctx context.Context, accountIDs []int64) ([]store.ServiceAccountRoleBinding, error)
}

func ComputeServiceAccountPermissionsBulk(ctx context.Context, s BulkServiceAccountRBACStore, caller model.Principal, accountIDs []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(accountIDs))
	if len(accountIDs) == 0 {
		return out, nil
	}
	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	sets := make(map[int64]map[string]struct{}, len(accountIDs))
	for _, id := range accountIDs {
		set := map[string]struct{}{}
		for _, gp := range globalPerms {
			if p, ok := globalToServiceAccount[gp]; ok {
				set[p] = struct{}{}
			}
		}
		sets[id] = set
	}

	bindings, err := s.ListServiceAccountRoleBindingsByAccounts(ctx, accountIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) > 0 {
		groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			set, ok := sets[b.ServiceAccountID]
			if !ok || !serviceAccountBindingApplies(b, caller.ID, groupIDs) {
				continue
			}
			if err := expandRole(ctx, s, RoleKindServiceAccount, b.Role, set); err != nil {
				return nil, err
			}
		}
	}
	for id, set := range sets {
		out[id] = scopeObjectPermissions(caller, RoleKindServiceAccount, id, sortedSet(set))
	}
	return out, nil
}

func CycleMessage(actor, target string) string {
	if actor == target {
		return fmt.Sprintf("service account %s cannot hold a role on itself", actor)
	}
	return fmt.Sprintf("service account %s cannot hold a role on %s: %s already holds a role on %s, directly or through a group or another account",
		actor, target, target, actor)
}
