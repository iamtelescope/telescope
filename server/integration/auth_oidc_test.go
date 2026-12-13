package integration

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	oidcauth "github.com/iamtelescope/telescope/internal/auth/oidc"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
)

type stubIdP struct {
	server *httptest.Server
	key    *rsa.PrivateKey

	claims      map[string]any
	audience    string
	tokenStatus int
	omitIDToken bool

	exchangedCodes []string
	codeVerifiers  []string
}

func newStubIdP(t *testing.T) *stubIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	s := &stubIdP{key: key, audience: "test-cid"}

	mux := http.NewServeMux()

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                s.server.URL,
			"authorization_endpoint":                s.server.URL + "/authorize",
			"token_endpoint":                        s.server.URL + "/token",
			"jwks_uri":                              s.server.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})

	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": "test-key",
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(s.key.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(s.key.E)).Bytes()),
			}},
		})
	})

	mux.HandleFunc("/authorize", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		s.exchangedCodes = append(s.exchangedCodes, r.PostForm.Get("code"))
		if v := r.PostForm.Get("code_verifier"); v != "" {
			s.codeVerifiers = append(s.codeVerifiers, v)
		}
		status := s.tokenStatus
		if status == 0 {
			status = http.StatusOK
		}
		body := map[string]any{
			"access_token": "at_test",
			"token_type":   "Bearer",
			"expires_in":   3600,
		}
		if !s.omitIDToken {
			body["id_token"] = s.signIDToken(t)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	})

	s.server = httptest.NewServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

func (s *stubIdP) signIDToken(t *testing.T) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss":   s.server.URL,
		"aud":   s.audience,
		"exp":   now.Add(time.Hour).Unix(),
		"iat":   now.Unix(),
		"sub":   "00u-default",
		"nonce": testOIDCNonce,
	}
	maps.Copy(claims, s.claims)

	header := map[string]string{"alg": "RS256", "kid": "test-key", "typ": "JWT"}
	hb, err := json.Marshal(header)
	require.NoError(t, err)
	cb, err := json.Marshal(claims)
	require.NoError(t, err)

	signingInput := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	require.NoError(t, err)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

type oidcRouterOpts struct {
	pkce           bool
	defaultGroup   string
	basePath       string
	force          bool
	icon           string
	buttonText     string
	requiredClaims map[string][]string
	groupsClaim    string
	groupMapping   map[string]string
}

func buildOIDCRouter(t *testing.T, s store.Store, stub *stubIdP, pkce bool) *gin.Engine {
	t.Helper()
	return buildOIDCRouterWith(t, s, stub, oidcRouterOpts{pkce: pkce})
}

func buildOIDCRouterWith(t *testing.T, s store.Store, stub *stubIdP, opts oidcRouterOpts) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	authHandler, err := auth.NewHandler(s, testutil.AuditRecorder(), testutil.SilentLogger(), auth.CookieConfig{Secure: false})
	require.NoError(t, err)
	forced := ""
	if opts.force {
		forced = testOIDCProvider
	}
	authHandler.SetProviderUX(false, []auth.LoginProvider{{Slug: testOIDCSlug, Name: "Test IdP", Provider: testOIDCProvider, Icon: opts.icon, ButtonText: opts.buttonText}}, forced)
	authHandler.SetBasePath(opts.basePath)

	ok := oidcauth.NewHandler(oidcauth.Config{
		Audit:        testutil.AuditRecorder(),
		Slug:         testOIDCSlug,
		Name:         "Test IdP",
		ClientID:     "test-cid",
		ClientSecret: "test-secret",
		IssuerURL:    stub.server.URL,
		RedirectURL:  "http://localhost" + common.JoinBasePath(opts.basePath, "/login/oidc/idp/callback"),
		PKCE:         opts.pkce,
		DefaultGroup: opts.defaultGroup,
		BasePath:     opts.basePath,

		RenderError:    authHandler.RenderProviderError,
		RequiredClaims: opts.requiredClaims,
		GroupsClaim:    opts.groupsClaim,
		GroupMapping:   opts.groupMapping,
	}, s, testutil.SilentLogger(), auth.CookieConfig{Secure: false})
	require.NotNil(t, ok)

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	usersHandler := usershandler.NewHandler(usersSvc, s)
	rbacHandler := rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil)
	uiHandler := testutil.NewUIHandler(t)
	configHandler := testutil.NewConfigHandler(t)
	apiTokensHandler := testutil.NewAPITokensHandler(t, s)
	connectionsHandler := testutil.NewConnectionsHandler(t, s)
	sourcesHandler := testutil.NewSourcesHandler(t, s)
	savedViewsHandler := testutil.NewSavedViewsHandler(t, s)
	servicesHandler := testutil.NewServicesHandler(t, s)
	return web.NewRouter(testutil.SilentLogger(), opts.basePath, nil, s, authHandler, nil, []*oidcauth.Handler{ok}, uiHandler, usersHandler, rbacHandler, configHandler, apiTokensHandler, connectionsHandler, sourcesHandler, savedViewsHandler, servicesHandler, nil, nil)
}

