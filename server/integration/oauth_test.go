package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web"
	oauthhandler "github.com/iamtelescope/telescope/internal/web/handlers/oauth"
)

const (
	oauthIssuer   = testutil.OAuthIssuer
	oauthResource = testutil.OAuthMCPResource
	oauthRedirect = "http://127.0.0.1:53124/callback"
	oauthGRPCURL  = "https://grpc.telescope.test:9900"
	oauthVerifier = "a-verifier-that-is-long-enough-for-pkce-0123456789"
	oauthPassword = "p@ssword12"
)

var oauthLimiterKey = []byte("oauth-test-limiter-key")

type oauthFixture struct {
	s        store.Store
	svc      oauthdomain.Service
	user     store.User
	username string
	caller   model.Principal
}

func newOAuthFixture(t *testing.T) *oauthFixture {
	t.Helper()
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, username, oauthPassword)
	exec(t, s, `DELETE FROM login_attempts WHERE key LIKE 'oauth_%'`)
	return &oauthFixture{
		s:        s,
		svc:      newOAuthService(s),
		user:     user,
		username: username,
		caller:   sessionPrincipal(user),
	}
}

func newOAuthService(s store.Store) oauthdomain.Service {
	return newOAuthServiceWith(s, oauthdomain.BuiltinClients())
}

func newOAuthServiceWith(s store.Store, clients oauthdomain.Clients) oauthdomain.Service {
	return oauthdomain.NewService(s, clients, apitokens.NewScopeResolver(s), testutil.AuditRecorder(), testutil.OAuthConfig())
}

func sessionPrincipal(u store.User) model.Principal {
	return model.Principal{ID: u.ID, Username: u.Username, Kind: store.UserKindUser, Method: common.AuthMethodSession}
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeInput() oauthdomain.AuthorizeInput {
	return oauthdomain.AuthorizeInput{
		ClientID:            oauthdomain.BuiltinClientID,
		RedirectURI:         oauthRedirect,
		ResponseType:        "code",
		State:               "st-1",
		CodeChallenge:       pkceChallenge(oauthVerifier),
		CodeChallengeMethod: "S256",
		Resource:            oauthResource,
		Scope:               "mcp",
	}
}

func (f *oauthFixture) request(t *testing.T) string {
	t.Helper()
	req, err := f.svc.Authorize(context.Background(), f.caller, authorizeInput())
	require.NoError(t, err)
	return req.ID
}

func (f *oauthFixture) code(t *testing.T, until *time.Time) string {
	t.Helper()
	location, errs, err := f.svc.Approve(context.Background(), f.caller, f.request(t), oauthdomain.Grant{Set: oauthdomain.SetExplore, Until: until})
	require.NoError(t, err)
	require.Empty(t, errs)
	return queryOf(t, location).Get("code")
}

func exchangeInput(code string) oauthdomain.ExchangeInput {
	return oauthdomain.ExchangeInput{
		Code:         code,
		CodeVerifier: oauthVerifier,
		ClientID:     oauthdomain.BuiltinClientID,
		RedirectURI:  oauthRedirect,
	}
}

func (f *oauthFixture) connect(t *testing.T, until *time.Time) oauthdomain.Tokens {
	t.Helper()
	tokens, err := f.svc.Exchange(context.Background(), exchangeInput(f.code(t, until)))
	require.NoError(t, err)
	return tokens
}

func (f *oauthFixture) refresh(token string) (oauthdomain.Tokens, error) {
	return f.svc.Refresh(context.Background(), oauthdomain.RefreshInput{
		RefreshToken: token, ClientID: oauthdomain.BuiltinClientID,
	})
}

func (f *oauthFixture) check(token string) error {
	_, err := auth.AuthenticateOAuthToken(context.Background(), f.s, testutil.SilentLogger(), token, oauthResource)
	return err
}

func queryOf(t *testing.T, location string) url.Values {
	t.Helper()
	u, err := url.Parse(location)
	require.NoError(t, err)
	return u.Query()
}

func requireOAuthError(t *testing.T, err error, code string) {
	t.Helper()
	var refused *oauthdomain.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, code, refused.Code, refused.Description)
}

func TestOAuth_CodeFlowIssuesAConnection(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()

	location, errs, err := f.svc.Approve(ctx, f.caller, f.request(t), oauthdomain.Grant{Set: oauthdomain.SetExplore})
	require.NoError(t, err)
	require.Empty(t, errs)
	require.True(t, strings.HasPrefix(location, oauthRedirect+"?"))
	q := queryOf(t, location)
	assert.Equal(t, "st-1", q.Get("state"))
	assert.Equal(t, oauthIssuer, q.Get("iss"))

	tokens, err := f.svc.Exchange(ctx, exchangeInput(q.Get("code")))
	require.NoError(t, err)
	assert.True(t, common.IsOAuthAccessTokenFormat(tokens.AccessToken))
	assert.True(t, common.IsOAuthRefreshTokenFormat(tokens.RefreshToken))
	assert.False(t, common.IsAPITokenFormat(tokens.AccessToken))
	assert.False(t, common.IsAPITokenFormat(tokens.RefreshToken))
	assert.Equal(t, "mcp", tokens.Scope)
	assert.InDelta(t, time.Hour.Seconds(), tokens.ExpiresIn.Seconds(), 5)

	authed, err := auth.AuthenticateOAuthToken(ctx, f.s, testutil.SilentLogger(), tokens.AccessToken, oauthResource)
	require.NoError(t, err)
	info, ok := common.UserInfoFromContext(authed)
	require.True(t, ok)
	assert.Equal(t, f.user.ID, info.ID)
	assert.Equal(t, common.AuthMethodOAuth, info.Method)
	require.NotNil(t, info.TokenScope, "a connection is always scoped")
	assert.ElementsMatch(t, []string{rbac.PermSourceRead, rbac.PermSourceUse}, info.TokenScope.Sources.All)
}

func TestOAuth_RedirectURIMustBeTheClients(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()

	for name, uri := range map[string]string{
		"another host":  "http://example.com/callback",
		"https":         "https://127.0.0.1/callback",
		"with fragment": "http://127.0.0.1/callback#x",
		"with userinfo": "http://u@127.0.0.1/callback",
		"lookalike":     "http://127.0.0.1.example.com/callback",
		"empty":         "",
	} {
		t.Run(name, func(t *testing.T) {
			in := authorizeInput()
			in.RedirectURI = uri
			_, err := f.svc.Authorize(ctx, f.caller, in)
			var clientErr *oauthdomain.ClientError
			require.ErrorAs(t, err, &clientErr, "a bad redirect_uri is never redirected to")
		})
	}

	for _, uri := range []string{"http://localhost:1/cb", "http://[::1]:9/cb", "http://127.0.0.1/cb?x=1"} {
		in := authorizeInput()
		in.RedirectURI = uri
		_, err := f.svc.Authorize(ctx, f.caller, in)
		require.NoError(t, err, uri)
	}

	in := authorizeInput()
	in.ClientID = "someone-else"
	_, err := f.svc.Authorize(ctx, f.caller, in)
	var clientErr *oauthdomain.ClientError
	require.ErrorAs(t, err, &clientErr)

	ex := exchangeInput(f.code(t, nil))
	ex.RedirectURI = oauthRedirect + "/"
	_, err = f.svc.Exchange(ctx, ex)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func TestOAuth_AuthorizeRefusesByRedirect(t *testing.T) {
	f := newOAuthFixture(t)
	cases := map[string]struct {
		change func(*oauthdomain.AuthorizeInput)
		code   string
	}{
		"response type":    {func(in *oauthdomain.AuthorizeInput) { in.ResponseType = "token" }, oauthdomain.CodeUnsupportedResponseType},
		"plain challenge":  {func(in *oauthdomain.AuthorizeInput) { in.CodeChallengeMethod = "plain" }, oauthdomain.CodeInvalidRequest},
		"no challenge":     {func(in *oauthdomain.AuthorizeInput) { in.CodeChallenge = "" }, oauthdomain.CodeInvalidRequest},
		"no resource":      {func(in *oauthdomain.AuthorizeInput) { in.Resource = "" }, oauthdomain.CodeInvalidTarget},
		"another resource": {func(in *oauthdomain.AuthorizeInput) { in.Resource = "https://other.test/mcp" }, oauthdomain.CodeInvalidTarget},
		"another scope":    {func(in *oauthdomain.AuthorizeInput) { in.Scope = "mcp admin" }, oauthdomain.CodeInvalidScope},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			in := authorizeInput()
			tc.change(&in)
			_, err := f.svc.Authorize(context.Background(), f.caller, in)
			var redirect *oauthdomain.RedirectError
			require.ErrorAs(t, err, &redirect)
			q := queryOf(t, redirect.Location)
			assert.Equal(t, tc.code, q.Get("error"))
			assert.Equal(t, "st-1", q.Get("state"))
			assert.Equal(t, oauthIssuer, q.Get("iss"))
		})
	}

	token := sessionPrincipal(f.user)
	token.Method = common.AuthMethodAPIToken
	_, err := f.svc.Authorize(context.Background(), token, authorizeInput())
	var redirect *oauthdomain.RedirectError
	require.ErrorAs(t, err, &redirect)
	assert.Equal(t, oauthdomain.CodeAccessDenied, redirect.Code, "only a session can start an authorization")
}

func TestOAuth_CodeIsSingleUseAndBound(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()

	t.Run("a second use is refused and revokes the connection", func(t *testing.T) {
		code := f.code(t, nil)
		tokens, err := f.svc.Exchange(ctx, exchangeInput(code))
		require.NoError(t, err)
		require.NoError(t, f.check(tokens.AccessToken))

		_, err = f.svc.Exchange(ctx, exchangeInput(code))
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenUnknown)
	})

	t.Run("expired", func(t *testing.T) {
		code := f.code(t, nil)
		exec(t, f.s, `UPDATE oauth_authorization_requests SET code_expires_at = now() - interval '1 second' WHERE code_hash = $1`,
			common.HashSecret(code))
		_, err := f.svc.Exchange(ctx, exchangeInput(code))
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})

	t.Run("another client", func(t *testing.T) {
		in := exchangeInput(f.code(t, nil))
		in.ClientID = "someone-else"
		_, err := f.svc.Exchange(ctx, in)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})

	t.Run("a wrong verifier burns the code", func(t *testing.T) {
		code := f.code(t, nil)
		in := exchangeInput(code)
		in.CodeVerifier = strings.Repeat("x", 50)
		_, err := f.svc.Exchange(ctx, in)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)

		_, err = f.svc.Exchange(ctx, exchangeInput(code))
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})

	t.Run("no verifier", func(t *testing.T) {
		in := exchangeInput(f.code(t, nil))
		in.CodeVerifier = ""
		_, err := f.svc.Exchange(ctx, in)
		requireOAuthError(t, err, oauthdomain.CodeInvalidRequest)
	})

	t.Run("unknown", func(t *testing.T) {
		_, err := f.svc.Exchange(ctx, exchangeInput("nope"))
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})
}

