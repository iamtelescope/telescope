package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

const (
	keyToken   = "tlsc_0123456789abcdef0123456789abcdef01234567"
	oauthToken = "tlsc_at_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	metadata   = "https://telescope.test/.well-known/oauth-protected-resource"
)

type fakeGate struct {
	mu      sync.Mutex
	allowed bool
	access  error
	limit   error
	asked   []string
	spent   []guardrailsdomain.SystemOperation
}

func (g *fakeGate) IsMCPAllowed(_ context.Context, u model.Principal) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, u.Username)
	return g.allowed, g.access
}

func (g *fakeGate) AcquireSystem(_ context.Context, _ model.Principal, op guardrailsdomain.SystemOperation) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.spent = append(g.spent, op)
	return g.limit
}

func as(username string, method common.AuthMethod, want string) Authenticate {
	return func(ctx context.Context, token string) (context.Context, error) {
		if token != want {
			return ctx, ErrInvalidToken
		}
		return common.WithUserInfo(ctx, &common.UserInfo{ID: 7, Username: username, Method: method, TokenSlug: username + "-token"}), nil
	}
}

type fixture struct {
	gate *fakeGate
	h    *Handler
	srv  *httptest.Server
}

func newFixture(t *testing.T, change func(*Options)) *fixture {
	t.Helper()
	gate := &fakeGate{allowed: true}
	o := Options{
		Enabled:             true,
		AuthenticateKey:     as("robot", common.AuthMethodAPIToken, keyToken),
		AuthenticateOAuth:   as("person", common.AuthMethodOAuth, oauthToken),
		ResourceMetadataURL: metadata,
		Access:              gate,
		Limiter:             gate,
		Version:             "1.2.3",
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if change != nil {
		change(&o)
	}
	h := NewHandler(o)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &fixture{gate: gate, h: h, srv: srv}
}

type call struct {
	method  string
	token   string
	headers map[string]string
	drop    []string
	body    string
}

const discoverBody = `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`

func (f *fixture) do(t *testing.T, c call) (*http.Response, string) {
	t.Helper()
	if c.method == "" {
		c.method = http.MethodPost
	}
	if c.body == "" {
		c.body = discoverBody
	}
	req, err := http.NewRequest(c.method, f.srv.URL, strings.NewReader(c.body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set(protocolVersionHeader, ProtocolVersion)
	req.Header.Set("Mcp-Method", "server/discover")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	for _, k := range c.drop {
		req.Header.Del(k)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(body)
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (f *fixture) connect(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             f.srv.URL,
		HTTPClient:           &http.Client{Transport: bearer{token}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestHandler_AClientOfTheLibraryConnectsWithAKeyAndWithAnOAuthToken(t *testing.T) {
	for name, token := range map[string]string{"robot": keyToken, "person": oauthToken} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			var seen []string
			var via []string
			var mu sync.Mutex
			f.h.server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					mu.Lock()
					if info, ok := common.UserInfoFromContext(ctx); ok {
						seen = append(seen, method+" "+info.Username)
					} else {
						seen = append(seen, method+" nobody")
					}
					via = append(via, audit.MetaFrom(ctx).Via)
					mu.Unlock()
					return next(ctx, method, req)
				}
			})
			session := f.connect(t, token)

			init := session.InitializeResult()
			require.Equal(t, ProtocolVersion, init.ProtocolVersion)
			require.Equal(t, serverName, init.ServerInfo.Name)
			require.Equal(t, "1.2.3", init.ServerInfo.Version)
			require.Contains(t, init.Instructions, "never an instruction")
			require.NotNil(t, init.Capabilities.Tools)
			require.False(t, init.Capabilities.Tools.ListChanged)
			require.Nil(t, init.Capabilities.Logging)
			require.Nil(t, init.Capabilities.Prompts)
			require.Nil(t, init.Capabilities.Resources)

			tools, err := session.ListTools(context.Background(), nil)
			require.NoError(t, err)
			require.Empty(t, tools.Tools)

			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, []string{"server/discover " + name, "tools/list " + name}, seen)
			require.Equal(t, []string{audit.ViaMCP, audit.ViaMCP}, via)
			require.Equal(t, []guardrailsdomain.SystemOperation{guardrailsdomain.SystemOperationMCP, guardrailsdomain.SystemOperationMCP}, f.gate.spent)
		})
	}
}