// The nonce the stub signs into every ID token, and the one the flow cookies
// carry: a callback only completes when the two agree.
const testOIDCNonce = "test-nonce-value"

const (
	testOIDCSlug        = "idp"
	testOIDCProvider    = "oidc:idp"
	testOIDCStateCookie = "telescope_oidc_idp_state"
	testOIDCNonceCookie = "telescope_oidc_idp_nonce"
	testOIDCPKCECookie  = "telescope_oidc_idp_pkce"
)

func plantOIDCFlowCookies(t *testing.T, ts *httptest.Server, client *http.Client, state, verifier string) {
	t.Helper()
	plantOIDCFlowCookiesWithNonce(t, ts, client, state, verifier, testOIDCNonce)
}

func plantOIDCFlowCookiesWithNonce(t *testing.T, ts *httptest.Server, client *http.Client, state, verifier, nonce string) {
	t.Helper()
	u, _ := url.Parse(ts.URL + "/login/oidc/idp")
	cookies := []*http.Cookie{{
		Name:  testOIDCStateCookie,
		Value: state,
		Path:  "/login/oidc/idp",
	}}
	if nonce != "" {
		cookies = append(cookies, &http.Cookie{
			Name:  testOIDCNonceCookie,
			Value: nonce,
			Path:  "/login/oidc/idp",
		})
	}
	if verifier != "" {
		cookies = append(cookies, &http.Cookie{
			Name:  testOIDCPKCECookie,
			Value: verifier,
			Path:  "/login/oidc/idp",
		})
	}
	client.Jar.SetCookies(u, cookies)
}

func TestOIDC_Disabled_Returns404(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	for _, path := range []string{"/login/oidc/idp", "/login/oidc/idp/callback"} {
		t.Run(path, func(t *testing.T) {
			resp, err := client.Get(ts.URL + path)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, http.StatusNotFound, resp.StatusCode,
				"%s must return 404 when provider disabled", path)
			assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
			assert.Nil(t, testutil.FindCookie(resp, testOIDCStateCookie),
				"%s must NOT issue a state cookie when provider disabled", path)
		})
	}
}

