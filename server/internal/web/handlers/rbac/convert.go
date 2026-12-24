package rbac

import rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"

func toUserResponse(u rbacdomain.UserAccess) userResponse {
	groups := make([]groupRef, 0, len(u.Groups))
	for _, g := range u.Groups {
		groups = append(groups, groupRef{Slug: g.Slug, Name: g.Name, Roles: orEmpty(g.Roles)})
	}
	return userResponse{
		Username:      u.Username,
		FirstName:     u.FirstName,
		LastName:      u.LastName,
		LastLogin:     u.LastLogin,
		Groups:        groups,
		IsActive:      u.IsActive,
		Provider:      u.Provider,
		ProviderLogin: u.ProviderLogin,
		Pending:       u.Pending,

		InviteExpiresAt: u.InviteExpiresAt,
		InviteExpired:   u.InviteExpired,
		Roles:           orEmpty(u.Roles),
		Manager:         u.ManagedBy,
		RoleManagers:    u.RoleManagers,
	}
}

func toSimpleUserResponse(u rbacdomain.SimpleUser) simpleUserResponse {
	return simpleUserResponse{Username: u.Username, FirstName: u.FirstName, LastName: u.LastName}
}

func toSimpleGroupResponse(g rbacdomain.SimpleGroup) simpleGroupResponse {
	return simpleGroupResponse{Slug: g.Slug, Name: g.Name}
}

func toGroupResponse(g rbacdomain.Group) groupResponse {
	return groupResponse{
		Slug:         g.Slug,
		Name:         g.Name,
		UserCount:    g.UserCount,
		Roles:        orEmpty(g.Roles),
		Manager:      g.ManagedBy,
		RoleManagers: g.RoleManagers,
		OIDCManaged:  g.OIDCManaged,
	}
}

func toGroupMemberResponse(m rbacdomain.GroupMember) groupMember {
	return groupMember{
		Username:      m.Username,
		FirstName:     m.FirstName,
		LastName:      m.LastName,
		IsActive:      m.IsActive,
		LastLogin:     m.LastLogin,
		Provider:      m.Provider,
		ProviderLogin: m.ProviderLogin,
	}
}

func toGroupListEntryResponse(g rbacdomain.Group) groupListEntryResponse {
	return groupListEntryResponse{Slug: g.Slug, Name: g.Name, UserCount: g.UserCount, Manager: g.ManagedBy}
}

func toRoleResponse(r rbacdomain.Role) roleResponse {
	return roleResponse{
		Slug:         r.Slug,
		Name:         r.Name,
		Description:  r.Description,
		Builtin:      r.Builtin,
		Type:         r.Kind,
		BindingCount: r.BindingCount,
		CreatedAt:    timeOrNil(r.CreatedAt),
		UpdatedAt:    timeOrNil(r.UpdatedAt),
		Permissions:  orEmpty(r.Permissions),
		Users:        r.Users,
		Groups:       r.Groups,
		Manager:      r.ManagedBy,
	}
}

func toRolesResponse(in []rbacdomain.Role) []roleResponse {
	out := make([]roleResponse, 0, len(in))
	for _, r := range in {
		out = append(out, toRoleResponse(r))
	}
	return out
}

func orEmpty(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
