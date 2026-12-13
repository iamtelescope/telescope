package apitokens

import (
	"time"

	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
)

type TokenResponse struct {
	Token      string          `json:"token,omitempty"`
	Created    wireTime        `json:"created"`
	Slug       string          `json:"slug"`
	Name       string          `json:"name"`
	Prefix     string          `json:"prefix"`
	Mode       string          `json:"mode"`
	ExpiresAt  *wireTime       `json:"expires_at"`
	LastUsedAt *wireTime       `json:"last_used_at"`
	Scopes     []scopeResponse `json:"scopes"`
}

type scopeResponse struct {
	Kind        string     `json:"kind"`
	Object      *objectRef `json:"object"`
	Permissions []string   `json:"permissions"`
}

type objectRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type wireTime time.Time

func (t wireTime) MarshalJSON() ([]byte, error) {
	const layout = `"2006-01-02T15:04:05Z"`
	return []byte(time.Time(t).UTC().Format(layout)), nil
}

type CreateTokenRequest struct {
	Slug      string         `json:"slug"`
	Name      string         `json:"name"`
	Mode      string         `json:"mode"`
	ExpiresAt *time.Time     `json:"expires_at"`
	Scopes    []scopeRequest `json:"scopes"`
}

type scopeRequest struct {
	Kind        string   `json:"kind"`
	Object      string   `json:"object"`
	Permissions []string `json:"permissions"`
}

func (r CreateTokenRequest) Input() tokensdomain.CreateInput {
	scopes := make([]tokensdomain.ScopeInput, 0, len(r.Scopes))
	for _, sc := range r.Scopes {
		scopes = append(scopes, tokensdomain.ScopeInput{Kind: sc.Kind, Object: sc.Object, Permissions: sc.Permissions})
	}
	return tokensdomain.CreateInput{Slug: r.Slug, Name: r.Name, Mode: r.Mode, ExpiresAt: r.ExpiresAt, Scopes: scopes}
}

type DeleteTokensRequest struct {
	Slugs []string `json:"slugs"`
}

type permissionResponse struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}
