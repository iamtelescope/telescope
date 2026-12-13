package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
)

func discoveryIdP(t *testing.T, tls bool, endpoints func(base string) map[string]string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		doc := map[string]any{
			"issuer":                                srv.URL,
			"id_token_signing_alg_values_supported": []string{"RS256"},
		}
		for k, v := range endpoints(srv.URL) {
			doc[k] = v
		}
		_ = json.NewEncoder(w).Encode(doc)
	})
	if tls {
		srv = httptest.NewTLSServer(mux)
	} else {
		srv = httptest.NewServer(mux)
	}
	t.Cleanup(srv.Close)
	return srv
}

func handlerFor(srv *httptest.Server) *Handler {
	h := NewHandler(Config{Slug: "idp", ClientID: "cid", ClientSecret: "secret", IssuerURL: srv.URL}, nil, discard(), auth.CookieConfig{})
	h.httpc = srv.Client()
	return h
}

func TestDiscovery_HTTPSIssuerRefusesPlainHTTPEndpoints(t *testing.T) {
	plain := "http://idp.example.com"
	for _, tc := range []struct {
		name  string
		field string
	}{
		{"token endpoint", "token_endpoint"},
		{"signing keys", "jwks_uri"},
		{"authorization endpoint", "authorization_endpoint"},
		{"userinfo endpoint", "userinfo_endpoint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := discoveryIdP(t, true, func(base string) map[string]string {
				eps := map[string]string{
					"authorization_endpoint": base + "/authorize",
					"token_endpoint":         base + "/token",
					"jwks_uri":               base + "/keys",
					"userinfo_endpoint":      base + "/userinfo",
				}
				eps[tc.field] = plain + "/" + tc.field
				return eps
			})
			h := handlerFor(srv)

			oauthCfg, verifier, err := h.initProvider(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.field)
			assert.Nil(t, oauthCfg, "no token endpoint may be used")
			assert.Nil(t, verifier, "no key may be taken")
			assert.Nil(t, h.oauthCfg, "a refused discovery is not cached")
		})
	}
}

func TestDiscovery_HTTPSIssuerRefusesAMissingEndpoint(t *testing.T) {
	srv := discoveryIdP(t, true, func(base string) map[string]string {
		return map[string]string{
			"authorization_endpoint": base + "/authorize",
			"jwks_uri":               base + "/keys",
		}
	})
	_, _, err := handlerFor(srv).initProvider(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "token_endpoint")
}

func TestDiscovery_HTTPSIssuerWithHTTPSEndpointsIsAccepted(t *testing.T) {
	srv := discoveryIdP(t, true, func(base string) map[string]string {
		return map[string]string{
			"authorization_endpoint": base + "/authorize",
			"token_endpoint":         base + "/token",
			"jwks_uri":               base + "/keys",
		}
	})
	oauthCfg, verifier, err := handlerFor(srv).initProvider(context.Background())
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(oauthCfg.Endpoint.TokenURL, "https://"))
	assert.NotNil(t, verifier)
}

func TestDiscovery_HTTPIssuerMayUseHTTPEndpoints(t *testing.T) {
	srv := discoveryIdP(t, false, func(base string) map[string]string {
		return map[string]string{
			"authorization_endpoint": base + "/authorize",
			"token_endpoint":         base + "/token",
			"jwks_uri":               base + "/keys",
		}
	})
	_, _, err := handlerFor(srv).initProvider(context.Background())
	require.NoError(t, err, "allow_insecure_issuer already accepted plain http for the whole provider")
}
