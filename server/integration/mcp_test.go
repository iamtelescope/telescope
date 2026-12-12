package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	oauthhandler "github.com/iamtelescope/telescope/internal/web/handlers/oauth"
)

const mcpDiscover = `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`

type mcpFixture struct {
	*oauthFixture
	srv      *httptest.Server
	settings settingsdomain.Service
	admin    model.Principal
}

func mcpAuthenticate(check func(context.Context, string) (context.Context, error)) mcpapi.Authenticate {
	return func(ctx context.Context, token string) (context.Context, error) {
		authed, err := check(ctx, token)
		if errors.Is(err, auth.ErrInvalidToken) {
			return ctx, fmt.Errorf("%w: %s", mcpapi.ErrInvalidToken, err.Error())
		}
		return authed, err
	}
}

func newMCPFixture(t *testing.T, change func(*mcpapi.Options)) *mcpFixture {
	t.Helper()
	return newMCPFixtureWith(t, func(_ *oauthFixture, o *mcpapi.Options) {
		if change != nil {
			change(o)
		}
	})
}

func newMCPFixtureWith(t *testing.T, change func(*oauthFixture, *mcpapi.Options)) *mcpFixture {
	t.Helper()
	f := newOAuthFixture(t)
	resetSystem(t, f.s)
	logger := testutil.SilentLogger()
	settings := settingsdomain.NewService(f.s, testutil.AuditRecorder())
	opts := mcpapi.Options{
		Enabled: true,
		AuthenticateKey: mcpAuthenticate(func(ctx context.Context, token string) (context.Context, error) {
			return auth.AuthenticateAPIToken(ctx, f.s, logger, token)
		}),
		AuthenticateOAuth: mcpAuthenticate(func(ctx context.Context, token string) (context.Context, error) {
			return auth.AuthenticateOAuthToken(ctx, f.s, logger, token, oauthResource)
		}),
		ResourceMetadataURL: oauthIssuer + oauthhandler.ProtectedResourceMetadataPath,
		Access:              settings,
		Limiter:             guardrails.NewService(f.s, testutil.AuditRecorder()),
		Version:             "test",
		Logger:              logger,
	}
	change(f, &opts)
	engine := testutil.NewRouterWithRoutes(t, f.s, mcpapi.NewHandler(opts))
	srv, _ := testutil.NewServer(t, engine)
	adminRow := testutil.CreateAdminUser(t, f.s, testutil.UniqueUsername(t), oauthPassword)
	return &mcpFixture{
		oauthFixture: f,
		srv:          srv,
		settings:     settings,
		admin:        model.Principal{ID: adminRow.ID, Username: adminRow.Username, Kind: store.UserKindUser},
	}
}

func (f *mcpFixture) key(t *testing.T) string {
	t.Helper()
	key := uniqueToken(t, "k")
	testutil.CreateAPITokenForUser(t, f.s, f.user.ID, "robot", key)
	return key
}

func (f *mcpFixture) request(t *testing.T, method, token string, change func(*http.Request)) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+mcpapi.Path, strings.NewReader(mcpDiscover))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpapi.ProtocolVersion)
	req.Header.Set("Mcp-Method", "server/discover")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if change != nil {
		change(req)
	}
	return req
}

func (f *mcpFixture) post(t *testing.T, token string, change func(*http.Request)) (*http.Response, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(f.request(t, http.MethodPost, token, change))
	require.NoError(t, err)
	return resp, string(readAndClose(t, resp))
}

type mcpBearer struct{ token string }