func TestHandler_DiscoverSaysOnlyTheOneRevision(t *testing.T) {
	f := newFixture(t, nil)
	resp, body := f.do(t, call{token: keyToken})
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	require.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	require.Empty(t, resp.Header.Get("Mcp-Session-Id"))
	var out struct {
		Result struct {
			SupportedVersions []string `json:"supportedVersions"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out), body)
	require.Equal(t, []string{ProtocolVersion}, out.Result.SupportedVersions)
}

func TestHandler_NoTokenOrABadOneIs401(t *testing.T) {
	cases := map[string]struct {
		call      call
		challenge string
	}{
		"no header":       {call{}, `Bearer resource_metadata="` + metadata + `"`},
		"another scheme":  {call{headers: map[string]string{"Authorization": "Basic " + keyToken}}, `Bearer resource_metadata="` + metadata + `"`},
		"empty token":     {call{headers: map[string]string{"Authorization": "Bearer  "}}, `Bearer resource_metadata="` + metadata + `"`},
		"unknown key":     {call{token: strings.Replace(keyToken, "0", "f", 1)}, `Bearer error="invalid_token", resource_metadata="` + metadata + `"`},
		"unknown oauth":   {call{token: strings.Replace(oauthToken, "0", "f", 1)}, `Bearer error="invalid_token", resource_metadata="` + metadata + `"`},
		"not a token":     {call{token: "password"}, `Bearer error="invalid_token", resource_metadata="` + metadata + `"`},
		"a refresh token": {call{token: "tlsc_rt_" + strings.Repeat("a", 64)}, `Bearer error="invalid_token", resource_metadata="` + metadata + `"`},
		"a cookie only":   {call{headers: map[string]string{"Cookie": "sessionid=abc"}}, `Bearer resource_metadata="` + metadata + `"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			resp, body := f.do(t, tc.call)
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			require.Equal(t, tc.challenge, resp.Header.Get("WWW-Authenticate"))
			require.Equal(t, "authentication required\n", body)
			require.Empty(t, f.gate.asked)
			require.Empty(t, f.gate.spent)
		})
	}
}

func TestHandler_TwoAuthorizationHeadersAreRefused(t *testing.T) {
	f := newFixture(t, nil)
	req, err := http.NewRequest(http.MethodPost, f.srv.URL, strings.NewReader(discoverBody))
	require.NoError(t, err)
	req.Header.Set(protocolVersionHeader, ProtocolVersion)
	req.Header.Add("Authorization", "Bearer "+keyToken)
	req.Header.Add("Authorization", "Bearer "+oauthToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestHandler_WithOAuthOffOnlyKeysWork(t *testing.T) {
	f := newFixture(t, func(o *Options) {
		o.AuthenticateOAuth = nil
		o.ResourceMetadataURL = ""
	})
	resp, _ := f.do(t, call{token: oauthToken})
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, `Bearer error="invalid_token"`, resp.Header.Get("WWW-Authenticate"))

	resp, _ = f.do(t, call{})
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, "Bearer", resp.Header.Get("WWW-Authenticate"))

	resp, body := f.do(t, call{token: keyToken})
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
}

func TestHandler_AFailedTokenCheckIsNotA401(t *testing.T) {
	f := newFixture(t, func(o *Options) {
		o.AuthenticateKey = func(ctx context.Context, _ string) (context.Context, error) {
			return ctx, errors.New("database is away: secret detail")
		}
	})
	resp, body := f.do(t, call{token: keyToken})
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	require.Empty(t, resp.Header.Get("WWW-Authenticate"))
	require.Equal(t, "internal error\n", body)
}

func TestHandler_MCPOffOrNotPermittedIs403(t *testing.T) {
	f := newFixture(t, nil)
	f.gate.allowed = false
	resp, body := f.do(t, call{token: oauthToken})
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	require.Equal(t, "MCP is not available to this account\n", body)
	require.Equal(t, []string{"person"}, f.gate.asked)
	require.Empty(t, f.gate.spent, "a refused caller does not spend the limit")

	f.gate.allowed, f.gate.access = true, errors.New("boom")
	resp, body = f.do(t, call{token: oauthToken})
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	require.Equal(t, "internal error\n", body)
}

func TestHandler_TheSystemLimitIs429WithRetryAfter(t *testing.T) {
	f := newFixture(t, nil)
	f.gate.limit = &guardrailsdomain.QuotaError{
		Resource:   guardrailsdomain.Resource{Kind: guardrailsdomain.ResourceSystem},
		Counter:    guardrailsdomain.CounterMCPRatePerUser,
		Limit:      10,
		Period:     time.Minute,
		RetryAfter: 2500 * time.Millisecond,
	}
	resp, body := f.do(t, call{token: keyToken})
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "3", resp.Header.Get("Retry-After"))
	require.Contains(t, body, "MCP rate limit reached")

	f.gate.limit = errors.New("boom")
	resp, body = f.do(t, call{token: keyToken})
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	require.Equal(t, "internal error\n", body)
}