func TestOIDC_Start_SetsCookiesAndRedirects(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	engine := buildOIDCRouter(t, s, stub, true)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/oidc/idp")
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	stateCookie := testutil.FindCookie(resp, testOIDCStateCookie)
	require.NotNil(t, stateCookie, "state cookie must be set on the redirect response")
	assert.True(t, stateCookie.HttpOnly)
	assert.Equal(t, "/login/oidc/idp", stateCookie.Path)
	assert.Equal(t, http.SameSiteLaxMode, stateCookie.SameSite)
	assert.Greater(t, stateCookie.MaxAge, 0)

	pkceCookie := testutil.FindCookie(resp, testOIDCPKCECookie)
	require.NotNil(t, pkceCookie, "PKCE verifier cookie must be set when PKCE enabled")
	assert.True(t, pkceCookie.HttpOnly)

	loc, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/authorize", loc.Path)
	q := loc.Query()
	assert.Equal(t, stateCookie.Value, q.Get("state"), "state query param must equal the cookie value")
	assert.Equal(t, "test-cid", q.Get("client_id"))
	assert.Contains(t, q.Get("scope"), "openid")
	assert.Equal(t, "S256", q.Get("code_challenge_method"))

	wantChallenge := sha256.Sum256([]byte(pkceCookie.Value))
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(wantChallenge[:]), q.Get("code_challenge"))
}

func TestOIDC_Start_NoPKCECookieWhenDisabled(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/oidc/idp")
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Nil(t, testutil.FindCookie(resp, testOIDCPKCECookie))

	loc, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Empty(t, loc.Query().Get("code_challenge"))
}

func TestOIDC_Callback_HappyPath_NewUser(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	username := testutil.UniqueUsername(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": username,
		"email":              username + "@example.com",
		"name":               "Alice Idp",
		"picture":            "https://avatars/idp.png",
	}

	engine := buildOIDCRouter(t, s, stub, true)
	ts, client := testutil.NewServer(t, engine)

	verifier := "verifier-verifier-verifier-verifier-verifier"
	plantOIDCFlowCookies(t, ts, client, "test-state-value", verifier)
	resp, err := client.Get(fmt.Sprintf("%s/login/oidc/idp/callback?code=test-code&state=%s", ts.URL, "test-state-value"))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"))

	sessCookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, sessCookie, "session cookie must be set on successful login")
	assert.True(t, sessCookie.HttpOnly)
	assert.Greater(t, sessCookie.MaxAge, 0)

	require.Len(t, stub.exchangedCodes, 1)
	assert.Equal(t, "test-code", stub.exchangedCodes[0])
	require.Len(t, stub.codeVerifiers, 1)
	assert.Equal(t, verifier, stub.codeVerifiers[0])

	created, err := s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	require.NoError(t, err)
	assert.Equal(t, username, created.Username)
	assert.Equal(t, "Alice Idp", created.FirstName,
		"no given_name/family_name claim in this fixture, so the combined name falls back whole into FirstName")
	assert.Equal(t, "", created.LastName)
	assert.Equal(t, testOIDCProvider, created.ProviderName())
	require.NotNil(t, created.ProviderUserID)
	assert.Equal(t, sub, *created.ProviderUserID)
	assert.Equal(t, "https://avatars/idp.png", created.AvatarURL)
	assert.True(t, created.IsActive)
	assert.Nil(t, created.PasswordHash, "users of a provider have no password hash")
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })
}

func TestOIDC_Callback_ReturningUser_RefreshesProfile(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	username := testutil.UniqueUsername(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": username,
		"name":               "Old Name",
		"picture":            "https://avatars/old.png",
	}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "state-one", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c1&state=state-one")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	first, err := s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), first.ID) })

	stub.claims["name"] = "New Name"
	stub.claims["picture"] = "https://avatars/new.png"

	plantOIDCFlowCookies(t, ts, client, "state-two", "")
	resp, err = client.Get(ts.URL + "/login/oidc/idp/callback?code=c2&state=state-two")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	second, err := s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	require.NoError(t, err)
	assert.Equal(t, first.ID, second.ID, "returning login must reuse the row, not insert")
	assert.Equal(t, "New Name", second.FirstName)
	assert.Equal(t, "https://avatars/new.png", second.AvatarURL)
	require.NotNil(t, second.LastLoginAt)
}

func TestOIDC_Callback_UsernameCollision_Suffixed(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	username := testutil.UniqueUsername(t)
	testutil.CreateLocalUser(t, s, username, "p@ssword12")
	sub := "00u-" + testutil.UniqueProviderID(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": username,
	}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "state-x", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=state-x")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	created, err := s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	require.NoError(t, err)
	assert.Equal(t, username+"-idp", created.Username,
		"colliding username must be disambiguated with the slug of the provider as a suffix")
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })
}