func TestOAuth_RequestBelongsToItsUserAndIsDecidedOnce(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	approve := oauthdomain.Grant{Set: oauthdomain.SetExplore}

	other := sessionPrincipal(testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), oauthPassword))
	id := f.request(t)
	_, _, err := f.svc.Approve(ctx, other, id, approve)
	require.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)
	_, err = f.svc.Deny(ctx, other, id)
	require.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	_, _, err = f.svc.Approve(ctx, f.caller, id, approve)
	require.NoError(t, err)
	_, _, err = f.svc.Approve(ctx, f.caller, id, approve)
	require.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "a request is decided once")

	expired := f.request(t)
	exec(t, f.s, `UPDATE oauth_authorization_requests SET expires_at = now() - interval '1 second' WHERE uid = $1`, expired)
	_, _, err = f.svc.Approve(ctx, f.caller, expired, approve)
	require.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	denied := f.request(t)
	location, err := f.svc.Deny(ctx, f.caller, denied)
	require.NoError(t, err)
	q := queryOf(t, location)
	assert.Equal(t, oauthdomain.CodeAccessDenied, q.Get("error"))
	assert.Equal(t, "st-1", q.Get("state"))
	assert.Equal(t, oauthIssuer, q.Get("iss"))
	assert.Empty(t, q.Get("code"))
	_, _, err = f.svc.Approve(ctx, f.caller, denied, approve)
	require.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	token := f.caller
	token.Method = common.AuthMethodAPIToken
	_, _, err = f.svc.Approve(ctx, token, f.request(t), approve)
	require.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "only a session approves")
}

func (f *oauthFixture) scopes(t *testing.T) map[string][]string {
	t.Helper()
	rows, err := pool(t, f.s).Pool().Query(context.Background(), `
		SELECT sc.kind || COALESCE(':' || src.slug, ''), sc.permissions
		FROM api_token_scopes sc
		JOIN api_tokens tok ON tok.id = sc.token_id
		LEFT JOIN sources src ON src.id = sc.source_id
		WHERE tok.user_id = $1 AND tok.origin = 'oauth'`, f.user.ID)
	require.NoError(t, err)
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var key string
		var perms []string
		require.NoError(t, rows.Scan(&key, &perms))
		slices.Sort(perms)
		out[key] = perms
	}
	require.NoError(t, rows.Err())
	return out
}

func (f *oauthFixture) grant(t *testing.T, g oauthdomain.Grant) oauthdomain.Tokens {
	t.Helper()
	location, errs, err := f.svc.Approve(context.Background(), f.caller, f.request(t), g)
	require.NoError(t, err)
	require.Empty(t, errs)
	tokens, err := f.svc.Exchange(context.Background(), exchangeInput(queryOf(t, location).Get("code")))
	require.NoError(t, err)
	return tokens
}

func in(d time.Duration) *time.Time {
	at := time.Now().Add(d).UTC().Truncate(time.Second)
	return &at
}

func TestOAuth_ExploreIsReadAndUseOnSources(t *testing.T) {
	f := newOAuthFixture(t)
	f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	assert.Equal(t, map[string][]string{"source": {"read", "use"}}, f.scopes(t))
	assert.Equal(t, int64(1), countRows(t, f.s,
		`SELECT count(*) FROM api_tokens WHERE user_id = $1 AND grant_set = 'explore' AND expires_at IS NULL`, f.user.ID))
}

func TestOAuth_ExploreOnChosenSources(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	mine := testutil.UniqueSlug(t, "mine")
	testutil.GrantSourceRoleToUserFixture(t, f.s, testutil.CreateSource(t, f.s, "docker", mine, nil), f.user.ID, "tlsc-owner")
	hidden := testutil.UniqueSlug(t, "hidden")
	testutil.CreateSource(t, f.s, "docker", hidden, nil)

	id := f.request(t)
	for name, sources := range map[string][]string{
		"a source of another owner":    {mine, hidden},
		"a source that does not exist": {"no-such-source"},
		"an empty name":                {""},
	} {
		_, errs, err := f.svc.Approve(ctx, f.caller, id, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: sources})
		require.NoError(t, err, name)
		assert.Contains(t, errs, "sources", name)
	}
	_, errs, err := f.svc.Approve(ctx, f.caller, id, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{hidden}})
	require.NoError(t, err)
	assert.NotContains(t, errs["sources"], "does not hold", "a source the user cannot see looks like one that does not exist")

	f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{mine, mine}})
	assert.Equal(t, map[string][]string{"source:" + mine: {"read", "use"}}, f.scopes(t))
}

func TestOAuth_ManageIsSourcesAndConnectionsOnly(t *testing.T) {
	f := newOAuthFixture(t)
	f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetManage, Until: in(time.Hour)})
	assert.Equal(t, map[string][]string{
		"source":     {"delete", "edit", "manage_guardrails", "manage_saved_views", "read", "use"},
		"connection": {"delete", "edit", "manage_guardrails", "read", "use"},
		"global":     {"manage_own_saved_views"},
	}, f.scopes(t), "a user with no role gets no right to create")

	admin := newOAuthFixture(t)
	exec(t, admin.s, `DELETE FROM users WHERE id = $1`, admin.user.ID)
	admin.user = testutil.CreateAdminUser(t, admin.s, admin.username, oauthPassword)
	admin.caller = sessionPrincipal(admin.user)
	admin.grant(t, oauthdomain.Grant{Set: oauthdomain.SetManage, RawQuery: true, Until: in(time.Hour)})
	got := admin.scopes(t)
	assert.Equal(t, []string{"delete", "edit", "manage_guardrails", "manage_saved_views", "raw_query", "read", "use"}, got["source"])
	assert.Equal(t, []string{"global_create_connection", "global_create_source", "manage_own_saved_views"}, got["global"],
		"an admin holds far more, and the set takes none of it")
	for kind, perms := range got {
		for _, p := range perms {
			assert.NotContains(t, []string{"grant", "retarget", "manage_own_tokens", "manage_tokens"}, p, kind)
		}
	}
	assert.NotContains(t, got, "service_account")
}

func TestOAuth_GrantRules(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	id := f.request(t)
	for name, tc := range map[string]struct {
		grant oauthdomain.Grant
		field string
	}{
		"no set":                     {oauthdomain.Grant{}, "set"},
		"an unknown set":             {oauthdomain.Grant{Set: "full"}, "set"},
		"manage with no end":         {oauthdomain.Grant{Set: oauthdomain.SetManage}, "until"},
		"manage past the ceiling":    {oauthdomain.Grant{Set: oauthdomain.SetManage, Until: in(8 * 24 * time.Hour)}, "until"},
		"an end in the past":         {oauthdomain.Grant{Set: oauthdomain.SetExplore, Until: in(-time.Minute)}, "until"},
		"raw SQL with explore":       {oauthdomain.Grant{Set: oauthdomain.SetExplore, RawQuery: true}, "raw_query"},
		"chosen sources with manage": {oauthdomain.Grant{Set: oauthdomain.SetManage, Until: in(time.Hour), Sources: []string{"a"}}, "sources"},
	} {
		_, errs, err := f.svc.Approve(ctx, f.caller, id, tc.grant)
		require.NoError(t, err, name)
		assert.Contains(t, errs, tc.field, name)
	}
	_, errs, err := f.svc.Approve(ctx, f.caller, id, oauthdomain.Grant{Set: oauthdomain.SetManage, Until: in(7*24*time.Hour - time.Minute)})
	require.NoError(t, err)
	assert.Empty(t, errs, "a refused choice leaves the request open")
}

func TestOAuth_PendingShowsTheRequestToItsUserOnly(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	id := f.request(t)

	consent, err := f.svc.Pending(ctx, f.caller, id)
	require.NoError(t, err)
	assert.Equal(t, oauthRedirect, consent.Request.RedirectURI)
	assert.True(t, consent.Builtin)
	require.Len(t, consent.Sets, 2)
	assert.Equal(t, oauthdomain.SetExplore, consent.Sets[0].Name)
	assert.True(t, consent.Sets[1].NeedsUntil)
	assert.Equal(t, []string{"global_create_source", "global_create_connection"}, consent.Sets[1].GlobalMissing)
	assert.Equal(t, 24*time.Hour, consent.ManageDefaultTTL)

	other := newOAuthFixture(t)
	_, err = f.svc.Pending(ctx, other.caller, id)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)
	byKey := f.caller
	byKey.Method = common.AuthMethodAPIToken
	_, err = f.svc.Pending(ctx, byKey, id)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	_, err = f.svc.Deny(ctx, f.caller, id)
	require.NoError(t, err)
	_, err = f.svc.Pending(ctx, f.caller, id)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "a decided request has no consent screen")
}

func TestOAuth_ConnectionsAreTheOwnersOnly(t *testing.T) {
	f, other := newOAuthFixture(t), newOAuthFixture(t)
	ctx := context.Background()
	mine := f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	theirs := other.connect(t, nil)

	found, err := f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{})
	require.NoError(t, err)
	require.Equal(t, 1, found.Total)
	list := found.Items
	assert.Equal(t, oauthdomain.SetExplore, list[0].Set)
	assert.Equal(t, oauthdomain.BuiltinClientID, list[0].ClientID)
	require.Len(t, list[0].Scopes, 1)

	theirList, err := other.svc.Connections(ctx, other.caller, oauthdomain.ListQuery{})
	require.NoError(t, err)
	require.Len(t, theirList.Items, 1)
	assert.ErrorIs(t, f.svc.RevokeConnection(ctx, f.caller, theirList.Items[0].Slug+"-x"), oauthdomain.ErrConnectionNotFound)
	exec(t, f.s, `UPDATE api_tokens SET slug = 'theirs-only' WHERE user_id = $1`, other.user.ID)
	assert.ErrorIs(t, f.svc.RevokeConnection(ctx, f.caller, "theirs-only"), oauthdomain.ErrConnectionNotFound)
	require.NoError(t, other.check(theirs.AccessToken))

	byScopedKey := f.caller
	byScopedKey.Method = common.AuthMethodAPIToken
	byScopedKey.TokenScope = &common.TokenScope{Global: []string{}}
	_, err = f.svc.Connections(ctx, byScopedKey, oauthdomain.ListQuery{})
	assert.ErrorIs(t, err, oauthdomain.ErrForbidden)
	assert.ErrorIs(t, f.svc.RevokeConnection(ctx, byScopedKey, list[0].Slug), oauthdomain.ErrForbidden)
	require.NoError(t, f.check(mine.AccessToken))

	require.NoError(t, f.svc.RevokeConnection(ctx, f.caller, list[0].Slug))
	assert.ErrorIs(t, f.check(mine.AccessToken), auth.ErrTokenUnknown)
	assert.ErrorIs(t, f.svc.RevokeConnection(ctx, f.caller, list[0].Slug), oauthdomain.ErrConnectionNotFound)
}