func (b mcpBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (f *mcpFixture) session(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "integration", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             f.srv.URL + mcpapi.Path,
		HTTPClient:           &http.Client{Transport: mcpBearer{token}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func (f *mcpFixture) setAccess(t *testing.T, access settingsdomain.MCPAccess) {
	t.Helper()
	_, fieldErrs, err := f.settings.Update(context.Background(), f.admin, settingsdomain.Settings{MCPAccess: access}, nil)
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
}

func TestMCP_AKeyAndAnOAuthTokenBothConnect(t *testing.T) {
	f := newMCPFixture(t, nil)
	tokens := f.connect(t, nil)
	for name, token := range map[string]string{"key": f.key(t), "oauth": tokens.AccessToken} {
		t.Run(name, func(t *testing.T) {
			session := f.session(t, token)
			init := session.InitializeResult()
			assert.Equal(t, mcpapi.ProtocolVersion, init.ProtocolVersion)
			assert.Equal(t, "telescope", init.ServerInfo.Name)
			assert.NotEmpty(t, init.Instructions)

			tools, err := session.ListTools(context.Background(), nil)
			require.NoError(t, err)
			assert.Empty(t, tools.Tools)
		})
	}
}

func TestMCP_TheRouteNeedsNoSessionAndNoCSRFToken(t *testing.T) {
	f := newMCPFixture(t, nil)
	resp, body := f.post(t, f.key(t), nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Contains(t, body, `"supportedVersions":["2026-07-28"]`)
	for _, c := range resp.Cookies() {
		t.Errorf("the MCP endpoint set the cookie %s", c.Name)
	}
}

func TestMCP_ASessionIsNotAToken(t *testing.T) {
	f := newMCPFixture(t, nil)
	client := newCookieClient(t)
	loginAsUser(t, f.srv, client, f.username, oauthPassword)
	csrf := testutil.EnsureCSRFToken(t, f.srv, client)

	resp, err := client.Do(f.request(t, http.MethodPost, "", func(r *http.Request) {
		r.Header.Set("X-CSRFToken", csrf)
	}))
	require.NoError(t, err)
	body := string(readAndClose(t, resp))
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode, body)
	assert.Equal(t, `Bearer resource_metadata="`+oauthIssuer+`/.well-known/oauth-protected-resource"`, resp.Header.Get("WWW-Authenticate"))
}

func TestMCP_TokensThatAreNotAccepted(t *testing.T) {
	const invalid = `Bearer error="invalid_token", resource_metadata="` + oauthIssuer + `/.well-known/oauth-protected-resource"`
	cases := map[string]func(t *testing.T, f *mcpFixture) string{
		"an unknown key": func(t *testing.T, f *mcpFixture) string { return uniqueToken(t, "k") },
		"an expired access token": func(t *testing.T, f *mcpFixture) string {
			tokens := f.connect(t, nil)
			exec(t, f.s, `UPDATE api_tokens SET access_expires_at = now() - interval '1 second' WHERE user_id = $1`, f.user.ID)
			return tokens.AccessToken
		},
		"a revoked connection": func(t *testing.T, f *mcpFixture) string {
			tokens := f.connect(t, nil)
			require.NoError(t, f.svc.Revoke(context.Background(), tokens.RefreshToken))
			return tokens.AccessToken
		},
		"a refresh token": func(t *testing.T, f *mcpFixture) string { return f.connect(t, nil).RefreshToken },
		"a token of a disabled owner": func(t *testing.T, f *mcpFixture) string {
			tokens := f.connect(t, nil)
			exec(t, f.s, `UPDATE users SET is_active = false WHERE id = $1`, f.user.ID)
			return tokens.AccessToken
		},
		"a key of a disabled owner": func(t *testing.T, f *mcpFixture) string {
			key := f.key(t)
			exec(t, f.s, `UPDATE users SET is_active = false WHERE id = $1`, f.user.ID)
			return key
		},
		"a token for another resource": func(t *testing.T, f *mcpFixture) string {
			tokens := f.connect(t, nil)
			exec(t, f.s, `UPDATE api_tokens SET resource = 'https://other.test/mcp' WHERE user_id = $1`, f.user.ID)
			return tokens.AccessToken
		},
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t, nil)
			resp, body := f.post(t, token(t, f), nil)
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode, body)
			assert.Equal(t, invalid, resp.Header.Get("WWW-Authenticate"))
			assert.Equal(t, "authentication required\n", body, "the answer does not say why")
		})
	}
}

