package serviceaccounts

import (
	"github.com/iamtelescope/telescope/internal/store"
)

func accountFromStore(r store.ServiceAccountListRow, perms []string) ServiceAccount {
	if perms == nil {
		perms = []string{}
	}
	return ServiceAccount{
		ID:              r.ID,
		UID:             r.UID,
		Slug:            r.Username,
		Description:     r.Description,
		IsActive:        r.IsActive,
		Etag:            r.Etag,
		CreatedAt:       r.CreatedAt,
		CreatedBy:       deref(r.CreatedByUsername),
		TokenCount:      r.TokenCount,
		TokenLastUsedAt: r.TokenLastUsedAt,
		OwnerUsers:      r.OwnerUsers,
		OwnerGroups:     r.OwnerGroups,
		OwnerAccounts:   r.OwnerAccounts,
		ManagedBy:       r.ManagedBy,
		Permissions:     perms,
	}
}

func roleBindingFromStore(r store.RoleBindingRow) RoleBinding {
	return RoleBinding{
		Role:      r.Role,
		UserID:    r.UserID,
		Username:  deref(r.Username),
		FirstName: deref(r.FirstName),
		LastName:  deref(r.LastName),
		IsActive:  r.UserIsActive != nil && *r.UserIsActive,
		GroupID:   r.GroupID,
		GroupSlug: deref(r.GroupSlug),
		GroupName: deref(r.GroupName),
		Subject:   Subject{Kind: r.SubjectKind, Name: r.SubjectName},
		CreatedAt: r.CreatedAt,
		UID:       r.UID,
		ManagedBy: r.ManagedBy,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