func (f *oauthFixture) audited(t *testing.T) []string {
	t.Helper()
	rows, err := pool(t, f.s).Pool().Query(context.Background(), `
		SELECT action || COALESCE(' / ' || reason, '') FROM audit_events
		WHERE target_kind = 'user' AND target_id = $1 AND (action LIKE 'user.mcp_connection.%' OR action LIKE 'user.cli_login.%')
		ORDER BY id`, f.user.ID)
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		out = append(out, line)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestOAuth_ConnectionsArePagedAndSearched(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	for range 3 {
		f.connect(t, nil)
	}
	exec(t, f.s, `UPDATE api_tokens SET name = 'needle in the list'
		WHERE id = (SELECT min(id) FROM api_tokens WHERE user_id = $1 AND origin = 'oauth')`, f.user.ID)

	first, err := f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{Page: listing.Page{Limit: 2}})
	require.NoError(t, err)
	assert.Equal(t, 3, first.Total)
	require.Len(t, first.Items, 2)

	rest, err := f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{
		Sort: listing.Sort{Key: "created", Desc: true}, Page: listing.Page{Limit: 2, Offset: 2},
	})
	require.NoError(t, err)
	require.Len(t, rest.Items, 1)
	assert.Equal(t, "needle in the list", rest.Items[0].Name, "newest first puts the oldest on the last page")

	found, err := f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{Search: "needle"})
	require.NoError(t, err)
	require.Equal(t, 1, found.Total)
	assert.Equal(t, "needle in the list", found.Items[0].Name)

	_, err = f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{Sort: listing.Sort{Key: "slug"}})
	var invalid *listing.InvalidError
	assert.ErrorAs(t, err, &invalid, "only the sort keys the list names are accepted")

	keys, total, err := f.s.ListAPITokensPage(ctx, store.APITokenListParams{UserID: f.user.ID, Window: store.Window{Limit: 10}})
	require.NoError(t, err)
	assert.Zero(t, total, "a connection is never in the list of API keys")
	assert.Empty(t, keys)
}

func TestOAuth_EveryEndOfAConnectionIsAudited(t *testing.T) {
	ctx := context.Background()
	made := []string{"user.mcp_connection.approve", "user.mcp_connection.create"}

	t.Run("the user", func(t *testing.T) {
		f := newOAuthFixture(t)
		f.connect(t, nil)
		list, err := f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{})
		require.NoError(t, err)
		require.NoError(t, f.svc.RevokeConnection(ctx, f.caller, list.Items[0].Slug))
		assert.Equal(t, append(slices.Clone(made), "user.mcp_connection.revoke / revoked by the user"), f.audited(t))
	})
	t.Run("the client", func(t *testing.T) {
		f := newOAuthFixture(t)
		tokens := f.connect(t, nil)
		require.NoError(t, f.svc.Revoke(ctx, tokens.RefreshToken))
		require.NoError(t, f.svc.Revoke(ctx, tokens.RefreshToken))
		assert.Equal(t, append(slices.Clone(made), "user.mcp_connection.revoke / revoked by the client"), f.audited(t))
	})
	t.Run("a refresh token shown again", func(t *testing.T) {
		f := newOAuthFixture(t)
		tokens := f.connect(t, nil)
		_, err := f.refresh(tokens.RefreshToken)
		require.NoError(t, err)
		_, err = f.refresh(tokens.RefreshToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		assert.Equal(t, append(slices.Clone(made), "user.mcp_connection.replay / a refresh token was shown again"), f.audited(t))
	})
	t.Run("a code shown again", func(t *testing.T) {
		f := newOAuthFixture(t)
		code := f.code(t, nil)
		_, err := f.svc.Exchange(ctx, exchangeInput(code))
		require.NoError(t, err)
		_, err = f.svc.Exchange(ctx, exchangeInput(code))
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		assert.Equal(t, append(slices.Clone(made), "user.mcp_connection.replay / the authorization code was shown again"), f.audited(t))
	})
	t.Run("a password reset", func(t *testing.T) {
		f := newOAuthFixture(t)
		f.connect(t, nil)
		f.resetPassword(t)
		assert.Equal(t, append(slices.Clone(made), "user.mcp_connection.revoke / recovery"), f.audited(t))
	})
	t.Run("a refusal is not an event", func(t *testing.T) {
		f := newOAuthFixture(t)
		_, err := f.svc.Deny(ctx, f.caller, f.request(t))
		require.NoError(t, err)
		assert.Empty(t, f.audited(t))
	})
}