func TestMCP_AnOAuthTokenIsBoundToTheAddressOfThisServer(t *testing.T) {
	f := newMCPFixture(t, func(o *mcpapi.Options) {
		logger := testutil.SilentLogger()
		s := requireStore(t)
		o.AuthenticateOAuth = mcpAuthenticate(func(ctx context.Context, token string) (context.Context, error) {
			return auth.AuthenticateOAuthToken(ctx, s, logger, token, "https://another.test/mcp")
		})
	})
	resp, _ := f.post(t, f.connect(t, nil).AccessToken, nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	resp, body := f.post(t, f.key(t), nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
}

func TestMCP_TheSystemSettingDecidesWhoMayUseIt(t *testing.T) {
	f := newMCPFixture(t, nil)
	plain := f.connect(t, nil).AccessToken
	adminKey := uniqueToken(t, "k")
	testutil.CreateAPITokenForUser(t, f.s, f.admin.ID, "admin", adminKey)

	status := func(token string) int {
		resp, _ := f.post(t, token, nil)
		return resp.StatusCode
	}
	assert.Equal(t, http.StatusOK, status(plain))
	assert.Equal(t, http.StatusOK, status(adminKey))

	f.setAccess(t, settingsdomain.MCPAccessPermission)
	assert.Equal(t, http.StatusForbidden, status(plain), "a user without use_mcp")
	assert.Equal(t, http.StatusOK, status(adminKey), "an admin holds use_mcp")

	f.setAccess(t, settingsdomain.MCPAccessOff)
	resp, body := f.post(t, adminKey, nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, "MCP is not available to this account\n", body)
	assert.Empty(t, resp.Header.Get("WWW-Authenticate"), "a new sign-in would not help")

	resp, _ = f.post(t, "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "without a token the setting is not shown")
}

func TestMCP_TheSystemLimitOfMCPCalls(t *testing.T) {
	f := newMCPFixture(t, nil)
	key := f.key(t)
	systemOverride(t, f.s, f.user.ID, mcpPerHour(2))

	for i := 0; i < 2; i++ {
		resp, body := f.post(t, key, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, body)
	}
	resp, body := f.post(t, key, nil)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.NotEmpty(t, resp.Header.Get("Retry-After"))
	assert.Contains(t, body, "MCP rate limit reached")

	resp, _ = f.post(t, uniqueToken(t, "k"), nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Nil(t, systemCall(t, f.s, store.SystemOperationAPI, f.user.ID), "MCP calls do not spend the API allowance")
}

func TestMCP_OnlyPOSTAndOnlyTheOneRevision(t *testing.T) {
	f := newMCPFixture(t, nil)
	key := f.key(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut, http.MethodOptions} {
		resp, err := http.DefaultClient.Do(f.request(t, method, key, nil))
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, method)
		assert.Empty(t, resp.Header.Get("Location"), method)
	}

	resp, body := f.post(t, key, func(r *http.Request) { r.Header.Set("MCP-Protocol-Version", "2025-11-25") })
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, body, `"supported":["2026-07-28"]`)

	resp, _ = f.post(t, key, func(r *http.Request) { r.Header.Del("MCP-Protocol-Version") })
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestMCP_ABrowserOriginIsRefusedUnlessListed(t *testing.T) {
	f := newMCPFixture(t, nil)
	key := f.key(t)
	resp, body := f.post(t, key, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, "origin not allowed\n", body)
	resp, _ = f.post(t, key, func(r *http.Request) { r.Header.Set("Origin", f.srv.URL) })
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "the server's own origin is a browser too")

	listed := newMCPFixture(t, func(o *mcpapi.Options) { o.AllowedOrigins = []string{"https://inspector.example"} })
	resp, body = listed.post(t, listed.key(t), func(r *http.Request) { r.Header.Set("Origin", "https://inspector.example") })
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
}

func TestMCP_OtherSpellingsOfThePathAreNotTheEndpoint(t *testing.T) {
	f := newMCPFixture(t, nil)
	key := f.key(t)
	for _, path := range []string{"/mcp/", "/MCP", "/mcp/x", "//mcp", "/mcp%2f"} {
		req := f.request(t, http.MethodPost, key, nil)
		req.URL.Path, req.URL.RawPath = "", ""
		req.URL.Opaque = "//" + req.URL.Host + path
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		require.NoError(t, err)
		body := string(readAndClose(t, resp))
		assert.NotEqual(t, http.StatusOK, resp.StatusCode, "%s: %s", path, body)
		assert.NotContains(t, body, "supportedVersions", path)
	}
}

func TestMCP_OffInTheConfigMeansNoEndpoint(t *testing.T) {
	f := newMCPFixture(t, func(o *mcpapi.Options) { o.Enabled = false })
	for _, token := range []string{"", f.key(t), f.connect(t, nil).AccessToken} {
		resp, body := f.post(t, token, nil)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		assert.Equal(t, "not found\n", body)
		assert.Empty(t, resp.Header.Get("WWW-Authenticate"))
	}
}

func TestMCP_ABodyOverTheLimitIsRefused(t *testing.T) {
	f := newMCPFixture(t, nil)
	big := `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"pad":"` + strings.Repeat("a", mcpapi.MaxBodyBytes) + `"}}`
	resp, _ := f.post(t, f.key(t), func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(big))
		r.ContentLength = int64(len(big))
	})
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
}
