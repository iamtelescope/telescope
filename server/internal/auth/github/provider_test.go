package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/iamtelescope/telescope/internal/auth"
)

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

func newTestHandler(t *testing.T, orgs []string, apiBase string) *Handler {
	t.Helper()
	return NewHandler(
		Config{
			ClientID:      "cid",
			ClientSecret:  "cs",
			Organizations: orgs,
			RedirectURL:   "http://localhost/login/github/callback",
			Endpoint: oauth2.Endpoint{
				AuthURL:  "http://stub/authorize",
				TokenURL: "http://stub/token",
			},
			APIBaseURL: apiBase,
		},
		nil,
		silentLogger(),
		auth.CookieConfig{Secure: false},
	)
}

func TestScopes_OrgsEmpty_OnlyReadUser(t *testing.T) {
	h := newTestHandler(t, nil, "")
	assert.Equal(t, []string{scopeReadUser}, h.Scopes(),
		"empty allowlist → no read:org scope requested")
}

func TestScopes_OrgsPresent_AddsReadOrg(t *testing.T) {
	h := newTestHandler(t, []string{"acme"}, "")
	assert.Equal(t, []string{scopeReadUser, scopeReadOrg}, h.Scopes(),
		"non-empty allowlist → read:org scope requested")
}

func TestNewHandler_DefaultsAPIBaseAndEndpoint(t *testing.T) {
	h := NewHandler(
		Config{ClientID: "x", ClientSecret: "y", RedirectURL: "r"},
		nil, silentLogger(), auth.CookieConfig{},
	)
	assert.Equal(t, "https://api.github.com", h.apiBase,
		"APIBaseURL defaults to public GitHub when empty")
	assert.NotEmpty(t, h.oauthCfg.Endpoint.AuthURL,
		"Endpoint defaults to oauth2/github when zero")
	assert.NotEmpty(t, h.oauthCfg.Endpoint.TokenURL)
}

func TestStateCookie_SetThenClear(t *testing.T) {
	h := newTestHandler(t, nil, "")

	w := httptest.NewRecorder()
	h.setStateCookie(w, "state-value-xyz")

	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	c := cookies[0]
	assert.Equal(t, StateCookieName, c.Name)
	assert.Equal(t, "state-value-xyz", c.Value)
	assert.Equal(t, stateCookiePathRel, c.Path)
	assert.True(t, c.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
	assert.Equal(t, int(stateLifetime.Seconds()), c.MaxAge,
		"Max-Age matches the documented 10-minute lifetime")
	assert.False(t, c.Secure, "Secure flag mirrors cookieCfg.Secure (false in tests)")

	w2 := httptest.NewRecorder()
	h.clearStateCookie(w2)
	cleared := w2.Result().Cookies()
	require.Len(t, cleared, 1)
	assert.Equal(t, StateCookieName, cleared[0].Name)
	assert.Equal(t, -1, cleared[0].MaxAge, "Max-Age=-1 is the browser's delete signal")
	assert.Equal(t, stateCookiePathRel, cleared[0].Path,
		"clear must scope to the same path or the browser keeps the original cookie")
}

func TestStateCookie_SecureMirrorsCookieCfg(t *testing.T) {
	h := NewHandler(
		Config{ClientID: "x", ClientSecret: "y"},
		nil, silentLogger(),
		auth.CookieConfig{Secure: true},
	)
	w := httptest.NewRecorder()
	h.setStateCookie(w, "v")
	c := w.Result().Cookies()[0]
	assert.True(t, c.Secure, "production CookieConfig{Secure: true} flows to state cookie")
}

func TestNewStateValue_RandomAndCorrectLength(t *testing.T) {
	seen := map[string]struct{}{}
	for i := 0; i < 64; i++ {
		v, err := newStateValue()
		require.NoError(t, err)

		assert.Len(t, v, 43, "state value is fixed-length base64-url-no-pad of 32 random bytes")
		_, dup := seen[v]
		assert.False(t, dup, "state values must not repeat")
		seen[v] = struct{}{}
	}
}

func TestVerifyOrgMembership_FirstSucceeds(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, "/user/memberships/orgs/acme", r.URL.Path)
		_ = json.NewEncoder(w).Encode(orgMembership{State: "active"})
	}))
	defer srv.Close()

	h := newTestHandler(t, []string{"acme", "wont-be-called"}, srv.URL)
	err := h.verifyOrgMembership(context.Background(), "tok", h.orgs)
	require.NoError(t, err)
	assert.Equal(t, 1, calls, "first org passed; loop must short-circuit")
}

