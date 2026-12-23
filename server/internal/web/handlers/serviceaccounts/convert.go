package serviceaccounts

import sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"

func toAccountResponse(a sadomain.ServiceAccount) accountResponse {
	return accountResponse{
		Slug:            a.Slug,
		Description:     a.Description,
		IsActive:        a.IsActive,
		CreatedAt:       a.CreatedAt,
		CreatedBy:       a.CreatedBy,
		TokenCount:      a.TokenCount,
		TokenLastUsedAt: a.TokenLastUsedAt,
		OwnerUsers:      a.OwnerUsers,
		OwnerGroups:     a.OwnerGroups,
		OwnerAccounts:   a.OwnerAccounts,
		HasActiveOwner:  a.HasActiveOwner,
		Permissions:     a.Permissions,
		Manager:         a.ManagedBy,
	}
}

func toRoleBindingResponse(b sadomain.RoleBinding) roleBindingResponse {
	out := roleBindingResponse{Role: b.Role, Manager: b.ManagedBy}
	switch {
	case b.UserID != nil:
		out.User = &roleBindingUser{Username: b.Username, FirstName: b.FirstName, LastName: b.LastName, IsActive: b.IsActive}
	case b.GroupID != nil:
		out.Group = &roleBindingGroup{Slug: b.GroupSlug, Name: b.GroupName}
	}
	return out
}

func toGrantResponse(g sadomain.Grant) grantResponse {
	return grantResponse{Kind: g.Kind, Slug: g.Slug, Name: g.Name, Role: g.Role, Manager: g.ManagedBy}
}