func TestOAuth_RevokeByAnAccessTokenAlreadyReplaced(t *testing.T) {
	f := newOAuthFixture(t)
	original := f.connect(t, nil)
	second, err := f.refresh(original.RefreshToken)
	require.NoError(t, err)
	third, err := f.refresh(second.RefreshToken)
	require.NoError(t, err)

	require.NoError(t, f.svc.Revoke(context.Background(), original.AccessToken))

	assert.ErrorIs(t, f.check(third.AccessToken), auth.ErrTokenUnknown)
	_, err = f.refresh(third.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func TestOAuth_TokenIsBoundToTheResource(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()

	in := exchangeInput(f.code(t, nil))
	in.Resource = "https://other.test/mcp"
	_, err := f.svc.Exchange(ctx, in)
	requireOAuthError(t, err, oauthdomain.CodeInvalidTarget)

	tokens := f.connect(t, nil)
	_, err = auth.AuthenticateOAuthToken(ctx, f.s, testutil.SilentLogger(), tokens.AccessToken, "https://other.test/mcp")
	require.ErrorIs(t, err, auth.ErrTokenAudience)

	_, err = f.svc.Refresh(ctx, oauthdomain.RefreshInput{
		RefreshToken: tokens.RefreshToken, ClientID: oauthdomain.BuiltinClientID, Resource: "https://other.test/mcp",
	})
	requireOAuthError(t, err, oauthdomain.CodeInvalidTarget)
	require.NoError(t, f.check(tokens.AccessToken), "a refused resource spends nothing")
}

func TestOAuth_RefreshRotatesAndAReplayRevokes(t *testing.T) {
	ctx := context.Background()

	t.Run("rotation", func(t *testing.T) {
		f := newOAuthFixture(t)
		first := f.connect(t, nil)
		second, err := f.refresh(first.RefreshToken)
		require.NoError(t, err)
		assert.NotEqual(t, first.AccessToken, second.AccessToken)
		assert.NotEqual(t, first.RefreshToken, second.RefreshToken)
		assert.ErrorIs(t, f.check(first.AccessToken), auth.ErrTokenUnknown, "the old access token stops at once")
		require.NoError(t, f.check(second.AccessToken))

		var rows int
		require.NoError(t, pool(t, f.s).Pool().QueryRow(ctx,
			`SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID).Scan(&rows))
		assert.Equal(t, 1, rows, "one connection is one row")
	})

	t.Run("replay at once", func(t *testing.T) {
		f := newOAuthFixture(t)
		first := f.connect(t, nil)
		second, err := f.refresh(first.RefreshToken)
		require.NoError(t, err)

		_, err = f.refresh(first.RefreshToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		assert.ErrorIs(t, f.check(second.AccessToken), auth.ErrTokenUnknown, "a replay revokes the connection")
		_, err = f.refresh(second.RefreshToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})

	t.Run("replay after several rotations", func(t *testing.T) {
		f := newOAuthFixture(t)
		first := f.connect(t, nil)
		current := first
		for range 4 {
			next, err := f.refresh(current.RefreshToken)
			require.NoError(t, err)
			current = next
		}
		_, err := f.refresh(first.RefreshToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		assert.ErrorIs(t, f.check(current.AccessToken), auth.ErrTokenUnknown)
	})

	t.Run("idle too long", func(t *testing.T) {
		f := newOAuthFixture(t)
		tokens := f.connect(t, nil)
		exec(t, f.s, `UPDATE api_tokens SET refresh_expires_at = now() - interval '1 second' WHERE user_id = $1`, f.user.ID)
		_, err := f.refresh(tokens.RefreshToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})

	t.Run("another client", func(t *testing.T) {
		f := newOAuthFixture(t)
		tokens := f.connect(t, nil)
		_, err := f.svc.Refresh(ctx, oauthdomain.RefreshInput{RefreshToken: tokens.RefreshToken, ClientID: "someone-else"})
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		require.NoError(t, f.check(tokens.AccessToken), "an unknown presenter does not revoke")
	})

	t.Run("an access token is not a refresh token", func(t *testing.T) {
		f := newOAuthFixture(t)
		tokens := f.connect(t, nil)
		_, err := f.refresh(tokens.AccessToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	})
}

func TestOAuth_TwoRefreshesAtOnce_OnePasses(t *testing.T) {
	f := newOAuthFixture(t)
	tokens := f.connect(t, nil)

	const n = 8
	var wg sync.WaitGroup
	results := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, results[i] = f.refresh(tokens.RefreshToken)
		}()
	}
	close(start)
	wg.Wait()

	passed := 0
	for _, err := range results {
		if err == nil {
			passed++
			continue
		}
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	}
	assert.Equal(t, 1, passed, "exactly one of the concurrent refreshes rotates the token")
}

func TestOAuth_RefreshRacingARevoke(t *testing.T) {
	for range 10 {
		f := newOAuthFixture(t)
		tokens := f.connect(t, nil)

		var wg sync.WaitGroup
		var refreshed oauthdomain.Tokens
		var refreshErr, revokeErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			refreshed, refreshErr = f.refresh(tokens.RefreshToken)
		}()
		go func() {
			defer wg.Done()
			revokeErr = f.svc.Revoke(context.Background(), tokens.RefreshToken)
		}()
		wg.Wait()
		require.NoError(t, revokeErr)

		if refreshErr != nil {
			requireOAuthError(t, refreshErr, oauthdomain.CodeInvalidGrant)
			assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenUnknown)
			continue
		}
		assert.ErrorIs(t, f.check(refreshed.AccessToken), auth.ErrTokenUnknown, "a revoke ends the connection, whoever came first")
		_, err := f.refresh(refreshed.RefreshToken)
		requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenUnknown)
	}
}

func TestOAuth_AccessUntilIsNotMovedByARefresh(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	until := time.Now().Add(20 * time.Minute).UTC().Truncate(time.Microsecond)

	tokens := f.connect(t, &until)
	assert.InDelta(t, (20 * time.Minute).Seconds(), tokens.ExpiresIn.Seconds(), 5, "the access token does not outlive the access")

	next, err := f.refresh(tokens.RefreshToken)
	require.NoError(t, err)
	assert.LessOrEqual(t, next.ExpiresIn, 20*time.Minute)

	var expires, accessExpires time.Time
	require.NoError(t, pool(t, f.s).Pool().QueryRow(ctx,
		`SELECT expires_at, access_expires_at FROM api_tokens WHERE user_id = $1`, f.user.ID).Scan(&expires, &accessExpires))
	assert.True(t, expires.Equal(until), "a refresh leaves the end of access where the user put it")
	assert.True(t, accessExpires.Equal(until))

	exec(t, f.s, `UPDATE api_tokens SET expires_at = now() - interval '1 second' WHERE user_id = $1`, f.user.ID)
	assert.ErrorIs(t, f.check(next.AccessToken), auth.ErrTokenExpired)
	_, err = f.refresh(next.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func TestOAuth_AccessTokenExpires(t *testing.T) {
	f := newOAuthFixture(t)
	tokens := f.connect(t, nil)
	exec(t, f.s, `UPDATE api_tokens SET access_expires_at = now() - interval '1 second' WHERE user_id = $1`, f.user.ID)
	assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenExpired)

	next, err := f.refresh(tokens.RefreshToken)
	require.NoError(t, err, "an expired access token is what a refresh is for")
	require.NoError(t, f.check(next.AccessToken))
}

func TestOAuth_RevokeActsAtOnce(t *testing.T) {
	ctx := context.Background()
	for name, pick := range map[string]func(oauthdomain.Tokens) string{
		"by access token":  func(tk oauthdomain.Tokens) string { return tk.AccessToken },
		"by refresh token": func(tk oauthdomain.Tokens) string { return tk.RefreshToken },
	} {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			tokens := f.connect(t, nil)
			require.NoError(t, f.svc.Revoke(ctx, pick(tokens)))
			assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenUnknown)
			_, err := f.refresh(tokens.RefreshToken)
			requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		})
	}

	f := newOAuthFixture(t)
	require.NoError(t, f.svc.Revoke(ctx, "not-a-token"))
	require.NoError(t, f.svc.Revoke(ctx, common.OAuthAccessTokenPrefix+strings.Repeat("0", common.OAuthTokenSecretLen)))

	key := uniqueToken(t, "k")
	testutil.CreateAPITokenForUser(t, f.s, f.user.ID, "ci", key)
	require.NoError(t, f.svc.Revoke(ctx, key))
	_, err := auth.AuthenticateAPIToken(ctx, f.s, testutil.SilentLogger(), key)
	require.NoError(t, err, "the revocation endpoint does not touch API keys")
}

func TestOAuth_DisabledUser(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	tokens := f.connect(t, nil)
	code := f.code(t, nil)

	exec(t, f.s, `UPDATE users SET is_active = false WHERE id = $1`, f.user.ID)

	assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenOwnerDisabled)
	_, err := f.refresh(tokens.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	_, err = f.svc.Exchange(ctx, exchangeInput(code))
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func TestOAuth_TokensWorkOnNoOtherTransport(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	tokens := f.connect(t, nil)

	g := testutil.NewGRPC(t, f.s)
	client := telescopev1.NewIdentityServiceClient(g.Conn)
	for name, token := range map[string]string{"access": tokens.AccessToken, "refresh": tokens.RefreshToken} {
		_, err := client.WhoAmi(testutil.WithBearer(ctx, token), &telescopev1.WhoAmiRequest{})
		assert.Equal(t, codes.Unauthenticated, status.Code(err), "gRPC must refuse the %s token", name)
	}
	_, err := auth.AuthenticateAPIToken(ctx, f.s, testutil.SilentLogger(), tokens.AccessToken)
	assert.ErrorIs(t, err, auth.ErrTokenMalformed)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, f.s))
	for name, token := range map[string]string{"access": tokens.AccessToken, "refresh": tokens.RefreshToken} {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/ui/v1/auth/whoami", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = readAndClose(t, resp)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "/ui/v1 must refuse the %s token", name)
	}

	key := uniqueToken(t, "k")
	testutil.CreateAPITokenForUser(t, f.s, f.user.ID, "ci", key)
	assert.ErrorIs(t, f.check(key), auth.ErrTokenMalformed, "an API key is not an OAuth token")

	exec(t, f.s, `DELETE FROM api_tokens WHERE user_id = $1 AND origin = 'key'`, f.user.ID)
	exec(t, f.s, `UPDATE api_tokens SET token = $2 WHERE user_id = $1 AND origin = 'oauth'`, f.user.ID, common.HashSecret(key))
	_, err = auth.AuthenticateAPIToken(ctx, f.s, testutil.SilentLogger(), key)
	assert.ErrorIs(t, err, auth.ErrTokenUnknown, "the kind of the row decides, not the format of the secret")
}

func TestOAuth_ConnectionIsNotAmongTheKeys(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	tokens := f.connect(t, nil)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, f.s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, f.username, oauthPassword)
	resp, err := client.Get(srv.URL + "/ui/v1/auth/api-tokens")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Contains(t, string(body), `"items":[]`, "the key list does not show a connection: %s", body)

	var slug string
	require.NoError(t, pool(t, f.s).Pool().QueryRow(ctx, `SELECT slug FROM api_tokens WHERE user_id = $1`, f.user.ID).Scan(&slug))
	n, err := f.s.DeleteAPITokensByUserAndSlugs(ctx, f.user.ID, []string{slug})
	require.NoError(t, err)
	assert.Zero(t, n, "the key routes cannot delete a connection")
	require.NoError(t, f.check(tokens.AccessToken))
}

type oauthHTTP struct {
	*oauthFixture
	srv    *httptest.Server
	client *http.Client
}

func newOAuthHTTP(t *testing.T, enabled bool) *oauthHTTP {
	t.Helper()
	f := newOAuthFixture(t)
	opts := oauthhandler.Options{
		Throttle: auth.NewThrottle(f.s, oauthLimiterKey),
		Logger:   testutil.SilentLogger(),
	}
	if enabled {
		opts.Service, opts.Issuer, opts.Resource = f.svc, oauthIssuer, oauthResource
		opts.GRPCResource, opts.GRPCURL = testutil.OAuthGRPCResource, oauthGRPCURL
	}
	srv, _ := testutil.NewServer(t, testutil.NewRouterWithRoutes(t, f.s, oauthhandler.NewHandler(opts)))
	return &oauthHTTP{oauthFixture: f, srv: srv, client: newCookieClient(t)}
}

func (h *oauthHTTP) authorizeURL(change func(url.Values)) string {
	in := authorizeInput()
	q := url.Values{
		"client_id":             {in.ClientID},
		"redirect_uri":          {in.RedirectURI},
		"response_type":         {in.ResponseType},
		"state":                 {in.State},
		"code_challenge":        {in.CodeChallenge},
		"code_challenge_method": {in.CodeChallengeMethod},
		"resource":              {in.Resource},
		"scope":                 {in.Scope},
	}
	if change != nil {
		change(q)
	}
	return h.srv.URL + oauthhandler.AuthorizePath + "?" + q.Encode()
}

func (h *oauthHTTP) post(t *testing.T, path string, form url.Values) (*http.Response, map[string]any) {
	t.Helper()
	resp, err := http.PostForm(h.srv.URL+path, form)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	out := map[string]any{}
	if len(body) > 0 {
		require.NoError(t, json.Unmarshal(body, &out), "%s", body)
	}
	return resp, out
}

func TestOAuthHTTP_Metadata(t *testing.T) {
	h := newOAuthHTTP(t, true)

	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/telescope",
		"/.well-known/openid-configuration",
	} {
		resp, err := http.Get(h.srv.URL + path)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		var meta map[string]any
		require.NoError(t, json.Unmarshal(body, &meta))
		assert.Equal(t, oauthIssuer, meta["issuer"], path)
		assert.Equal(t, oauthIssuer+"/oauth/authorize", meta["authorization_endpoint"])
		assert.Equal(t, oauthIssuer+"/oauth/token", meta["token_endpoint"])
		assert.Equal(t, oauthIssuer+"/oauth/revoke", meta["revocation_endpoint"])
		assert.Equal(t, []any{"code"}, meta["response_types_supported"])
		assert.Equal(t, []any{"authorization_code", "refresh_token"}, meta["grant_types_supported"])
		assert.Equal(t, []any{"S256"}, meta["code_challenge_methods_supported"])
		assert.Equal(t, []any{"none"}, meta["token_endpoint_auth_methods_supported"])
		assert.Equal(t, []any{"mcp"}, meta["scopes_supported"])
		assert.Equal(t, true, meta["authorization_response_iss_parameter_supported"])
		assert.Equal(t, false, meta["client_id_metadata_document_supported"], "off unless the handler is told the documents are on")
	}

	for _, path := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
	} {
		resp, err := http.Get(h.srv.URL + path)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		var meta map[string]any
		require.NoError(t, json.Unmarshal(body, &meta))
		assert.Equal(t, oauthResource, meta["resource"], path)
		assert.Equal(t, []any{oauthIssuer}, meta["authorization_servers"])
		assert.NotContains(t, meta, "telescope_grpc_url", path)
	}

	resp, err := http.Get(h.srv.URL + "/.well-known/oauth-protected-resource/grpc")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var meta map[string]any
	require.NoError(t, json.Unmarshal(body, &meta))
	assert.Equal(t, testutil.OAuthGRPCResource, meta["resource"])
	assert.Equal(t, []any{oauthIssuer}, meta["authorization_servers"])
	assert.Equal(t, oauthGRPCURL, meta["telescope_grpc_url"])

	for _, path := range []string{
		"/.well-known/oauth-protected-resource/telescope/mcp",
		"/.well-known/oauth-protected-resource/mcp/x",
		"/.well-known/oauth-protected-resource/other",
	} {
		resp, err := http.Get(h.srv.URL + path)
		require.NoError(t, err)
		_ = readAndClose(t, resp)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a path that names no resource of the server: %s", path)
	}
}

func TestOAuthHTTP_NoGRPCMetadataWithoutAPublicURL(t *testing.T) {
	f := newOAuthFixture(t)
	handler := oauthhandler.NewHandler(oauthhandler.Options{
		Throttle: auth.NewThrottle(f.s, oauthLimiterKey),
		Logger:   testutil.SilentLogger(),
		Service:  f.svc, Issuer: oauthIssuer, Resource: oauthResource,
	})
	srv, _ := testutil.NewServer(t, testutil.NewRouterWithRoutes(t, f.s, handler))
	resp, err := http.Get(srv.URL + "/.well-known/oauth-protected-resource/grpc")
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestOAuthHTTP_MetadataUnderABasePath(t *testing.T) {
	f := newOAuthFixture(t)
	handler := oauthhandler.NewHandler(oauthhandler.Options{
		Throttle: auth.NewThrottle(f.s, oauthLimiterKey),
		Logger:   testutil.SilentLogger(),
		Service:  f.svc, Issuer: oauthIssuer + "/telescope", Resource: oauthIssuer + "/telescope/mcp",
		GRPCResource: oauthIssuer + "/telescope/grpc", GRPCURL: oauthGRPCURL, BasePath: "/telescope",
	})
	srv, _ := testutil.NewServer(t, testutil.NewRouterWithRoutes(t, f.s, handler))
	for path, want := range map[string]string{
		"/.well-known/oauth-protected-resource/telescope/mcp":  oauthIssuer + "/telescope/mcp",
		"/.well-known/oauth-protected-resource/mcp":            oauthIssuer + "/telescope/mcp",
		"/.well-known/oauth-protected-resource/telescope/grpc": oauthIssuer + "/telescope/grpc",
		"/.well-known/oauth-protected-resource/grpc":           oauthIssuer + "/telescope/grpc",
	} {
		resp, err := http.Get(srv.URL + path)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		var meta map[string]any
		require.NoError(t, json.Unmarshal(body, &meta))
		assert.Equal(t, want, meta["resource"], path)
	}
}

func TestOAuthHTTP_AuthorizeNeedsASession(t *testing.T) {
	h := newOAuthHTTP(t, true)

	resp, err := h.client.Get(h.authorizeURL(nil))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	login, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/login", login.Path)
	next, err := url.Parse(login.Query().Get("next"))
	require.NoError(t, err)
	assert.Equal(t, oauthhandler.AuthorizePath, next.Path)
	assert.Equal(t, oauthRedirect, next.Query().Get("redirect_uri"), "the request survives the sign-in")
	assert.Equal(t, auth.SafeNext(login.Query().Get("next")), login.Query().Get("next"), "the sign-in page accepts this next")

	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)

	resp, err = h.client.Get(h.authorizeURL(nil))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	consent, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, oauthhandler.ConsentPath, consent.Path)
	id := consent.Query().Get("request")
	require.NotEmpty(t, id)

	location, errs, err := h.svc.Approve(context.Background(), h.caller, id, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	require.NoError(t, err)
	require.Empty(t, errs)

	resp, body := h.post(t, oauthhandler.TokenPath, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {queryOf(t, location).Get("code")},
		"code_verifier": {oauthVerifier},
		"client_id":     {oauthdomain.BuiltinClientID},
		"redirect_uri":  {oauthRedirect},
		"resource":      {oauthResource},
	})
	require.Equal(t, http.StatusOK, resp.StatusCode, "%v", body)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "Bearer", body["token_type"])
	assert.Equal(t, "mcp", body["scope"])
	assert.InDelta(t, 3600, body["expires_in"], 5)
	access, _ := body["access_token"].(string)
	refresh, _ := body["refresh_token"].(string)
	require.NoError(t, h.check(access))

	resp, body = h.post(t, oauthhandler.TokenPath, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {oauthdomain.BuiltinClientID},
	})
	require.Equal(t, http.StatusOK, resp.StatusCode, "%v", body)
	access, _ = body["access_token"].(string)
	require.NoError(t, h.check(access))

	resp, _ = h.post(t, oauthhandler.RevokePath, url.Values{"token": {access}})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.ErrorIs(t, h.check(access), auth.ErrTokenUnknown)
}

func TestOAuthHTTP_AuthorizeErrors(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)

	resp, err := h.client.Get(h.authorizeURL(func(q url.Values) { q.Set("redirect_uri", "https://evil.example/cb") }))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "a bad redirect_uri gets a page, never a redirect")
	assert.Empty(t, resp.Header.Get("Location"))

	resp, err = h.client.Get(h.authorizeURL(func(q url.Values) { q.Set("code_challenge_method", "plain") }))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	q := queryOf(t, resp.Header.Get("Location"))
	assert.True(t, strings.HasPrefix(resp.Header.Get("Location"), oauthRedirect))
	assert.Equal(t, oauthdomain.CodeInvalidRequest, q.Get("error"))
	assert.Equal(t, oauthIssuer, q.Get("iss"))
}

func TestOAuthHTTP_TokenErrors(t *testing.T) {
	h := newOAuthHTTP(t, true)

	resp, body := h.post(t, oauthhandler.TokenPath, url.Values{"grant_type": {"password"}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, "unsupported_grant_type", body["error"])

	resp, body = h.post(t, oauthhandler.TokenPath, url.Values{
		"grant_type": {"authorization_code"}, "code": {"nope"}, "code_verifier": {oauthVerifier},
		"client_id": {oauthdomain.BuiltinClientID}, "redirect_uri": {oauthRedirect},
	})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, oauthdomain.CodeInvalidGrant, body["error"])
	assert.NotEmpty(t, body["error_description"])

	resp, _ = h.post(t, oauthhandler.RevokePath, url.Values{"token": {"unknown"}})
	assert.Equal(t, http.StatusOK, resp.StatusCode, "revoking an unknown token is a success")
}

func TestOAuthHTTP_OffWithoutAPublicAddress(t *testing.T) {
	h := newOAuthHTTP(t, false)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)

	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/openid-configuration",
		"/.well-known/oauth-protected-resource",
		oauthhandler.AuthorizePath,
	} {
		resp, err := h.client.Get(h.srv.URL + path)
		require.NoError(t, err)
		_ = readAndClose(t, resp)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
	for _, path := range []string{oauthhandler.TokenPath, oauthhandler.RevokePath} {
		resp, _ := h.post(t, path, url.Values{"grant_type": {"refresh_token"}})
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
}

func TestOAuthHTTP_Throttle(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)

	fill := func(rule auth.ThrottleRule, key string) {
		exec(t, h.s, `
			INSERT INTO login_attempts (key, window_start, count) VALUES ($1, $2, $3)
			ON CONFLICT (key) DO UPDATE SET window_start = EXCLUDED.window_start, count = EXCLUDED.count`,
			rule.Name+":"+key, time.Now().UTC().Truncate(rule.Window), rule.Max)
	}

	fill(oauthhandler.TokenRule, auth.AddrAttemptKey(oauthLimiterKey, "127.0.0.1"))
	resp, body := h.post(t, oauthhandler.TokenPath, url.Values{"grant_type": {"refresh_token"}})
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "%v", body)
	assert.NotEmpty(t, resp.Header.Get("Retry-After"))

	fill(oauthhandler.RevokeRule, auth.AddrAttemptKey(oauthLimiterKey, "127.0.0.1"))
	resp, _ = h.post(t, oauthhandler.RevokePath, url.Values{"token": {"x"}})
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)

	fill(oauthhandler.AuthorizeRule, "user:"+h.username)
	getResp, err := h.client.Get(h.authorizeURL(nil))
	require.NoError(t, err)
	_ = readAndClose(t, getResp)
	assert.Equal(t, http.StatusTooManyRequests, getResp.StatusCode)
	assert.NotEmpty(t, getResp.Header.Get("Retry-After"))
}

func TestOAuth_SchemaKeepsKeysAndConnectionsApart(t *testing.T) {
	f := newOAuthFixture(t)
	_, err := pool(t, f.s).Pool().Exec(context.Background(), `
		INSERT INTO api_tokens (user_id, token, name, prefix, slug, origin)
		VALUES ($1, 'h-oauth', 'x', 'tlsc_at_', 'half-made', 'oauth')`, f.user.ID)
	require.Error(t, err, "a connection row needs every OAuth column")
	assert.Contains(t, err.Error(), "api_tokens_origin_fields")

	_, err = pool(t, f.s).Pool().Exec(context.Background(), `
		INSERT INTO api_tokens (user_id, token, name, prefix, slug, client_id)
		VALUES ($1, 'h-key', 'x', 'tlsc_', 'key-with-client', 'telescope-mcp')`, f.user.ID)
	require.Error(t, err, "a key carries no OAuth column")
	assert.Contains(t, err.Error(), "api_tokens_origin_fields")
}

func (f *oauthFixture) resetPassword(t *testing.T) {
	t.Helper()
	hash := testutil.PasswordHash(t, "a-new-strong-password-1")
	require.NoError(t, users.SetPasswordBySystem(context.Background(), f.s, testutil.AuditRecorder(), f.user, hash, true, "recovery"))
}

func TestOAuth_PasswordResetDropsWhatWasApproved(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	existing := f.connect(t, nil)
	code := f.code(t, nil)
	pending := f.request(t)

	f.resetPassword(t)

	assert.ErrorIs(t, f.check(existing.AccessToken), auth.ErrTokenUnknown)
	_, err := f.refresh(existing.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	_, err = f.svc.Exchange(ctx, exchangeInput(code))
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	_, _, err = f.svc.Approve(ctx, f.caller, pending, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "a request from before the reset cannot be approved")
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID))
}

func TestOAuth_NewInviteDropsWhatWasApproved(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	existing := f.connect(t, nil)
	code := f.code(t, nil)

	require.NoError(t, f.s.SetUserInvite(ctx, f.user.ID, common.HashSecret("invite"), time.Now().Add(time.Hour)))

	assert.ErrorIs(t, f.check(existing.AccessToken), auth.ErrTokenUnknown)
	_, err := f.svc.Exchange(ctx, exchangeInput(code))
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID))
}

func TestOAuth_ExchangeRacingAPasswordReset(t *testing.T) {
	for range 10 {
		f := newOAuthFixture(t)
		code := f.code(t, nil)

		var wg sync.WaitGroup
		var tokens oauthdomain.Tokens
		var exchangeErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			tokens, exchangeErr = f.svc.Exchange(context.Background(), exchangeInput(code))
		}()
		go func() {
			defer wg.Done()
			f.resetPassword(t)
		}()
		wg.Wait()

		if exchangeErr != nil {
			requireOAuthError(t, exchangeErr, oauthdomain.CodeInvalidGrant)
		} else {
			assert.ErrorIs(t, f.check(tokens.AccessToken), auth.ErrTokenUnknown)
			_, err := f.refresh(tokens.RefreshToken)
			requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
		}
		assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID),
			"no connection outlives the reset")
	}
}

func TestOAuth_RevokeByARefreshTokenAlreadyRotated(t *testing.T) {
	f := newOAuthFixture(t)
	original := f.connect(t, nil)
	second, err := f.refresh(original.RefreshToken)
	require.NoError(t, err)
	third, err := f.refresh(second.RefreshToken)
	require.NoError(t, err)

	require.NoError(t, f.svc.Revoke(context.Background(), original.RefreshToken))

	assert.ErrorIs(t, f.check(third.AccessToken), auth.ErrTokenUnknown)
	_, err = f.refresh(third.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID))
}

func TestOAuthHTTP_RevokeByARefreshTokenAlreadyRotated(t *testing.T) {
	h := newOAuthHTTP(t, true)
	original := h.connect(t, nil)
	second, err := h.refresh(original.RefreshToken)
	require.NoError(t, err)

	resp, _ := h.post(t, oauthhandler.RevokePath, url.Values{"token": {original.RefreshToken}})
	require.Equal(t, http.StatusOK, resp.StatusCode)

	assert.ErrorIs(t, h.check(second.AccessToken), auth.ErrTokenUnknown)
	_, err = h.refresh(second.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

type commitPauseStore struct {
	store.Store
	once    sync.Once
	reached chan struct{}
	resume  chan struct{}
}

func (s *commitPauseStore) WithTx(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.WithTx(ctx, func(tx store.Store) error {
		err := fn(tx)
		s.once.Do(func() {
			close(s.reached)
			<-s.resume
		})
		return err
	})
}

func TestOAuth_CodeShownAgainDuringTheIssueRevokesIt(t *testing.T) {
	f := newOAuthFixture(t)
	code := f.code(t, nil)
	paused := &commitPauseStore{Store: f.s, reached: make(chan struct{}), resume: make(chan struct{})}
	slow := newOAuthService(paused)

	type result struct {
		tokens oauthdomain.Tokens
		err    error
	}
	first, second := make(chan result, 1), make(chan result, 1)
	go func() {
		tokens, err := slow.Exchange(context.Background(), exchangeInput(code))
		first <- result{tokens, err}
	}()
	select {
	case <-paused.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the first exchange never got to its commit")
	}
	go func() {
		tokens, err := f.svc.Exchange(context.Background(), exchangeInput(code))
		second <- result{tokens, err}
	}()
	select {
	case <-second:
		t.Fatal("the second exchange did not wait for the first")
	case <-time.After(300 * time.Millisecond):
	}
	close(paused.resume)

	one, two := <-first, <-second
	require.NoError(t, one.err)
	requireOAuthError(t, two.err, oauthdomain.CodeInvalidGrant)
	assert.ErrorIs(t, f.check(one.tokens.AccessToken), auth.ErrTokenUnknown, "the replay revokes what the code made")
	_, err := f.refresh(one.tokens.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func TestOAuth_TwoExchangesAtOnce_NothingSurvives(t *testing.T) {
	f := newOAuthFixture(t)
	code := f.code(t, nil)

	const n = 8
	var wg sync.WaitGroup
	tokens := make([]oauthdomain.Tokens, n)
	results := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			tokens[i], results[i] = f.svc.Exchange(context.Background(), exchangeInput(code))
		}()
	}
	close(start)
	wg.Wait()

	passed := 0
	for i, err := range results {
		if err != nil {
			requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
			continue
		}
		passed++
		assert.ErrorIs(t, f.check(tokens[i].AccessToken), auth.ErrTokenUnknown)
	}
	assert.Equal(t, 1, passed, "one exchange gets the pair")
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID),
		"and the replays take it away")
}

func TestOAuth_OldRefreshIsRememberedWhileTheConnectionLives(t *testing.T) {
	f := newOAuthFixture(t)
	original := f.connect(t, nil)
	next, err := f.refresh(original.RefreshToken)
	require.NoError(t, err)
	exec(t, f.s, `UPDATE oauth_refresh_generations SET used_at = now() - interval '400 days' WHERE hash = $1`,
		common.HashSecret(original.RefreshToken))
	current, err := f.refresh(next.RefreshToken)
	require.NoError(t, err)
	require.Equal(t, int64(2), countRows(t, f.s, `
		SELECT count(*) FROM oauth_refresh_generations g
		JOIN api_tokens t ON t.id = g.token_id WHERE t.user_id = $1`, f.user.ID))

	_, err = f.refresh(original.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.ErrorIs(t, f.check(current.AccessToken), auth.ErrTokenUnknown)
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM oauth_refresh_generations WHERE hash = $1`,
		common.HashSecret(original.RefreshToken)), "the history goes with the connection")
}

func TestOAuth_DenyNeedsASession(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	id := f.request(t)

	byKey := f.caller
	byKey.Method = common.AuthMethodAPIToken
	_, err := f.svc.Deny(ctx, byKey, id)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	_, err = f.svc.Deny(ctx, f.caller, id)
	require.NoError(t, err, "the refused call left the request as it was")
}

func TestOAuth_RefreshNeedsTheResourceOfTheConnection(t *testing.T) {
	f := newOAuthFixture(t)
	tokens := f.connect(t, nil)

	moved := oauthdomain.NewService(f.s, oauthdomain.BuiltinClients(), apitokens.NewScopeResolver(f.s), testutil.AuditRecorder(), oauthdomain.Config{
		Issuer:     "https://other.example.com",
		Resource:   "https://other.example.com/mcp",
		AccessTTL:  time.Hour,
		RefreshTTL: 30 * 24 * time.Hour,
	})
	_, err := moved.Refresh(context.Background(), oauthdomain.RefreshInput{
		RefreshToken: tokens.RefreshToken, ClientID: oauthdomain.BuiltinClientID,
	})
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)

	_, err = f.refresh(tokens.RefreshToken)
	require.NoError(t, err, "the refused refresh did not spend the token")
}

type slugBlindStore struct {
	store.Store
	blind *atomic.Bool
}

func (s *slugBlindStore) WithTx(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.WithTx(ctx, func(tx store.Store) error {
		return fn(&slugBlindStore{Store: tx, blind: s.blind})
	})
}

func (s *slugBlindStore) APITokenSlugExists(ctx context.Context, userID int64, slug string) (bool, error) {
	if s.blind.CompareAndSwap(true, false) {
		return false, nil
	}
	return s.Store.APITokenSlugExists(ctx, userID, slug)
}

func TestOAuth_ASlugTakenMeanwhileDoesNotSpendTheCode(t *testing.T) {
	f := newOAuthFixture(t)
	first := f.connect(t, nil)
	code := f.code(t, nil)

	blind := &atomic.Bool{}
	blind.Store(true)
	svc := newOAuthService(&slugBlindStore{Store: f.s, blind: blind})
	second, err := svc.Exchange(context.Background(), exchangeInput(code))
	require.NoError(t, err)
	require.False(t, blind.Load(), "the first try met the taken slug")

	require.NoError(t, f.check(first.AccessToken))
	require.NoError(t, f.check(second.AccessToken))
	assert.Equal(t, int64(2), countRows(t, f.s, `SELECT count(DISTINCT slug) FROM api_tokens WHERE user_id = $1`, f.user.ID))
}

func TestOAuthHTTP_AParameterGivenTwiceIsRefused(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	h.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	for _, name := range []string{"client_id", "redirect_uri", "state", "code_challenge", "resource"} {
		resp, err := h.client.Get(h.authorizeURL(func(q url.Values) { q.Add(name, "second") }))
		require.NoError(t, err)
		body := readAndClose(t, resp)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, name)
		assert.Contains(t, string(body), name+" is given more than once")
	}
	assert.Zero(t, countRows(t, h.s, `SELECT count(*) FROM oauth_authorization_requests WHERE user_id = $1`, h.user.ID))

	tokens := h.connect(t, nil)
	resp, out := h.post(t, oauthhandler.TokenPath, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokens.RefreshToken, "tlsc_rt_other"},
		"client_id":     {oauthdomain.BuiltinClientID},
	})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, oauthdomain.CodeInvalidRequest, out["error"])
	resp, out = h.post(t, oauthhandler.RevokePath, url.Values{"token": {tokens.RefreshToken, tokens.AccessToken}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, oauthdomain.CodeInvalidRequest, out["error"])
	require.NoError(t, h.check(tokens.AccessToken), "a refused call changes nothing")
	_, err := h.refresh(tokens.RefreshToken)
	require.NoError(t, err)
}