func TestVerifyOrgMembership_NoOrgsConfigured(t *testing.T) {
	h := newTestHandler(t, nil, "http://unused")
	err := h.verifyOrgMembership(context.Background(), "tok", nil)
	require.NoError(t, err, "no allowlist → org check is a no-op")
}

func TestVerifyOrgMembership_AllDeny_ReturnsNotMember(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	h := newTestHandler(t, []string{"a", "b"}, srv.URL)
	err := h.verifyOrgMembership(context.Background(), "tok", h.orgs)
	require.Error(t, err)
	assert.ErrorIs(t, err, errOrgNotMember,
		"all-4xx must return errOrgNotMember so the callback can map to 403")
}

func TestVerifyOrgMembership_AllUpstream5xx_FailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	h := newTestHandler(t, []string{"a", "b"}, srv.URL)
	err := h.verifyOrgMembership(context.Background(), "tok", h.orgs)
	require.Error(t, err)
	assert.False(t, errors.Is(err, errOrgNotMember),
		"all-5xx must NOT be reported as 'not a member' — caller would 403; instead must 502")
	assert.Contains(t, err.Error(), "org membership check failed",
		"caller distinguishes upstream failure from definitive denial via the message")
}

func TestVerifyOrgMembership_MixedDenyAnd5xx_PrefersDenial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/orgs/a") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	h := newTestHandler(t, []string{"a", "b"}, srv.URL)
	err := h.verifyOrgMembership(context.Background(), "tok", h.orgs)
	require.Error(t, err)
	assert.ErrorIs(t, err, errOrgNotMember,
		"at least one definitive deny + some 5xx → still errOrgNotMember (don't escalate to 502 if we have evidence)")
}

func TestVerifyOrgMembership_2xxButInactive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(orgMembership{State: "pending"})
	}))
	defer srv.Close()

	h := newTestHandler(t, []string{"a"}, srv.URL)
	err := h.verifyOrgMembership(context.Background(), "tok", h.orgs)
	require.Error(t, err)
	assert.ErrorIs(t, err, errOrgNotMember,
		"200 with state != active is functionally equivalent to a 4xx for allowlist purposes")
}

func TestFetchProfile_HappyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/user", r.URL.Path)
		require.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"id": 42, "login": "alice", "name": "Alice", "avatar_url": "https://a/x.png", "ignored": "stuff"}`))
	}))
	defer srv.Close()

	h := newTestHandler(t, nil, srv.URL)
	p, err := h.fetchProfile(context.Background(), "test-token")
	require.NoError(t, err)
	assert.Equal(t, int64(42), p.ID)
	assert.Equal(t, "alice", p.Login)
	assert.Equal(t, "Alice", p.Name)
	assert.Equal(t, "https://a/x.png", p.AvatarURL)
}

func TestFetchProfile_RejectsMissingIDOrLogin(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"missing id", `{"login":"alice"}`},
		{"missing login", `{"id":1}`},
		{"empty body", `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			h := newTestHandler(t, nil, srv.URL)
			_, err := h.fetchProfile(context.Background(), "tok")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "missing id or login")
		})
	}
}

func TestFetchProfile_Non200_SurfacesStatusNotBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"sensitive": "should-not-leak"}`))
	}))
	defer srv.Close()

	h := newTestHandler(t, nil, srv.URL)
	_, err := h.fetchProfile(context.Background(), "tok")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 401")
	assert.NotContains(t, err.Error(), "sensitive",
		"response body must never appear in the error — could log a token by accident")
}