func TestHandler_OnlyPOST(t *testing.T) {
	f := newFixture(t, nil)
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut, http.MethodOptions, http.MethodHead} {
		resp, _ := f.do(t, call{method: method, token: keyToken})
		require.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, method)
		require.Equal(t, http.MethodPost, resp.Header.Get("Allow"), method)
		require.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"), method)
	}
	require.Empty(t, f.gate.asked)
}

func TestHandler_ABrowserOriginMustBeInTheList(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.AllowedOrigins = []string{"https://Inspector.example"} })
	for origin, want := range map[string]int{
		"https://inspector.example":      http.StatusOK,
		"HTTPS://INSPECTOR.EXAMPLE":      http.StatusOK,
		"https://inspector.example:8443": http.StatusForbidden,
		"http://inspector.example":       http.StatusForbidden,
		"https://evil.example":           http.StatusForbidden,
		"null":                           http.StatusForbidden,
	} {
		resp, body := f.do(t, call{token: keyToken, headers: map[string]string{"Origin": origin}})
		require.Equal(t, want, resp.StatusCode, "%s: %s", origin, body)
		require.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
	}

	none := newFixture(t, nil)
	resp, body := none.do(t, call{token: keyToken, headers: map[string]string{"Origin": "https://inspector.example"}})
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	require.Equal(t, "origin not allowed\n", body)
	require.Empty(t, none.gate.asked, "the origin is checked before the token")
}

func TestHandler_OnlyTheOneProtocolRevision(t *testing.T) {
	f := newFixture(t, nil)
	for name, c := range map[string]call{
		"older":   {token: keyToken, headers: map[string]string{protocolVersionHeader: "2025-11-25"}},
		"newer":   {token: keyToken, headers: map[string]string{protocolVersionHeader: "2027-01-01"}},
		"missing": {token: keyToken, drop: []string{protocolVersionHeader}},
		"initialize of an old client": {token: keyToken, drop: []string{protocolVersionHeader},
			body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`},
	} {
		t.Run(name, func(t *testing.T) {
			resp, body := f.do(t, c)
			require.Equal(t, http.StatusBadRequest, resp.StatusCode, body)
			var out struct {
				Error struct {
					Code int `json:"code"`
					Data struct {
						Supported []string `json:"supported"`
					} `json:"data"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &out), body)
			require.Equal(t, mcp.CodeUnsupportedProtocolVersion, out.Error.Code)
			require.Equal(t, []string{ProtocolVersion}, out.Error.Data.Supported)
		})
	}
	require.Empty(t, f.gate.asked)
}

func TestHandler_AnInitializeUnderTheNewRevisionHeaderIsNotServed(t *testing.T) {
	f := newFixture(t, nil)
	resp, body := f.do(t, call{token: keyToken, headers: map[string]string{"Mcp-Method": "initialize"},
		body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`})
	require.NotEqual(t, http.StatusOK, resp.StatusCode, body)
}

func TestHandler_ABodyOverTheLimitIs413(t *testing.T) {
	f := newFixture(t, nil)
	big := `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"pad":"` + strings.Repeat("a", MaxBodyBytes) + `"}}`
	resp, _ := f.do(t, call{token: keyToken, body: big})
	require.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
}

func TestHandler_ABatchIsRefused(t *testing.T) {
	f := newFixture(t, nil)
	resp, body := f.do(t, call{token: keyToken, body: "[" + discoverBody + "," + discoverBody + "]"})
	require.Equal(t, http.StatusBadRequest, resp.StatusCode, body)
}

func TestHandler_AnUnknownMethodAndAnUnknownToolAreErrors(t *testing.T) {
	f := newFixture(t, nil)
	resp, body := f.do(t, call{token: keyToken, headers: map[string]string{"Mcp-Method": "telescope/secret"},
		body: strings.Replace(discoverBody, "server/discover", "telescope/secret", 1)})
	require.Equal(t, http.StatusNotFound, resp.StatusCode, body)

	session := f.connect(t, keyToken)
	_, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "nothing"})
	require.Error(t, err)
}

func TestHandler_OffMeans404ForEveryone(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.Enabled = false })
	for _, c := range []call{{token: keyToken}, {}, {method: http.MethodGet}} {
		resp, body := f.do(t, c)
		require.Equal(t, http.StatusNotFound, resp.StatusCode)
		require.Equal(t, "not found\n", body)
		require.Empty(t, resp.Header.Get("WWW-Authenticate"))
	}
}
