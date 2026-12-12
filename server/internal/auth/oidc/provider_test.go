package oidc

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
)

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestNewHandler_NilWhenClientIDOrSlugEmpty(t *testing.T) {
	assert.Nil(t, NewHandler(Config{Slug: "kc"}, nil, discard(), auth.CookieConfig{}), "no client id, no handler")
	assert.Nil(t, NewHandler(Config{ClientID: "cid"}, nil, discard(), auth.CookieConfig{}), "no slug, no handler")
}

func TestNewHandler_EachProviderHasItsOwnPathsAndCookies(t *testing.T) {
	a := NewHandler(Config{Slug: "keycloak", ClientID: "cid"}, nil, discard(), auth.CookieConfig{})
	b := NewHandler(Config{Slug: "entra", Name: "Entra ID", ClientID: "cid"}, nil, discard(), auth.CookieConfig{})
	assert.Equal(t, "/login/oidc/keycloak/callback", a.CallbackRoute())
	assert.Equal(t, "/login/oidc/entra/callback", b.CallbackRoute())
	assert.NotEqual(t, a.StateCookieName(), b.StateCookieName())
	assert.NotEqual(t, a.NonceCookieName(), b.NonceCookieName())
	assert.NotEqual(t, a.PKCECookieName(), b.PKCECookieName())
	assert.Equal(t, "keycloak", a.Name(), "the slug is the name when no name is set")
	assert.Equal(t, "Entra ID", b.Name())
	assert.Equal(t, "oidc:keycloak", ProviderName(a.Slug()))
}

func TestNewHandler_SecureFlowCookiesAreHostCookies(t *testing.T) {
	h := NewHandler(Config{Slug: "kc", ClientID: "cid", BasePath: "/telescope"}, nil, discard(),
		auth.CookieConfig{Secure: true, BasePath: "/telescope"})
	for _, name := range []string{h.StateCookieName(), h.NonceCookieName(), h.PKCECookieName()} {
		assert.True(t, strings.HasPrefix(name, "__Host-telescope_oidc_kc_"), name)
	}
	w := httptest.NewRecorder()
	h.setFlowCookie(w, h.StateCookieName(), "v")
	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "/", cookies[0].Path)
	assert.True(t, cookies[0].Secure)
	assert.Empty(t, cookies[0].Domain)

	plain := NewHandler(Config{Slug: "kc", ClientID: "cid"}, nil, discard(), auth.CookieConfig{})
	assert.Equal(t, "telescope_oidc_kc_state", plain.StateCookieName(), "plain http keeps the old name")
}

func TestNewHandler_DefaultScopes(t *testing.T) {
	h := NewHandler(Config{Slug: "kc", ClientID: "cid"}, nil, discard(), auth.CookieConfig{})
	assert.Equal(t, []string{"openid", "profile", "email"}, h.Scopes())
}

func TestNewHandler_CustomScopesPreserved(t *testing.T) {
	h := NewHandler(Config{Slug: "kc", ClientID: "cid", Scopes: []string{"openid", "groups"}}, nil, discard(), auth.CookieConfig{})
	assert.Equal(t, []string{"openid", "groups"}, h.Scopes())
}

func TestClaims_UsernameFallbackChain(t *testing.T) {
	cases := []struct {
		name   string
		claims idTokenClaims
		want   string
	}{
		{
			name:   "preferred_username wins",
			claims: idTokenClaims{Sub: "s1", PreferredUsername: "jdoe", Email: "j@x.io"},
			want:   "jdoe",
		},
		{
			name:   "a verified email when preferred_username is empty",
			claims: idTokenClaims{Sub: "s1", Email: "j@x.io", EmailVerified: true},
			want:   "j@x.io",
		},
		{
			name:   "whitespace preferred_username falls through",
			claims: idTokenClaims{Sub: "s1", PreferredUsername: "   ", Email: "j@x.io", EmailVerified: true},
			want:   "j@x.io",
		},
		{
			name:   "an unverified email is a claim about someone else's mailbox",
			claims: idTokenClaims{Sub: "s1", Email: "j@x.io"},
			want:   "oidc-s1",
		},
		{
			name:   "zero-width characters are stripped, not stored",
			claims: idTokenClaims{Sub: "s1", PreferredUsername: "jd\u200boe"},
			want:   "jdoe",
		},
		{
			// Rendered with the override in place this reads "admin.jpg"; the
			// override is dropped, so what is stored and shown is the literal
			// sequence the provider sent, in the order it sent it.
			name:   "a right-to-left override loses its trick",
			claims: idTokenClaims{Sub: "s1", PreferredUsername: "admin\u202egpj."},
			want:   "admingpj.",
		},
		{
			name:   "a name that is nothing but invisible characters falls back",
			claims: idTokenClaims{Sub: "s1", PreferredUsername: "\u200b\u200b"},
			want:   "oidc-s1",
		},
		{
			name:   "sub as last resort",
			claims: idTokenClaims{Sub: "00u1abc"},
			want:   "oidc-00u1abc",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.claims.username(""))
		})
	}
}

func TestClaims_UsernameFromTheClaimOfTheConfig(t *testing.T) {
	cl := idTokenClaims{Sub: "s1", PreferredUsername: "jdoe", raw: map[string]any{"login": "jane", "n": 5, "blank": "  "}}
	assert.Equal(t, "jane", cl.username("login"))
	assert.Equal(t, "oidc-s1", cl.username("missing"), "a claim that is not in the token does not fall to another claim")
	assert.Equal(t, "oidc-s1", cl.username("n"), "a claim that is not text is not a name")
	assert.Equal(t, "oidc-s1", cl.username("blank"))
	assert.Equal(t, "jane", cl.displayName("login"))
}

func TestClaims_DisplayNameFallsBackToUsername(t *testing.T) {
	cl := idTokenClaims{Sub: "s1", PreferredUsername: "jdoe"}
	assert.Equal(t, "jdoe", cl.displayName(""))

	cl.Name = "Jane Doe"
	assert.Equal(t, "Jane Doe", cl.displayName(""))
}

func TestClaims_DisplayNameTruncatesOnRuneBoundary(t *testing.T) {
	cl := idTokenClaims{Sub: "s1", Name: strings.Repeat("é", displayNameMaxLen+10)}
	got := cl.displayName("")
	assert.Equal(t, displayNameMaxLen, len([]rune(got)))
	assert.Equal(t, strings.Repeat("é", displayNameMaxLen), got,
		"truncation must slice on rune boundaries, never mid-rune")
}

func TestStateValue_ShapeAndUniqueness(t *testing.T) {
	a, err := newStateValue()
	assert.NoError(t, err)
	b, err := newStateValue()
	assert.NoError(t, err)
	assert.Len(t, a, 43, "32 random bytes base64-url-no-pad → 43 chars")
	assert.NotEqual(t, a, b)
}