func TestOIDC_Callback_InactiveUser_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": testutil.UniqueUsername(t),
	}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "state-a", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c1&state=state-a")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	created, err := s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })
	require.NoError(t, s.SetUserActive(context.Background(), created.ID, false))

	plantOIDCFlowCookies(t, ts, client, "state-b", "")
	resp, err = client.Get(ts.URL + "/login/oidc/idp/callback?code=c2&state=state-b")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	if sess := testutil.FindCookie(resp, auth.SessionCookieName); sess != nil {
		assert.Empty(t, sess.Value, "inactive user must NOT receive a session cookie")
		assert.LessOrEqual(t, sess.MaxAge, 0)
	}
}

func TestOIDC_Callback_StateMismatch_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "the-real-state", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=a-forged-state")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, stub.exchangedCodes, "no token exchange may happen on state mismatch")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName))
}

func TestOIDC_Callback_ProviderError_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?error=access_denied&state=whatever")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, stub.exchangedCodes)
}

func TestOIDC_Callback_WrongAudience_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	stub.audience = "some-other-client"
	stub.claims = map[string]any{"sub": "00u-" + testutil.UniqueProviderID(t)}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "state-1", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=state-1")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName))
}

func TestOIDC_Callback_MissingIDToken_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	stub.omitIDToken = true

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "state-1", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=state-1")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName))
}

func TestOIDC_Callback_MissingPKCEVerifier_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	engine := buildOIDCRouter(t, s, stub, true)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "state-1", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=state-1")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, stub.exchangedCodes)
}

// The nonce is what stops an ID token minted for one browser's flow being
// replayed into another: state proves the callback was not forged, the nonce
// proves the token belongs to this login.
func TestOIDC_Callback_NonceMismatch_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": testutil.UniqueUsername(t),
		"nonce":              "a-nonce-from-somebody-elses-flow",
	}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "test-state-value", "")
	resp, err := client.Get(fmt.Sprintf("%s/login/oidc/idp/callback?code=c&state=%s", ts.URL, "test-state-value"))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"an id token carrying another flow's nonce must be refused")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName))

	_, err = s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	assert.ErrorIs(t, err, store.ErrNotFound, "a refused login must not create an account")
}

func TestOIDC_Callback_MissingNonceCookie_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	stub.claims = map[string]any{
		"sub":                "00u-" + testutil.UniqueProviderID(t),
		"preferred_username": testutil.UniqueUsername(t),
	}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookiesWithNonce(t, ts, client, "test-state-value", "", "")
	resp, err := client.Get(fmt.Sprintf("%s/login/oidc/idp/callback?code=c&state=%s", ts.URL, "test-state-value"))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"a callback with no nonce to check against must be refused, not waved through")
}