func countRows(t *testing.T, s store.Store, query string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, pool(t, s).Pool().QueryRow(context.Background(), query, args...).Scan(&n))
	return n
}

func TestOAuth_RevokeWaitsOutARefreshAndStillEndsTheConnection(t *testing.T) {
	for name, pick := range map[string]func(oauthdomain.Tokens) string{
		"access":  func(tokens oauthdomain.Tokens) string { return tokens.AccessToken },
		"refresh": func(tokens oauthdomain.Tokens) string { return tokens.RefreshToken },
	} {
		t.Run(name, func(t *testing.T) {
			f := newOAuthFixture(t)
			ctx := context.Background()
			tokens := f.connect(t, nil)
			newAccess := common.OAuthAccessTokenPrefix + strings.Repeat("ab", 32)
			newRefresh := common.OAuthRefreshTokenPrefix + common.HashSecret(t.Name()+f.username)

			rotated, resume, rotateDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			go func() {
				rotateDone <- f.s.WithTx(ctx, func(tx store.Store) error {
					_, err := tx.RotateOAuthRefresh(ctx, store.RotateOAuthRefreshParams{
						OldRefreshHash: common.HashSecret(tokens.RefreshToken),
						ClientID:       oauthdomain.BuiltinClientID,
						AccessHash:     common.HashSecret(newAccess + f.username),
						Prefix:         common.APITokenDisplayPrefix(newAccess),
						RefreshHash:    common.HashSecret(newRefresh),
						Now:            time.Now().UTC(),
						AccessTTL:      time.Hour,
						RefreshTTL:     24 * time.Hour,
						Resource:       oauthResource,
					})
					close(rotated)
					<-resume
					return err
				})
			}()
			select {
			case <-rotated:
			case <-time.After(10 * time.Second):
				t.Fatal("the refresh never ran")
			}

			revokeDone := make(chan error, 1)
			go func() { revokeDone <- f.svc.Revoke(ctx, pick(tokens)) }()
			select {
			case <-revokeDone:
				t.Fatal("the revoke did not wait for the refresh")
			case <-time.After(300 * time.Millisecond):
			}
			close(resume)
			require.NoError(t, <-rotateDone)
			require.NoError(t, <-revokeDone)

			_, err := f.refresh(newRefresh)
			requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
			assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID),
				"the connection is gone, whatever the refresh wrote")
		})
	}
}

