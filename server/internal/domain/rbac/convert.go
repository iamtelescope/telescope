package rbac

import (
	"context"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func UserAccessFromStore(r store.UserWithGroups) UserAccess {
	pending := r.User.ProviderName() == store.ProviderLocal && r.User.PasswordHash == nil
	groups := make([]GroupRef, 0, len(r.Groups))
	for _, g := range r.Groups {
		groups = append(groups, GroupRef{ID: g.ID, Slug: g.Slug, Name: g.Name, Roles: orEmpty(g.Roles)})
	}
	return UserAccess{
		ID:              r.User.ID,
		UID:             r.User.UID,
		Username:        r.User.Username,
		FirstName:       r.User.FirstName,
		LastName:        r.User.LastName,
		LastLogin:       r.User.LastLoginAt,
		Groups:          groups,
		IsActive:        r.User.IsActive,
		Provider:        r.User.ProviderName(),
		ProviderLogin:   r.User.ProviderLogin,
		Pending:         pending,
		InviteExpiresAt: r.User.InviteExpiresAt,
		InviteExpired:   pending && r.User.InviteExpiresAt != nil && r.User.InviteExpiresAt.Before(time.Now()),
		Roles:           orEmpty(r.Roles),
		RoleManagers:    r.RoleManagers,
		CreatedAt:       r.User.CreatedAt,
		UpdatedAt:       r.User.UpdatedAt,
		ManagedBy:       r.User.ManagedBy,
		Etag:            r.User.Etag,
	}
}

func GlobalRolesVisible(ctx context.Context, s rbac.GlobalRBACStore, caller model.Principal) (bool, error) {
	perms, err := rbac.GlobalPermissionsFor(ctx, s, caller)
	if err != nil {
		return false, err
	}
	return slices.Contains(perms, rbac.PermGrantGlobalRole), nil
}

func (u UserAccess) WithoutGlobalRoles() UserAccess {
	u.Roles, u.RoleManagers = []string{}, nil
	groups := make([]GroupRef, len(u.Groups))
	for i, g := range u.Groups {
		g.Roles = []string{}
		groups[i] = g
	}
	u.Groups = groups
	return u
}

func simpleUserFromStore(u store.User) SimpleUser {
	return SimpleUser{Username: u.Username, FirstName: u.FirstName, LastName: u.LastName}
}

func groupFromStore(r store.GroupWithDetails) Group {
	return Group{
		ID:           r.Group.ID,
		UID:          r.Group.UID,
		Slug:         r.Group.Slug,
		Name:         r.Group.Name,
		UserCount:    r.UserCount,
		Roles:        orEmpty(r.Roles),
		RoleManagers: r.RoleManagers,
		ManagedBy:    r.Group.ManagedBy,
		Etag:         r.Group.Etag,
		CreatedAt:    r.Group.CreatedAt,
		UpdatedAt:    r.Group.UpdatedAt,
	}
}

func groupMemberFromStore(m store.GroupMember) GroupMember {
	return GroupMember{
		ID:            m.ID,
		Username:      m.Username,
		Kind:          m.Kind,
		JoinedAt:      m.JoinedAt,
		FirstName:     m.FirstName,
		LastName:      m.LastName,
		IsActive:      m.IsActive,
		LastLogin:     m.LastLoginAt,
		UID:           m.UID,
		Provider:      m.Provider,
		ProviderLogin: m.ProviderLogin,
	}
}

func roleFrom(kind string, r rbac.Role, counts map[string]store.GlobalRoleBindingCount, bindings map[string]int) Role {
	users, groups := 0, 0
	if kind == rbac.RoleKindGlobal {
		if c, ok := counts[r.Slug]; ok {
			users, groups = c.Users, c.Groups
		}
	}
	return Role{
		Slug:         r.Slug,
		Name:         r.Name,
		Description:  r.Description,
		Kind:         kind,
		Builtin:      rbac.IsBuiltinRole(r.Slug),
		Permissions:  append(append([]string{}, r.Permissions...), r.Unknown...),
		BindingCount: bindings[r.Slug],
		ManagedBy:    r.ManagedBy,
		Etag:         r.Etag,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
		Users:        users,
		Groups:       groups,
	}
}

func countsByRole(rows []store.GlobalRoleBindingCount) map[string]store.GlobalRoleBindingCount {
	out := make(map[string]store.GlobalRoleBindingCount, len(rows))
	for _, c := range rows {
		out[c.Role] = c
	}
	return out
}

func orEmpty(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