// An id token with no nonce at all is the same failure as the wrong one: the
// check must not pass by comparing two empty strings.
func TestOIDC_Callback_IDTokenWithoutNonce_Rejected(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	stub.claims = map[string]any{
		"sub":                "00u-" + testutil.UniqueProviderID(t),
		"preferred_username": testutil.UniqueUsername(t),
		"nonce":              "",
	}

	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	plantOIDCFlowCookies(t, ts, client, "test-state-value", "")
	resp, err := client.Get(fmt.Sprintf("%s/login/oidc/idp/callback?code=c&state=%s", ts.URL, "test-state-value"))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestOIDC_CustomRedirectPath_CallbackMounted(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": testutil.UniqueUsername(t),
	}

	gin.SetMode(gin.TestMode)
	authHandler, err := auth.NewHandler(s, testutil.AuditRecorder(), testutil.SilentLogger(), auth.CookieConfig{Secure: false})
	require.NoError(t, err)
	ok := oidcauth.NewHandler(oidcauth.Config{
		Audit:        testutil.AuditRecorder(),
		Slug:         testOIDCSlug,
		Name:         "Test IdP",
		ClientID:     "test-cid",
		ClientSecret: "test-secret",
		IssuerURL:    stub.server.URL,
		RedirectURL:  "https://telescope.example.com/auth/callback/",
	}, s, testutil.SilentLogger(), auth.CookieConfig{Secure: false})
	require.NotNil(t, ok)

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	engine := web.NewRouter(testutil.SilentLogger(), "", nil, s, authHandler, nil, []*oidcauth.Handler{ok}, testutil.NewUIHandler(t),
		usershandler.NewHandler(usersSvc, s),
		rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil),
		testutil.NewConfigHandler(t), testutil.NewAPITokensHandler(t, s),
		testutil.NewConnectionsHandler(t, s), testutil.NewSourcesHandler(t, s),
		testutil.NewSavedViewsHandler(t, s), testutil.NewServicesHandler(t, s), nil, nil)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/oidc/idp")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	stateCookie := testutil.FindCookie(resp, testOIDCStateCookie)
	require.NotNil(t, stateCookie)
	assert.Equal(t, "/", stateCookie.Path, "custom callback path must widen the cookie scope")

	// This test starts the real flow, so the nonce is the server's own random
	// value. A provider echoes back the nonce it was given; the stub is told
	// what that was.
	nonceCookie := testutil.FindCookie(resp, testOIDCNonceCookie)
	require.NotNil(t, nonceCookie, "the start must plant a nonce for the callback to check")
	stub.claims["nonce"] = nonceCookie.Value

	resp, err = client.Get(fmt.Sprintf("%s/auth/callback/?code=c&state=%s", ts.URL, stateCookie.Value))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"))
	require.NotNil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"custom-path callback must issue a session cookie")

	created, err := s.GetUserByProvider(context.Background(), testOIDCProvider, sub)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })
}

func TestOIDC_LoginPage_RendersTheButton(t *testing.T) {
	s := requireStore(t)

	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	stub := newStubIdP(t)
	engine := buildOIDCRouter(t, s, stub, false)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	body := string(raw)
	assert.Contains(t, body, `action="/login/oidc/idp"`)
	assert.Contains(t, body, "Sign in with Test IdP")
	assert.NotContains(t, body, `action="/login/github"`,
		"github disabled in this router — its button must not render")
}

func TestOIDC_Callback_DefaultGroup_CreatesGroupAndAddsUser(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	username := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)
	stub.claims = map[string]any{
		"sub":                sub,
		"preferred_username": username,
		"email":              username + "@example.com",
		"name":               "Alice Idp",
	}

	engine := buildOIDCRouterWith(t, s, stub, oidcRouterOpts{pkce: true, defaultGroup: groupName})
	ts, client := testutil.NewServer(t, engine)

	verifier := "verifier-verifier-verifier-verifier-verifier"
	plantOIDCFlowCookies(t, ts, client, "test-state-value", verifier)
	resp, err := client.Get(fmt.Sprintf("%s/login/oidc/idp/callback?code=test-code&state=%s", ts.URL, "test-state-value"))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	ctx := context.Background()
	created, err := s.GetUserByProvider(ctx, testOIDCProvider, sub)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, created.ID) })

	group, err := s.GetGroupBySlug(ctx, groupName)
	require.NoError(t, err, "default_group must be created on first login")
	t.Cleanup(func() { _ = s.DeleteGroup(ctx, group.ID) })

	groupIDs, err := s.ListUserGroupIDs(ctx, created.ID)
	require.NoError(t, err)
	assert.Contains(t, groupIDs, group.ID)
}

