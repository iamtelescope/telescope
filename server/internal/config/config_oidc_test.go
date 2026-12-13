package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func oidcYAML(t *testing.T, authBlock string) string {
	t.Helper()
	return writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
`+authBlock)
}

const oidcEntry = `
  providers:
    oidc:
      - slug: keycloak
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com/realms/main
`

func TestLoad_OIDC_HappyPath(t *testing.T) {
	cfg, err := Load(oidcYAML(t, oidcEntry+`
      - slug: entra
        name: Entra ID
        client_id: cid2
        client_secret: sec2
        issuer_url: https://login.microsoftonline.com/tenant/v2.0
        pkce_enabled: false
        default_group: viewers
        username_claim: upn
        redirect_uri: "https://telescope.example.com/sso/entra"
`))
	require.NoError(t, err)
	require.Len(t, cfg.Auth.Providers.OIDC, 2)

	kc := cfg.Auth.Providers.OIDC[0]
	assert.Equal(t, "oidc:keycloak", kc.ProviderName())
	assert.Equal(t, "keycloak", kc.DisplayName(), "the slug is shown when no name is set")
	assert.True(t, kc.PKCE(), "pkce_enabled absent must default to true")
	assert.Equal(t, "https://idp.example.com/realms/main", kc.IssuerURL)

	entra := cfg.Auth.Providers.OIDC[1]
	assert.Equal(t, "Entra ID", entra.DisplayName())
	assert.False(t, entra.PKCE())
	assert.Equal(t, "viewers", entra.DefaultGroup)
	assert.Equal(t, "upn", entra.UsernameClaim)
	assert.Equal(t, "https://telescope.example.com/sso/entra", entra.RedirectURI)
}

func TestLoad_OIDC_RequiredClaimsAndGroups(t *testing.T) {
	cfg, err := Load(oidcYAML(t, `
  providers:
    oidc:
      - slug: google
        client_id: cid
        client_secret: sec
        issuer_url: https://accounts.google.com
        required_claims:
          hd: [example.com, example.org]
        groups_claim: groups
        group_mapping:
          "Telescope Admins": admins
          sre: operators
`))
	require.NoError(t, err)
	p := cfg.Auth.Providers.OIDC[0]
	assert.Equal(t, map[string][]string{"hd": {"example.com", "example.org"}}, p.RequiredClaims)
	assert.Equal(t, "groups", p.GroupsClaim)
	assert.Equal(t, map[string]string{"Telescope Admins": "admins", "sre": "operators"}, p.GroupMapping)
}

func TestLoad_OIDC_IconAndButtonText(t *testing.T) {
	cfg, err := Load(oidcYAML(t, `
  providers:
    oidc:
      - slug: keycloak
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
      - slug: corp
        name: Corp
        client_id: cid
        client_secret: sec
        issuer_url: https://sso.example.com
        icon: okta
        button_text: Company SSO
      - slug: own
        client_id: cid
        client_secret: sec
        issuer_url: https://own.example.com
        icon: "data:image/png;base64,aWNvbg=="
`))
	require.NoError(t, err)
	p := cfg.Auth.Providers.OIDC
	assert.Equal(t, "keycloak", p[0].IconName(), "a slug that is a known name gets its icon")
	assert.Equal(t, "Sign in with keycloak", p[0].ButtonLabel())
	assert.Equal(t, "okta", p[1].IconName())
	assert.Equal(t, "Company SSO", p[1].ButtonLabel())
	assert.Equal(t, "data:image/png;base64,aWNvbg==", p[2].IconName())
	assert.Equal(t, "Sign in with own", p[2].ButtonLabel())
}

func TestLoad_OIDC_NoProvidersIsValid(t *testing.T) {
	cfg, err := Load(oidcYAML(t, `
  providers:
    oidc: []
`))
	require.NoError(t, err)
	assert.Empty(t, cfg.Auth.Providers.OIDC)
}

func TestOIDC_IssuerIsTakenAsWritten(t *testing.T) {
	cases := []struct {
		name          string
		issuer        string
		allowInsecure bool
		wantErr       string
	}{
		{name: "https", issuer: "https://idp.example.com"},
		{name: "a trailing slash is part of the issuer", issuer: "https://acme.eu.auth0.com/"},
		{name: "a path", issuer: "https://idp.example.com/oauth2/default"},
		{name: "no scheme", issuer: "idp.example.com", wantErr: "must be an https URL"},
		{name: "query rejected", issuer: "https://idp.example.com?x=1", wantErr: "without query or fragment"},
		{name: "non-http scheme rejected", issuer: "ftp://idp.example.com", wantErr: "must be an https URL"},
		{name: "http refused by default", issuer: "http://127.0.0.1:9877", wantErr: "allow_insecure_issuer"},
		{name: "http on localhost refused by default", issuer: "http://localhost:8080", wantErr: "allow_insecure_issuer"},
		{name: "http allowed when configured", issuer: "http://127.0.0.1:9877", allowInsecure: true},
		{name: "the flag does not excuse a non-http scheme", issuer: "ftp://idp.example.com", allowInsecure: true, wantErr: "must be an https URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := OIDCProviderConfig{Slug: "idp", ClientID: "c", ClientSecret: "s", IssuerURL: tc.issuer, AllowInsecureIssuer: tc.allowInsecure}
			err := o.validate(0)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Contains(t, err.Error(), "auth.providers.oidc[0].issuer_url")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestLoad_OIDC_AnEntryNeedsItsFields(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		want  string
	}{
		{"no slug", `
      - client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com`, "auth.providers.oidc[0].slug is required"},
		{"a slug that is not a slug", `
      - slug: "Key Cloak"
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com`, "auth.providers.oidc[0].slug"},
		{"no client_id", `
      - slug: kc
        client_secret: sec
        issuer_url: https://idp.example.com`, "auth.providers.oidc[0].client_id is required"},
		{"no secret", `
      - slug: kc
        client_id: cid
        issuer_url: https://idp.example.com`, "auth.providers.oidc[0].client_secret is required"},
		{"no issuer", `
      - slug: kc
        client_id: cid
        client_secret: sec`, "auth.providers.oidc[0].issuer_url is required"},
		{"a scope without openid", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        scope: "profile email"`, `must include "openid"`},
		{"a relative redirect_uri", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        redirect_uri: "/login/oidc/kc/callback"`, "auth.providers.oidc[0].redirect_uri"},
		{"a default_group that is not a slug", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        default_group: "   "`, "auth.providers.oidc[0].default_group"},
		{"an icon that is not known", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        icon: google`, "auth.providers.oidc[0].icon: must be one of"},
		{"an icon of a type that is not an image", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        icon: "data:text/html;base64,PGI+"`, "auth.providers.oidc[0].icon: image type"},
		{"a button text that is too long", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        button_text: "` + strings.Repeat("x", 61) + `"`, "button_text is longer than 60 characters"},
		{"a required claim without values", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        required_claims:
          hd: []`, "auth.providers.oidc[0].required_claims.hd has no values"},
		{"a mapping without the claim", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        group_mapping:
          idp-admins: admins`, "groups_claim and group_mapping work only together"},
		{"the claim without a mapping", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        groups_claim: groups`, "groups_claim and group_mapping work only together"},
		{"a mapping to a name that is not a slug", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        groups_claim: groups
        group_mapping:
          idp-admins: "Admins Group"`, "auth.providers.oidc[0].group_mapping.idp-admins is a group slug"},
		{"a mapping to the default group", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
        default_group: viewers
        groups_claim: groups
        group_mapping:
          idp-all: viewers`, "the default_group of this provider"},
		{"the same slug twice", `
      - slug: kc
        client_id: cid
        client_secret: sec
        issuer_url: https://idp.example.com
      - slug: kc
        client_id: cid2
        client_secret: sec2
        issuer_url: https://other.example.com`, `auth.providers.oidc[1].slug "kc" is a duplicate`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(oidcYAML(t, "  providers:\n    oidc:"+tc.entry+"\n"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoad_OIDC_ForceProvider(t *testing.T) {
	t.Run("a provider that is not in the list is refused", func(t *testing.T) {
		_, err := Load(oidcYAML(t, oidcEntry+`
  force_auth_provider: "oidc:entra"
  allowed_local_users: ["telescope"]
`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "names no entry of auth.providers.oidc")
	})

	t.Run("a name that is not a provider is refused", func(t *testing.T) {
		_, err := Load(oidcYAML(t, oidcEntry+`
  force_auth_provider: keycloak
  allowed_local_users: ["telescope"]
`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `use "github" or "oidc:<slug>"`)
	})

	t.Run("a provider of the list is accepted", func(t *testing.T) {
		_, err := Load(oidcYAML(t, oidcEntry+`
  force_auth_provider: "oidc:keycloak"
  allowed_local_users: ["telescope"]
`))
		assert.NoError(t, err)
	})

	t.Run("without allowed_local_users it is refused", func(t *testing.T) {
		_, err := Load(oidcYAML(t, oidcEntry+`
  force_auth_provider: "oidc:keycloak"
`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "auth.allowed_local_users is required")
	})
}
