package apitokens

import "github.com/iamtelescope/telescope/internal/store"

func tokenFromStore(r store.APIToken, scopes []store.APITokenScope) Token {
	out := Token{
		ID:         r.ID,
		UID:        r.UID,
		UserID:     r.UserID,
		Slug:       r.Slug,
		Name:       r.Name,
		Prefix:     r.Prefix,
		Mode:       r.Mode,
		CreatedAt:  r.CreatedAt,
		ExpiresAt:  r.ExpiresAt,
		LastUsedAt: r.LastUsedAt,
		Scopes:     make([]Scope, 0, len(scopes)),
	}
	for _, sc := range scopes {
		out.Scopes = append(out.Scopes, scopeFromStore(sc))
	}
	return out
}

func scopeFromStore(sc store.APITokenScope) Scope {
	out := Scope{Kind: sc.Kind, Permissions: sc.Permissions}
	switch {
	case sc.SourceSlug != nil:
		out.Object = &ObjectRef{Slug: *sc.SourceSlug, Name: deref(sc.SourceName)}
	case sc.ConnectionSlug != nil:
		out.Object = &ObjectRef{Slug: *sc.ConnectionSlug, Name: deref(sc.ConnectionName)}
	case sc.ServiceAccountName != nil:
		out.Object = &ObjectRef{Slug: *sc.ServiceAccountName, Name: *sc.ServiceAccountName}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