type oauthEnvelope struct {
	Result     bool            `json:"result"`
	Data       json.RawMessage `json:"data"`
	Errors     []string        `json:"errors"`
	Validation struct {
		Fields map[string]string `json:"fields"`
	} `json:"validation"`
}

func oauthCall(t *testing.T, srv *httptest.Server, client *http.Client, method, path string, body any) oauthEnvelope {
	t.Helper()
	var (
		resp *http.Response
		err  error
	)
	if method == http.MethodGet {
		resp, err = client.Get(srv.URL + path)
	} else {
		resp, err = mutateJSON(t, srv, client, method, path, body)
	}
	require.NoError(t, err)
	raw := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", raw)
	var env oauthEnvelope
	require.NoError(t, json.Unmarshal(raw, &env), "%s", raw)
	return env
}

func (h *oauthHTTP) openRequest(t *testing.T) string {
	t.Helper()
	resp, err := h.client.Get(h.authorizeURL(nil))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	consent, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	return consent.Query().Get("request")
}

func TestOAuthHTTP_ConsentIsDecidedUnderTheSession(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	id := h.openRequest(t)
	base := "/ui/v1/oauth/requests/" + id

	shown := oauthCall(t, h.srv, h.client, http.MethodGet, base, nil)
	require.True(t, shown.Result, "%v", shown.Errors)
	var consent struct {
		Request struct {
			RedirectURI string `json:"redirect_uri"`
			Builtin     bool   `json:"builtin"`
		} `json:"request"`
		Sets []struct {
			Name        string `json:"name"`
			Permissions []struct {
				Kind        string `json:"kind"`
				Name        string `json:"name"`
				Description string `json:"description"`
				Dangerous   bool   `json:"dangerous"`
				Optional    bool   `json:"optional"`
			} `json:"permissions"`
		} `json:"sets"`
		ManageMaxTTLSeconds int64 `json:"manage_max_ttl_seconds"`
	}
	require.NoError(t, json.Unmarshal(shown.Data, &consent))
	assert.Equal(t, oauthRedirect, consent.Request.RedirectURI)
	assert.True(t, consent.Request.Builtin)
	require.Len(t, consent.Sets, 2)
	assert.Equal(t, int64(7*24*3600), consent.ManageMaxTTLSeconds)
	marked := map[string]string{}
	for _, p := range consent.Sets[1].Permissions {
		assert.NotEmpty(t, p.Description)
		switch {
		case p.Dangerous && p.Optional:
			marked[p.Name] = "dangerous, optional"
		case p.Dangerous:
			marked[p.Name] = "dangerous"
		}
	}
	assert.Equal(t, map[string]string{"edit": "dangerous", "raw_query": "dangerous, optional"}, marked)

	stranger := newOAuthFixture(t)
	other := newCookieClient(t)
	loginAsUser(t, h.srv, other, stranger.username, oauthPassword)
	assert.False(t, oauthCall(t, h.srv, other, http.MethodGet, base, nil).Result, "another user does not see the request")
	assert.False(t, oauthCall(t, h.srv, other, http.MethodPost, base+"/approve", map[string]any{"set": "explore"}).Result)
	assert.False(t, oauthCall(t, h.srv, other, http.MethodPost, base+"/deny", nil).Result)

	raw, err := json.Marshal(map[string]any{"set": "explore"})
	require.NoError(t, err)
	resp, err := h.client.Post(h.srv.URL+base+"/approve", "application/json", bytes.NewReader(raw))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "no CSRF token, no decision")

	refused := oauthCall(t, h.srv, h.client, http.MethodPost, base+"/approve", map[string]any{"set": "manage"})
	assert.Equal(t, "null", string(refused.Data), "a refused choice gives no address to return to")
	assert.Contains(t, refused.Validation.Fields, "until")

	approved := oauthCall(t, h.srv, h.client, http.MethodPost, base+"/approve", map[string]any{
		"set":     "explore",
		"scopes":  []map[string]any{{"kind": "global", "permissions": []string{"global_create_user"}}},
		"mode":    "full",
		"user_id": stranger.user.ID,
	})
	require.True(t, approved.Result, "%v", approved.Errors)
	var decided struct {
		Redirect string `json:"redirect"`
	}
	require.NoError(t, json.Unmarshal(approved.Data, &decided))
	q := queryOf(t, decided.Redirect)
	assert.Equal(t, oauthIssuer, q.Get("iss"))
	assert.Equal(t, "st-1", q.Get("state"))

	assert.False(t, oauthCall(t, h.srv, h.client, http.MethodPost, base+"/approve", map[string]any{"set": "explore"}).Result,
		"a request is decided once")
	assert.False(t, oauthCall(t, h.srv, h.client, http.MethodGet, base, nil).Result)

	_, err = h.svc.Exchange(context.Background(), exchangeInput(q.Get("code")))
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"source": {"read", "use"}}, h.scopes(t), "fields the form does not have change nothing")
	assert.Zero(t, countRows(t, h.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, stranger.user.ID))
}

