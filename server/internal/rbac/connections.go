package rbac

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

var globalToConnection = map[string]string{
	PermGlobalUseConnection:    PermConnectionUse,
	PermGlobalReadConnection:   PermConnectionRead,
	PermGlobalEditConnection:   PermConnectionEdit,
	PermGlobalGrantConnection:  PermConnectionGrant,
	PermGlobalDeleteConnection: PermConnectionDelete,

	PermGlobalManageGuardrailsConnection: PermConnectionManageGuardrails,
	PermGlobalRetargetConnection:         PermConnectionRetarget,
}

type ConnectionRBACStore interface {
	GlobalRBACStore
	ListConnectionRoleBindingsByConnection(ctx context.Context, connectionID int64) ([]store.ConnectionRoleBinding, error)
}

func ConnectionPermissionsFor(ctx context.Context, s ConnectionRBACStore, caller model.Principal, connectionID int64) ([]string, error) {
	perms := map[string]struct{}{}

	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	for _, gp := range globalPerms {
		if cp, ok := globalToConnection[gp]; ok {
			perms[cp] = struct{}{}
		}
	}

	bindings, err := s.ListConnectionRoleBindingsByConnection(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	if len(bindings) > 0 {
		groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if !bindingApplies(b, caller.ID, groupIDs) {
				continue
			}
			if err := expandRole(ctx, s, RoleKindConnection, b.Role, perms); err != nil {
				return nil, err
			}
		}
	}

	return scopeObjectPermissions(caller, RoleKindConnection, connectionID, sortedSet(perms)), nil
}

func RequireConnectionPermission(ctx context.Context, s ConnectionRBACStore, caller model.Principal, connectionID int64, perm string) error {
	perms, err := ConnectionPermissionsFor(ctx, s, caller, connectionID)
	if err != nil {
		return err
	}
	if slices.Contains(perms, perm) {
		return nil
	}
	return Deny(ctx, caller, perm, !slices.Contains(perms, PermConnectionRead), func(c model.Principal) ([]string, error) {
		return ConnectionPermissionsFor(ctx, s, c, connectionID)
	})
}

func bindingApplies(b store.ConnectionRoleBinding, userID int64, groupIDs []int64) bool {
	if b.UserID != nil && *b.UserID == userID {
		return true
	}
	if b.GroupID != nil && slices.Contains(groupIDs, *b.GroupID) {
		return true
	}
	return false
}

func ConnectionVisibility(ctx context.Context, s GlobalRBACStore, caller model.Principal, perm string) (store.Visibility, error) {
	return visibility(ctx, s, caller, globalToConnection, RoleKindConnection, perm)
}

type BulkConnectionRBACStore interface {
	GlobalRBACStore
	ListConnectionRoleBindingsByConnections(ctx context.Context, connIDs []int64) ([]store.ConnectionRoleBinding, error)
}

func ComputeConnectionPermissionsBulk(ctx context.Context, s BulkConnectionRBACStore, caller model.Principal, connIDs []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(connIDs))
	if len(connIDs) == 0 {
		return out, nil
	}

	globalPerms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	seed := map[string]struct{}{}
	for _, gp := range globalPerms {
		if cp, ok := globalToConnection[gp]; ok {
			seed[cp] = struct{}{}
		}
	}

	perConn := make(map[int64]map[string]struct{}, len(connIDs))
	for _, id := range connIDs {
		set := make(map[string]struct{}, len(seed))
		for p := range seed {
			set[p] = struct{}{}
		}
		perConn[id] = set
	}

	bindings, err := s.ListConnectionRoleBindingsByConnections(ctx, connIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) > 0 {
		groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if !bindingApplies(b, caller.ID, groupIDs) {
				continue
			}
			set, ok := perConn[b.ConnectionID]
			if !ok {
				continue
			}
			if err := expandRole(ctx, s, RoleKindConnection, b.Role, set); err != nil {
				return nil, err
			}
		}
	}

	for id, set := range perConn {
		out[id] = scopeObjectPermissions(caller, RoleKindConnection, id, sortedSet(set))
	}
	return out, nil
}