func oidcCallback(t *testing.T, ts *httptest.Server, client *http.Client) int {
	t.Helper()
	plantOIDCFlowCookies(t, ts, client, "test-state-value", "")
	resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=test-state-value")
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestOIDC_RequiredClaims(t *testing.T) {
	l := newAuditLog(t)
	s := l.s
	ctx := context.Background()
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	username := testutil.UniqueUsername(t)
	engine := buildOIDCRouterWith(t, s, stub, oidcRouterOpts{requiredClaims: map[string][]string{
		"hd":     {"example.com", "example.org"},
		"groups": {"telescope-users"},
	}})
	ts, client := testutil.NewServer(t, engine)

	claims := func(hd any, groups any) {
		stub.claims = map[string]any{"sub": sub, "preferred_username": username}
		if hd != nil {
			stub.claims["hd"] = hd
		}
		if groups != nil {
			stub.claims["groups"] = groups
		}
	}

	for name, set := range map[string]func(){
		"another value":            func() { claims("evil.com", []string{"telescope-users"}) },
		"the claim is absent":      func() { claims(nil, []string{"telescope-users"}) },
		"only one claim of two":    func() { claims("example.com", []string{"dev"}) },
		"the list claim is absent": func() { claims("example.com", nil) },
	} {
		set()
		assert.Equal(t, http.StatusForbidden, oidcCallback(t, ts, client), name)
		_, err := s.GetUserByProvider(ctx, testOIDCProvider, sub)
		require.ErrorIs(t, err, store.ErrNotFound, "%s: a refused sign-in creates no user", name)
	}

	claims("example.org", []string{"dev", "telescope-users"})
	require.Equal(t, http.StatusSeeOther, oidcCallback(t, ts, client))
	u, err := s.GetUserByProvider(ctx, testOIDCProvider, sub)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, u.ID) })

	claims("example.org", []string{"dev"})
	require.Equal(t, http.StatusForbidden, oidcCallback(t, ts, client),
		"a user who lost the claim is refused at the next sign-in")
	rows := l.of(t, u)
	require.NotEmpty(t, rows)
	last := rows[len(rows)-1]
	assert.Equal(t, "user.login.failed", string(last.Action))
	assert.Equal(t, "required_claims", *last.Reason)
	assert.Equal(t, testOIDCProvider, detail(t, last, "provider"))
}

func TestOIDC_GroupMapping(t *testing.T) {
	l := newAuditLog(t)
	s := l.s
	ctx := context.Background()
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	username := testutil.UniqueUsername(t)

	group := func() store.Group {
		slug := testutil.UniqueGroupName(t)
		g, err := s.CreateGroup(ctx, slug, slug)
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.DeleteGroup(ctx, g.ID) })
		return g
	}
	admins, ops, byHand := group(), group(), group()
	missing := testutil.UniqueGroupName(t)

	engine := buildOIDCRouterWith(t, s, stub, oidcRouterOpts{
		groupsClaim: "groups",
		groupMapping: map[string]string{
			"idp-admins": admins.Slug, "idp-ops": ops.Slug, "idp-sre": ops.Slug, "idp-ghost": missing,
		},
	})
	ts, client := testutil.NewServer(t, engine)

	signIn := func(groups any) {
		t.Helper()
		stub.claims = map[string]any{"sub": sub, "preferred_username": username}
		if groups != nil {
			stub.claims["groups"] = groups
		}
		require.Equal(t, http.StatusSeeOther, oidcCallback(t, ts, client))
	}
	var u store.User
	memberOf := func() []int64 {
		t.Helper()
		ids, err := s.ListUserGroupIDs(ctx, u.ID)
		require.NoError(t, err)
		return ids
	}

	signIn([]string{"idp-admins", "idp-sre", "idp-ghost", byHand.Slug, "unknown"})
	u, err := s.GetUserByProvider(ctx, testOIDCProvider, sub)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, u.ID) })
	assert.ElementsMatch(t, []int64{admins.ID, ops.ID}, memberOf(),
		"only a name of the mapping gives a group, and a slug in the claim gives nothing")
	_, err = s.GetGroupBySlug(ctx, missing)
	require.ErrorIs(t, err, store.ErrNotFound, "a group of the mapping is never created")

	require.NoError(t, s.AddUsersToGroup(ctx, byHand.ID, []int64{u.ID}))

	signIn([]string{"idp-ops"})
	assert.ElementsMatch(t, []int64{ops.ID, byHand.ID}, memberOf(),
		"the mapped group that left the claim is removed, a group given by hand stays")

	signIn([]string{"idp-ops"})
	assert.ElementsMatch(t, []int64{ops.ID, byHand.ID}, memberOf())

	signIn(nil)
	assert.ElementsMatch(t, []int64{byHand.ID}, memberOf(), "no claim is an empty list of groups")

	signIn("idp-admins")
	assert.ElementsMatch(t, []int64{admins.ID, byHand.ID}, memberOf(), "one group as text")

	rows := l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetGroup, ID: admins.ID}})
	require.Equal(t, []string{"group.member.add", "group.member.remove", "group.member.add"}, actions(rows))
	for _, row := range rows {
		assert.Equal(t, audit.ActorSystem, row.ActorKind)
		assert.Equal(t, "groups of "+testOIDCProvider, *row.Reason)
	}
}