func TestOAuthHTTP_DenyReturnsToTheClient(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	id := h.openRequest(t)

	denied := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/requests/"+id+"/deny", nil)
	require.True(t, denied.Result, "%v", denied.Errors)
	var decided struct {
		Redirect string `json:"redirect"`
	}
	require.NoError(t, json.Unmarshal(denied.Data, &decided))
	assert.Equal(t, oauthdomain.CodeAccessDenied, queryOf(t, decided.Redirect).Get("error"))
	assert.True(t, strings.HasPrefix(decided.Redirect, oauthRedirect))
}

func TestOAuthHTTP_ConsentPageCannotBeFramed(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	resp, err := h.client.Get(h.srv.URL + oauthhandler.ConsentPath + "?request=abc")
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, "frame-ancestors 'none'", resp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, "DENY", resp.Header.Get("X-Frame-Options"))
}

func TestOAuthHTTP_NoSpellingOfTheConsentPathCanBeFramed(t *testing.T) {
	f := newOAuthFixture(t)
	engine := testutil.NewRouterWithRoutes(t, f.s, oauthhandler.NewHandler(oauthhandler.Options{
		Service:  f.svc,
		Issuer:   oauthIssuer,
		Resource: oauthResource,
		Throttle: auth.NewThrottle(f.s, oauthLimiterKey),
		Logger:   testutil.SilentLogger(),
	}))
	const portal = "https://portal.example.com"
	srv := httptest.NewServer(web.FrameAncestors([]string{portal}, engine))
	t.Cleanup(srv.Close)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, f.username, oauthPassword)

	get := func(path string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		require.NoError(t, err)
		req.URL.Opaque = "//" + req.URL.Host + path
		resp, err := client.Do(req)
		require.NoError(t, err)
		_ = readAndClose(t, resp)
		return resp
	}

	for _, path := range []string{
		"/oauth/consent?request=abc",
		"/oauth/consent/?request=abc",
		"/oauth/consent///?request=abc",
		"//oauth//consent?request=abc",
		"/OAUTH/consent?request=abc",
		"/oauth/CONSENT/?request=abc",
		"/Oauth/Consent",
		"/oauth/%63onsent?request=abc",
		"/%6Fauth/consent/",
		"/oauth%2Fconsent",
		"/telescope/oauth/consent",
	} {
		resp := get(path)
		assert.Equal(t, "frame-ancestors 'none'", resp.Header.Get("Content-Security-Policy"), path)
		assert.Equal(t, "DENY", resp.Header.Get("X-Frame-Options"), path)
		assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), path)
	}

	for _, path := range []string{"/", "/sources", "/oauth", "/oauth/consent/more", "/oauth-consent"} {
		resp := get(path)
		assert.Equal(t, "frame-ancestors "+portal, resp.Header.Get("Content-Security-Policy"), path)
		assert.Empty(t, resp.Header.Get("X-Frame-Options"), path)
	}
}

