package savedviews

import (
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func savedViewFromStore(r store.SavedView, owner, updatedBy *UserRef, u model.Principal, sourcePerms []string) (SavedView, error) {
	data, err := decodeData(r.Data)
	if err != nil {
		return SavedView{}, err
	}
	return SavedView{
		ID:          r.ID,
		UID:         r.UID,
		Slug:        r.Slug,
		Name:        r.Name,
		Description: r.Description,
		SourceID:    r.SourceID,
		Owner:       owner,
		Scope:       r.Scope,
		Shared:      r.Shared,
		Data:        data,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
		UpdatedBy:   updatedBy,
		Version:     r.Version,
		ManagedBy:   r.ManagedBy,
		Permissions: viewPermissions(r, u, sourcePerms),
		Kind:        viewKind(r, u),
		Etag:        r.Etag,
	}, nil
}

func userRefFromStore(u store.User) *UserRef {
	return &UserRef{
		ID:        u.ID,
		Username:  u.Username,
		FirstName: u.FirstName,
		LastName:  u.LastName,
	}
}

func viewPermissions(v store.SavedView, u model.Principal, sourcePerms []string) []string {
	out := []string{}
	if v.Scope == ScopePersonal {
		if v.UserID != nil && *v.UserID == u.ID {
			return []string{"edit", "read"}
		}
		if v.Shared {
			return []string{"read"}
		}
		return out
	}

	if slices.Contains(sourcePerms, rbac.PermSourceRead) {
		out = append(out, "read")
	}
	if slices.Contains(sourcePerms, rbac.PermSourceManageSavedViews) {
		out = append(out, "edit")
	}
	slices.Sort(out)
	return out
}

func viewKind(v store.SavedView, u model.Principal) string {
	if v.Scope == ScopeSource {
		return KindSource
	}
	if v.UserID != nil && *v.UserID == u.ID {
		return KindUser
	}
	return KindShared
}