func TestOIDC_RetiredMappingTakesItsGroupsAway(t *testing.T) {
	l := newAuditLog(t)
	s := l.s
	ctx := context.Background()
	stub := newStubIdP(t)
	sub := "00u-" + testutil.UniqueProviderID(t)
	username := testutil.UniqueUsername(t)

	group := func() store.Group {
		slug := testutil.UniqueGroupName(t)
		g, err := s.CreateGroup(ctx, slug, slug)
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.DeleteGroup(ctx, g.ID) })
		return g
	}
	admins, ops, sre, byHand := group(), group(), group(), group()
	everyClaim := []string{"idp-admins", "idp-ops", "idp-hand"}

	var u store.User
	signIn := func(opts oidcRouterOpts) {
		t.Helper()
		ts, client := testutil.NewServer(t, buildOIDCRouterWith(t, s, stub, opts))
		stub.claims = map[string]any{"sub": sub, "preferred_username": username, "groups": everyClaim}
		require.Equal(t, http.StatusSeeOther, oidcCallback(t, ts, client))
		if u.ID == 0 {
			var err error
			u, err = s.GetUserByProvider(ctx, testOIDCProvider, sub)
			require.NoError(t, err)
			t.Cleanup(func() { _ = s.DeleteUser(ctx, u.ID) })
			require.NoError(t, s.AddUsersToGroup(ctx, byHand.ID, []int64{u.ID}))
		}
	}
	memberOf := func() []int64 {
		t.Helper()
		ids, err := s.ListUserGroupIDs(ctx, u.ID)
		require.NoError(t, err)
		return ids
	}

	signIn(oidcRouterOpts{groupsClaim: "groups", groupMapping: map[string]string{
		"idp-admins": admins.Slug, "idp-ops": ops.Slug,
	}})
	require.ElementsMatch(t, []int64{admins.ID, ops.ID, byHand.ID}, memberOf())

	signIn(oidcRouterOpts{groupsClaim: "groups", groupMapping: map[string]string{
		"idp-ops": ops.Slug, "idp-hand": byHand.Slug,
	}})
	assert.ElementsMatch(t, []int64{ops.ID, byHand.ID}, memberOf(),
		"a removed mapping takes its group away although the claim still carries the name")

	signIn(oidcRouterOpts{groupsClaim: "groups", groupMapping: map[string]string{
		"idp-ops": sre.Slug,
	}})
	assert.ElementsMatch(t, []int64{sre.ID, byHand.ID}, memberOf(),
		"a mapping moved to another group takes the old group away, and a group given by hand stays after its mapping is removed")

	signIn(oidcRouterOpts{})
	assert.ElementsMatch(t, []int64{byHand.ID}, memberOf(),
		"no group_mapping at all takes away every group this provider gave")

	rows := l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetGroup, ID: admins.ID}})
	require.Equal(t, []string{"group.member.add", "group.member.remove"}, actions(rows))
	assert.Equal(t, "groups of "+testOIDCProvider, *rows[1].Reason)
}

