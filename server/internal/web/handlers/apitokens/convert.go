package apitokens

import (
	"time"

	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/rbac"
)

func ToTokenResponse(t tokensdomain.Token) TokenResponse {
	out := TokenResponse{
		Token:      t.Secret,
		Created:    wireTime(t.CreatedAt),
		Slug:       t.Slug,
		Name:       t.Name,
		Prefix:     t.Prefix,
		Mode:       t.Mode,
		ExpiresAt:  optionalTime(t.ExpiresAt),
		LastUsedAt: optionalTime(t.LastUsedAt),
		Scopes:     make([]scopeResponse, 0, len(t.Scopes)),
	}
	for _, sc := range t.Scopes {
		row := scopeResponse{Kind: sc.Kind, Permissions: sc.Permissions}
		if sc.Object != nil {
			row.Object = &objectRef{Slug: sc.Object.Slug, Name: sc.Object.Name}
		}
		out.Scopes = append(out.Scopes, row)
	}
	return out
}

func optionalTime(t *time.Time) *wireTime {
	if t == nil {
		return nil
	}
	w := wireTime(*t)
	return &w
}

func permissionCatalog() map[string][]permissionResponse {
	out := map[string][]permissionResponse{}
	for kind, perms := range rbac.TokenScopeCatalog() {
		for _, p := range perms {
			out[kind] = append(out[kind], permissionResponse{Name: p.Name, Description: p.Description})
		}
	}
	return out
}