func TestOAuthHTTP_ConnectionsAreListedAndRevoked(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	tokens := h.connect(t, nil)
	stranger := newOAuthFixture(t)
	theirs := stranger.connect(t, nil)

	listed := oauthCall(t, h.srv, h.client, http.MethodGet, "/ui/v1/oauth/connections", nil)
	require.True(t, listed.Result, "%v", listed.Errors)
	var page struct {
		Items []struct {
			Slug   string `json:"slug"`
			Set    string `json:"set"`
			Scopes []struct {
				Kind        string   `json:"kind"`
				Permissions []string `json:"permissions"`
			} `json:"scopes"`
		} `json:"items"`
		Total int `json:"total"`
	}
	require.NoError(t, json.Unmarshal(listed.Data, &page))
	list := page.Items
	require.Len(t, list, 1, "only the user's own connections")
	assert.Equal(t, "explore", list[0].Set)
	assert.NotContains(t, string(listed.Data), "tlsc_", "no secret, not even a prefix of one, is needed here")

	var theirSlug string
	require.NoError(t, pool(t, h.s).Pool().QueryRow(context.Background(),
		`SELECT slug FROM api_tokens WHERE user_id = $1`, stranger.user.ID).Scan(&theirSlug))
	exec(t, h.s, `UPDATE api_tokens SET slug = 'not-mine' WHERE user_id = $1`, stranger.user.ID)
	assert.False(t, oauthCall(t, h.srv, h.client, http.MethodDelete, "/ui/v1/oauth/connections/not-mine", nil).Result)
	require.NoError(t, stranger.check(theirs.AccessToken))

	resp, err := h.client.Do(mustRequest(t, http.MethodDelete, h.srv.URL+"/ui/v1/oauth/connections/"+list[0].Slug))
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "no CSRF token, no revoke")
	require.NoError(t, h.check(tokens.AccessToken))

	require.True(t, oauthCall(t, h.srv, h.client, http.MethodDelete, "/ui/v1/oauth/connections/"+list[0].Slug, nil).Result)
	assert.ErrorIs(t, h.check(tokens.AccessToken), auth.ErrTokenUnknown)
	_, err = h.refresh(tokens.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func mustRequest(t *testing.T, method, target string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	require.NoError(t, err)
	return req
}

func TestOAuthHTTP_ConsentRoutesNeedASessionAndOAuthOn(t *testing.T) {
	h := newOAuthHTTP(t, true)
	for _, path := range []string{"/ui/v1/oauth/connections", "/ui/v1/oauth/requests/abc"} {
		resp, err := newCookieClient(t).Get(h.srv.URL + path)
		require.NoError(t, err)
		_ = readAndClose(t, resp)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, path)
	}
	tokens := h.connect(t, nil)
	req := mustRequest(t, http.MethodGet, h.srv.URL+"/ui/v1/oauth/connections")
	req.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "a connection cannot list or revoke connections")

	off := newOAuthHTTP(t, false)
	loginAsUser(t, off.srv, off.client, off.username, oauthPassword)
	answer := oauthCall(t, off.srv, off.client, http.MethodGet, "/ui/v1/oauth/connections", nil)
	assert.False(t, answer.Result)
	assert.Contains(t, strings.Join(answer.Errors, " "), "is off")
}

const (
	documentClientID       = "https://client.example/oauth/client.json"
	documentClientRedirect = "https://client.example/callback"
)

type fakeClients struct {
	lookups atomic.Int64
	client  oauthdomain.Client
	err     error
}

func (c *fakeClients) Lookup(ctx context.Context, id string) (oauthdomain.Client, error) {
	if id == oauthdomain.BuiltinClientID {
		return oauthdomain.BuiltinClients().Lookup(ctx, id)
	}
	c.lookups.Add(1)
	if c.err != nil {
		return oauthdomain.Client{}, c.err
	}
	if id != c.client.ID {
		return oauthdomain.Client{}, oauthdomain.ErrUnknownClient
	}
	return c.client, nil
}

func newDocumentClientFixture(t *testing.T) (*oauthFixture, *fakeClients) {
	t.Helper()
	f := newOAuthFixture(t)
	clients := &fakeClients{client: oauthdomain.Client{
		ID:           documentClientID,
		Name:         "Example Client",
		RedirectURIs: []string{documentClientRedirect, "http://127.0.0.1/callback"},
	}}
	f.svc = newOAuthServiceWith(f.s, clients)
	return f, clients
}

func documentAuthorizeInput() oauthdomain.AuthorizeInput {
	in := authorizeInput()
	in.ClientID, in.RedirectURI = documentClientID, documentClientRedirect
	return in
}

func (f *oauthFixture) clientRefusals(t *testing.T) []string {
	t.Helper()
	rows, err := pool(t, f.s).Pool().Query(context.Background(), `
		SELECT outcome || ' / ' || reason || ' / ' || (details->>'client') FROM audit_events
		WHERE target_kind = 'user' AND target_id = $1 AND action = 'user.mcp_client.refuse'
		ORDER BY id`, f.user.ID)
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		out = append(out, line)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestOAuth_DocumentClient_TheWholeFlowUsesOneLookup(t *testing.T) {
	f, clients := newDocumentClientFixture(t)
	ctx := context.Background()

	req, err := f.svc.Authorize(ctx, f.caller, documentAuthorizeInput())
	require.NoError(t, err)
	assert.Equal(t, "Example Client", req.ClientName)

	clients.client.Name = "Renamed After The Request"
	consent, err := f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.False(t, consent.Builtin)
	assert.Equal(t, documentClientID, consent.Request.ClientID)
	assert.Equal(t, "Example Client", consent.Request.ClientName, "the screen shows the name the request was stored with")
	assert.Equal(t, documentClientRedirect, consent.Request.RedirectURI)

	location, errs, err := f.svc.Approve(ctx, f.caller, req.ID, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	require.NoError(t, err)
	require.Empty(t, errs)
	assert.True(t, strings.HasPrefix(location, documentClientRedirect+"?"), location)

	clients.err = &oauthdomain.DocumentError{Reason: "the document is gone"}
	tokens, err := f.svc.Exchange(ctx, oauthdomain.ExchangeInput{
		Code:         queryOf(t, location).Get("code"),
		CodeVerifier: oauthVerifier,
		ClientID:     documentClientID,
		RedirectURI:  documentClientRedirect,
	})
	require.NoError(t, err, "the exchange does not read the document again")
	require.NoError(t, f.check(tokens.AccessToken))
	assert.EqualValues(t, 1, clients.lookups.Load(), "only /oauth/authorize looks the client up")

	list, err := f.svc.Connections(ctx, f.caller, oauthdomain.ListQuery{})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, "Example Client", list.Items[0].Name)
	assert.Equal(t, documentClientID, list.Items[0].ClientID)
	assert.False(t, list.Items[0].Builtin)

	_, err = f.refresh(tokens.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.EqualValues(t, 1, clients.lookups.Load(), "a refresh does not read the document")
	refreshed, err := f.svc.Refresh(ctx, oauthdomain.RefreshInput{RefreshToken: tokens.RefreshToken, ClientID: documentClientID, Resource: oauthResource})
	require.NoError(t, err, "the refresh is bound to the client of the connection")
	require.NoError(t, f.check(refreshed.AccessToken))
}

func TestOAuth_DocumentClient_ARefusedDocumentIsAudited(t *testing.T) {
	f, clients := newDocumentClientFixture(t)
	ctx := context.Background()
	clients.err = &oauthdomain.DocumentError{Reason: "the host of the document is not at a public address"}

	_, err := f.svc.Authorize(ctx, f.caller, documentAuthorizeInput())
	var clientErr *oauthdomain.ClientError
	require.ErrorAs(t, err, &clientErr, "a refused client gets a page, never a redirect")
	assert.Equal(t, "the host of the document is not at a public address", clientErr.Description)
	assert.Equal(t, []string{
		"denied / the host of the document is not at a public address / " + documentClientID,
	}, f.clientRefusals(t))
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM oauth_authorization_requests WHERE user_id = $1`, f.user.ID))

	clients.err = oauthdomain.ErrClientsBusy
	_, err = f.svc.Authorize(ctx, f.caller, documentAuthorizeInput())
	require.ErrorAs(t, err, &clientErr)
	assert.Len(t, f.clientRefusals(t), 1, "a busy server is not a refusal of the client")
}

func TestOAuth_DocumentClient_RedirectMustBeInTheDocument(t *testing.T) {
	f, _ := newDocumentClientFixture(t)
	ctx := context.Background()

	for _, redirect := range []string{
		"https://evil.example/callback",
		"https://client.example/callback/",
		"https://client.example/callback?x=1",
		"http://localhost:5000/callback",
		"javascript:alert(1)",
	} {
		in := documentAuthorizeInput()
		in.RedirectURI = redirect
		_, err := f.svc.Authorize(ctx, f.caller, in)
		var clientErr *oauthdomain.ClientError
		require.ErrorAs(t, err, &clientErr, redirect)
	}
	refusals := f.clientRefusals(t)
	require.Len(t, refusals, 5)
	assert.Equal(t, "denied / redirect_uri is not in the document of the client / "+documentClientID, refusals[0])

	in := documentAuthorizeInput()
	in.RedirectURI = "http://127.0.0.1:40123/callback"
	_, err := f.svc.Authorize(ctx, f.caller, in)
	require.NoError(t, err, "a loopback redirect of the document may use any port")

	builtin := authorizeInput()
	builtin.RedirectURI = "https://evil.example/callback"
	_, err = f.svc.Authorize(ctx, f.caller, builtin)
	require.Error(t, err)
	assert.Len(t, f.clientRefusals(t), 5, "the built-in client has no document to refuse")
}

func TestOAuth_DocumentClient_OnlyASessionUserCausesAFetch(t *testing.T) {
	f, clients := newDocumentClientFixture(t)
	byKey := f.caller
	byKey.Method = common.AuthMethodAPIToken

	_, err := f.svc.Authorize(context.Background(), byKey, documentAuthorizeInput())
	var clientErr *oauthdomain.ClientError
	require.ErrorAs(t, err, &clientErr)
	assert.Zero(t, clients.lookups.Load())
	assert.Empty(t, f.clientRefusals(t))
}

func TestOAuth_DocumentClient_UnknownWhenDocumentsAreOff(t *testing.T) {
	f := newOAuthFixture(t)
	_, err := f.svc.Authorize(context.Background(), f.caller, documentAuthorizeInput())
	var clientErr *oauthdomain.ClientError
	require.ErrorAs(t, err, &clientErr)
	assert.Equal(t, "unknown client_id", clientErr.Description)
	assert.Empty(t, f.clientRefusals(t))
}

func TestOAuthHTTP_MetadataSaysWhenDocumentsAreOn(t *testing.T) {
	f := newOAuthFixture(t)
	srv, _ := testutil.NewServer(t, testutil.NewRouterWithRoutes(t, f.s, oauthhandler.NewHandler(oauthhandler.Options{
		Service:         f.svc,
		Issuer:          oauthIssuer,
		Resource:        oauthResource,
		Throttle:        auth.NewThrottle(f.s, oauthLimiterKey),
		Logger:          testutil.SilentLogger(),
		ClientDocuments: true,
	})))
	resp, err := http.Get(srv.URL + "/.well-known/oauth-authorization-server")
	require.NoError(t, err)
	var meta map[string]any
	require.NoError(t, json.Unmarshal(readAndClose(t, resp), &meta))
	assert.Equal(t, true, meta["client_id_metadata_document_supported"])
}