func TestOIDC_ErrorIsAPage(t *testing.T) {
	s := requireStore(t)
	stub := newStubIdP(t)
	stub.claims = map[string]any{"sub": "00u-" + testutil.UniqueProviderID(t), "preferred_username": testutil.UniqueUsername(t)}

	for name, force := range map[string]bool{"the user picks": false, "the provider is forced": true} {
		t.Run(name, func(t *testing.T) {
			engine := buildOIDCRouterWith(t, s, stub, oidcRouterOpts{
				force:          force,
				requiredClaims: map[string][]string{"tenant_marker": {"only-this-tenant.example"}},
			})
			ts, client := testutil.NewServer(t, engine)

			plantOIDCFlowCookies(t, ts, client, "test-state-value", "")
			resp, err := client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=test-state-value")
			require.NoError(t, err)
			defer resp.Body.Close()
			raw, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			body := string(raw)

			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
			assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
			assert.Contains(t, body, "This account is not allowed to sign in to Telescope.")
			assert.Contains(t, body, "Show details")
			assert.Contains(t, body, "code: required_claims_not_met")
			assert.Contains(t, body, "provider: oidc:idp")
			assert.Contains(t, body, "status: 403")
			assert.Regexp(t, `time: \d{4}-\d\d-\d\dT[\d:]+Z`, body)
			assert.NotContains(t, body, "tenant_marker", "the details name no claim of the token")
			assert.NotContains(t, body, "only-this-tenant.example", "and no value of one")
			assert.Contains(t, body, `action="/login/oidc/idp"`, "the page offers the sign-in again")
			assert.NotContains(t, body, `getElementById("oidc_submit_idp").click()`,
				"an error page never sends the browser back to the provider by itself")

			resp, err = client.Get(ts.URL + "/login/oidc/idp/callback?code=c&state=another")
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusForbidden, resp.StatusCode, "a state that does not match")
			assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
			raw, err = io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Contains(t, string(raw), "code: state_cookie_missing", "the first callback used the cookies up")
		})
	}
}

func TestOIDC_LoginPage_IconAndButtonText(t *testing.T) {
	s := requireStore(t)
	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	stub := newStubIdP(t)
	custom := "data:image/png;base64,aWNvbg=="

	page := func(opts oidcRouterOpts) string {
		t.Helper()
		ts, client := testutil.NewServer(t, buildOIDCRouterWith(t, s, stub, opts))
		resp, err := client.Get(ts.URL + "/login")
		require.NoError(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(raw)
	}

	plain := page(oidcRouterOpts{})
	assert.Contains(t, plain, `src="/auth/assets/providers/default.svg"`, "no icon, a neutral one")
	assert.Contains(t, plain, "Sign in with Test IdP")
	assert.NotContains(t, plain, "Show details", "no error, no details")

	named := page(oidcRouterOpts{icon: "okta", buttonText: "Company SSO <b>"})
	assert.Contains(t, named, `src="/auth/assets/providers/okta.svg"`)
	assert.Contains(t, named, "Company SSO &lt;b&gt;", "the text is escaped")
	assert.NotContains(t, named, "Sign in with Test IdP")

	own := page(oidcRouterOpts{icon: custom})
	assert.Contains(t, own, `src="`+custom+`"`, "an image of the config goes into the page as it is")

	under := page(oidcRouterOpts{basePath: "/telescope", icon: "keycloak"})
	assert.Contains(t, under, `src="/telescope/auth/assets/providers/keycloak.svg"`)

	bad := page(oidcRouterOpts{icon: "javascript:alert(1)"})
	assert.Contains(t, bad, `src="/auth/assets/providers/default.svg"`, "a value that is not an icon never reaches the page")
	assert.NotContains(t, bad, "javascript:")
}
