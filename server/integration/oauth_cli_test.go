package integration

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func cliAuthorizeInput() oauthdomain.AuthorizeInput {
	in := authorizeInput()
	in.ClientID = oauthdomain.CLIClientID
	in.Resource = testutil.OAuthGRPCResource
	return in
}

func (f *oauthFixture) signIn(t *testing.T, client string, grant oauthdomain.Grant) oauthdomain.Tokens {
	t.Helper()
	ctx := context.Background()
	in := authorizeInput()
	if client == oauthdomain.CLIClientID {
		in = cliAuthorizeInput()
	}
	req, err := f.svc.Authorize(ctx, f.caller, in)
	require.NoError(t, err)
	location, errs, err := f.svc.Approve(ctx, f.caller, req.ID, grant)
	require.NoError(t, err)
	require.Empty(t, errs)
	ex := exchangeInput(queryOf(t, location).Get("code"))
	ex.ClientID = client
	tokens, err := f.svc.Exchange(ctx, ex)
	require.NoError(t, err)
	return tokens
}

func (f *oauthFixture) cliRefresh(svc oauthdomain.Service, token string) (oauthdomain.Tokens, error) {
	return svc.Refresh(context.Background(), oauthdomain.RefreshInput{RefreshToken: token, ClientID: oauthdomain.CLIClientID})
}

func grpcAs(token string) context.Context {
	return testutil.WithBearer(context.Background(), token)
}

func TestOAuthCLI_ASignInIsForTheGRPCAPIOnly(t *testing.T) {
	f := newOAuthFixture(t)
	g := testutil.NewGRPC(t, f.s)
	identity := telescopev1.NewIdentityServiceClient(g.Conn)

	cli := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	who, err := identity.WhoAmi(grpcAs(cli.AccessToken), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err, "a sign-in of telescopectl works on the gRPC API")
	assert.Equal(t, f.username, who.GetName())
	assert.Contains(t, who.GetPermissions(), rbac.PermManageOwnTokens, "every permission of the user, as a session")
	_, err = auth.AuthenticateOAuthToken(context.Background(), f.s, testutil.SilentLogger(), cli.AccessToken, oauthResource)
	assert.ErrorIs(t, err, auth.ErrTokenAudience, "a sign-in of telescopectl does not work on /mcp")
	assert.Equal(t, telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL, who.GetOauthGrantSet())
	require.NotEmpty(t, who.GetOauthGrant())
	errs, err := f.svc.UpdateConnectionWith(context.Background(), f.caller, who.GetOauthGrant(), func(g oauthdomain.Grant) oauthdomain.Grant {
		g.Set = oauthdomain.SetExplore
		return g
	})
	require.NoError(t, err)
	require.Empty(t, errs)
	who, err = identity.WhoAmi(grpcAs(cli.AccessToken), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_EXPLORE, who.GetOauthGrantSet(), "a change of the grant shows at once")

	mcp := f.signIn(t, oauthdomain.BuiltinClientID, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	_, err = identity.WhoAmi(grpcAs(mcp.AccessToken), &telescopev1.WhoAmiRequest{})
	assert.Equal(t, codes.Unauthenticated, status.Code(err), "a token of an MCP client does not work on the gRPC API")
	require.NoError(t, f.check(mcp.AccessToken))

	ctx := context.Background()
	wrong := cliAuthorizeInput()
	wrong.Resource = oauthResource
	_, err = f.svc.Authorize(ctx, f.caller, wrong)
	requireRedirectError(t, err, oauthdomain.CodeInvalidTarget)
	wrong = authorizeInput()
	wrong.Resource = testutil.OAuthGRPCResource
	_, err = f.svc.Authorize(ctx, f.caller, wrong)
	requireRedirectError(t, err, oauthdomain.CodeInvalidTarget)

	key := issueToken(t, f.s, f.user.ID, store.APITokenModeFull, nil)
	_, err = auth.AuthenticateOAuthToken(ctx, f.s, testutil.SilentLogger(), key, testutil.OAuthGRPCResource)
	assert.ErrorIs(t, err, auth.ErrTokenMalformed)
}

func requireRedirectError(t *testing.T, err error, code string) {
	t.Helper()
	var refused *oauthdomain.RedirectError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, code, refused.Code)
}

func TestOAuthCLI_NoSignInWithoutAGRPCAddress(t *testing.T) {
	f := newOAuthFixture(t)
	cfg := testutil.OAuthConfig()
	cfg.GRPCResource = ""
	svc := oauthdomain.NewService(f.s, oauthdomain.BuiltinClients(), apitokens.NewScopeResolver(f.s), testutil.AuditRecorder(), cfg)
	in := cliAuthorizeInput()
	in.Resource = ""
	_, err := svc.Authorize(context.Background(), f.caller, in)
	var refused *oauthdomain.RedirectError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, oauthdomain.CodeInvalidTarget, refused.Code)
	assert.Contains(t, refused.Description, "grpc.public_url")
}

func TestOAuthCLI_EveryPermissionIsForTelescopectlOnly(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()

	req, err := f.svc.Authorize(ctx, f.caller, authorizeInput())
	require.NoError(t, err)
	consent, err := f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.False(t, consent.CLI)
	assert.Equal(t, []string{oauthdomain.SetExplore, oauthdomain.SetManage}, setNames(consent.Sets))
	_, errs, err := f.svc.Approve(ctx, f.caller, req.ID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	require.NoError(t, err)
	assert.Contains(t, errs, "set", "an MCP client never gets every permission of its user")

	req, err = f.svc.Authorize(ctx, f.caller, cliAuthorizeInput())
	require.NoError(t, err)
	consent, err = f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.True(t, consent.CLI)
	assert.True(t, consent.Builtin)
	assert.Equal(t, []string{oauthdomain.SetExplore, oauthdomain.SetFull}, setNames(consent.Sets))
	_, errs, err = f.svc.Approve(ctx, f.caller, req.ID, oauthdomain.Grant{Set: oauthdomain.SetManage, Until: in(time.Hour)})
	require.NoError(t, err)
	assert.Contains(t, errs, "set", "telescopectl takes explore or full")

	f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	assert.Equal(t, int64(1), countRows(t, f.s, `
		SELECT count(*) FROM api_tokens t
		WHERE t.user_id = $1 AND t.mode = 'full' AND t.grant_set = 'full' AND t.client_id = 'telescopectl'
			AND NOT EXISTS (SELECT 1 FROM api_token_scopes s WHERE s.token_id = t.id)`, f.user.ID))
	f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	assert.Equal(t, int64(1), countRows(t, f.s,
		`SELECT count(*) FROM api_tokens WHERE user_id = $1 AND mode = 'scoped' AND grant_set = 'explore' AND client_id = 'telescopectl'`, f.user.ID))

	_, err = f.s.CreateOAuthConnection(ctx, store.CreateOAuthConnectionParams{
		UserID: f.user.ID, Slug: "bad-mode", Name: "x", AccessHash: "a-hash", Prefix: "p", RefreshHash: "r-hash",
		ClientID: oauthdomain.BuiltinClientID, Resource: oauthResource, Now: time.Now(),
		AccessExpiresAt: time.Now().Add(time.Hour), RefreshExpiresAt: time.Now().Add(time.Hour),
		Mode: store.APITokenModeFull, GrantSet: oauthdomain.SetExplore,
	})
	assert.Error(t, err, "the database refuses a full grant whose set is not full")
}

func setNames(sets []oauthdomain.SetInfo) []string {
	out := make([]string, len(sets))
	for i, s := range sets {
		out[i] = s.Name
	}
	return out
}

func TestOAuthCLI_TheNameComesFromTheCLI(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()

	in := cliAuthorizeInput()
	in.GrantName = "  telescopectl @ laptop  "
	req, err := f.svc.Authorize(ctx, f.caller, in)
	require.NoError(t, err)
	consent, err := f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.Equal(t, "telescopectl @ laptop", consent.Request.NameHint)

	in.GrantName = "bad\u0007name"
	req, err = f.svc.Authorize(ctx, f.caller, in)
	require.NoError(t, err)
	consent, err = f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.Empty(t, consent.Request.NameHint, "a name that cannot be shown is dropped")

	mcp := authorizeInput()
	mcp.GrantName = "Official Telescope"
	req, err = f.svc.Authorize(ctx, f.caller, mcp)
	require.NoError(t, err)
	consent, err = f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.Empty(t, consent.Request.NameHint, "only telescopectl names its sign-in")

	f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Name: "telescopectl @ ci", Set: oauthdomain.SetExplore})
	all, err := f.svc.AllConnections(ctx, f.caller)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "telescopectl @ ci", all[0].Name)
	assert.True(t, all[0].CLI)
}

func TestOAuthCLI_SignInsHaveTheirOwnAuditActions(t *testing.T) {
	f := newOAuthFixture(t)
	g := testutil.NewGRPC(t, f.s)
	grants := telescopev1.NewOAuthGrantServiceClient(g.Conn)

	cli := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Name: "cli", Set: oauthdomain.SetFull})
	f.signIn(t, oauthdomain.BuiltinClientID, oauthdomain.Grant{Name: "mcp", Set: oauthdomain.SetExplore})
	list, err := grants.ListOAuthGrants(grpcAs(cli.AccessToken), &telescopev1.ListOAuthGrantsRequest{
		Filter: `client_kind = "OAUTH_CLIENT_KIND_CLI"`,
	})
	require.NoError(t, err)
	require.Len(t, list.GetOauthGrants(), 1)
	slug := list.GetOauthGrants()[0].GetSlug()
	_, err = grants.UpdateOAuthGrant(grpcAs(cli.AccessToken), &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slug, Name: "renamed"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	_, err = grants.DeleteOAuthGrant(grpcAs(cli.AccessToken), &telescopev1.DeleteOAuthGrantRequest{Slug: slug})
	require.NoError(t, err)

	audited := f.audited(t)
	for _, action := range []string{"user.cli_login.approve", "user.cli_login.create", "user.cli_login.update", "user.cli_login.revoke / revoked by the user"} {
		assert.Contains(t, audited, action)
	}
	assert.Contains(t, audited, "user.mcp_connection.create")
	assert.NotContains(t, audited, "user.mcp_connection.update")
	assert.NotContains(t, audited, "user.mcp_connection.revoke")
}

func TestOAuthGrants_WhoManagesThem(t *testing.T) {
	f := newOAuthFixture(t)
	g := testutil.NewGRPC(t, f.s)
	grants := telescopev1.NewOAuthGrantServiceClient(g.Conn)
	other := newOAuthFixture(t)

	readOnly := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Name: "read only", Set: oauthdomain.SetExplore})
	full := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Name: "full", Set: oauthdomain.SetFull})
	mcp := f.signIn(t, oauthdomain.BuiltinClientID, oauthdomain.Grant{Name: "mcp", Set: oauthdomain.SetExplore})
	theirs := other.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Name: "theirs", Set: oauthdomain.SetFull})
	slugOf := map[string]string{}
	all, err := f.svc.AllConnections(context.Background(), f.caller)
	require.NoError(t, err)
	for _, c := range all {
		slugOf[c.Name] = c.Slug
	}
	theirAll, err := other.svc.AllConnections(context.Background(), other.caller)
	require.NoError(t, err)
	require.Len(t, theirAll, 1)
	theirSlug := theirAll[0].Slug

	fullKey := issueToken(t, f.s, f.user.ID, store.APITokenModeFull, nil)
	scopedKey := issueToken(t, f.s, f.user.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermManageOwnTokens}})
	plainKey := issueToken(t, f.s, f.user.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindSource, Permissions: []string{rbac.PermSourceRead}})

	for name, token := range map[string]string{
		"a read-only sign-in, which also tries to grow and to end itself": readOnly.AccessToken,
		"an MCP connection, which the gRPC API does not take":             mcp.AccessToken,
		"a scoped key without manage_own_tokens":                          plainKey,
	} {
		ctx := grpcAs(token)
		_, err := grants.ListOAuthGrants(ctx, &telescopev1.ListOAuthGrantsRequest{})
		assert.Contains(t, []codes.Code{codes.PermissionDenied, codes.Unauthenticated}, status.Code(err), name)
		_, err = grants.UpdateOAuthGrant(ctx, &telescopev1.UpdateOAuthGrantRequest{
			OauthGrant: &telescopev1.OAuthGrant{Slug: slugOf["read only"], Set: telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"set"}},
		})
		assert.Contains(t, []codes.Code{codes.PermissionDenied, codes.Unauthenticated}, status.Code(err), name)
		_, err = grants.DeleteOAuthGrant(ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: slugOf["read only"]})
		assert.Contains(t, []codes.Code{codes.PermissionDenied, codes.Unauthenticated}, status.Code(err), name)
	}
	require.NoError(t, f.svc.Revoke(context.Background(), readOnly.RefreshToken), "a read-only sign-in still ends itself through the revocation endpoint")

	for name, token := range map[string]string{
		"a sign-in with every permission":     full.AccessToken,
		"a full key":                          fullKey,
		"a scoped key with manage_own_tokens": scopedKey,
	} {
		ctx := grpcAs(token)
		list, err := grants.ListOAuthGrants(ctx, &telescopev1.ListOAuthGrantsRequest{})
		require.NoError(t, err, name)
		for _, gr := range list.GetOauthGrants() {
			assert.NotEqual(t, theirSlug, gr.GetSlug(), "%s: nobody sees the grants of another user", name)
		}
		got, err := grants.GetOAuthGrant(ctx, &telescopev1.GetOAuthGrantRequest{Slug: slugOf["mcp"]})
		require.NoError(t, err, name)
		assert.Equal(t, telescopev1.OAuthClientKind_OAUTH_CLIENT_KIND_LOCAL_MCP, got.GetClientKind())
		_, err = grants.GetOAuthGrant(ctx, &telescopev1.GetOAuthGrantRequest{Slug: theirSlug})
		assert.Equal(t, codes.NotFound, status.Code(err), name)
		_, err = grants.DeleteOAuthGrant(ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: theirSlug})
		assert.Equal(t, codes.NotFound, status.Code(err), name)
	}
	_, err = telescopev1.NewIdentityServiceClient(g.Conn).WhoAmi(grpcAs(theirs.AccessToken), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err, "the grant of another user is untouched")

	_, err = grants.UpdateOAuthGrant(grpcAs(full.AccessToken), &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slugOf["mcp"], Set: telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"set"}},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "an MCP connection never gets every permission")

	updated, err := grants.UpdateOAuthGrant(grpcAs(scopedKey), &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slugOf["mcp"], Name: "mcp renamed", Sources: []string{}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "mcp renamed", updated.GetName())
	assert.Equal(t, telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_EXPLORE, updated.GetSet())

	narrowed, err := grants.UpdateOAuthGrant(grpcAs(full.AccessToken), &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slugOf["full"], Set: telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_EXPLORE},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"set"}},
	})
	require.NoError(t, err, "a sign-in narrows itself")
	assert.Equal(t, telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_EXPLORE, narrowed.GetSet())
	_, err = grants.ListOAuthGrants(grpcAs(full.AccessToken), &telescopev1.ListOAuthGrantsRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "the narrowing works at once")
	_, err = grants.UpdateOAuthGrant(grpcAs(full.AccessToken), &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slugOf["full"], Set: telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"set"}},
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a narrowed sign-in cannot grow back by itself")

	grown, err := grants.UpdateOAuthGrant(grpcAs(scopedKey), &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slugOf["full"], Set: telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"set"}},
	})
	require.NoError(t, err, "a key with manage_own_tokens grows a grant within what its owner can do")
	assert.Equal(t, telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL, grown.GetSet())
	_, err = grants.ListOAuthGrants(grpcAs(full.AccessToken), &telescopev1.ListOAuthGrantsRequest{})
	require.NoError(t, err)

	_, err = grants.DeleteOAuthGrant(grpcAs(fullKey), &telescopev1.DeleteOAuthGrantRequest{Slug: slugOf["full"]})
	require.NoError(t, err)
	_, err = grants.ListOAuthGrants(grpcAs(full.AccessToken), &telescopev1.ListOAuthGrantsRequest{})
	assert.Equal(t, codes.Unauthenticated, status.Code(err), "a deleted grant stops working at once")
}

func reuseService(t *testing.T, s store.Store) oauthdomain.Service {
	t.Helper()
	cfg := testutil.OAuthConfig()
	cfg.ReuseWindow = 30 * time.Second
	return oauthdomain.NewService(s, oauthdomain.BuiltinClients(), apitokens.NewScopeResolver(s), testutil.AuditRecorder(), cfg)
}

func (f *oauthFixture) checkGRPC(token string) error {
	_, err := auth.AuthenticateOAuthToken(context.Background(), f.s, testutil.SilentLogger(), token, testutil.OAuthGRPCResource)
	return err
}

func TestOAuthRefresh_ALostAnswerIsGivenAgain(t *testing.T) {
	f := newOAuthFixture(t)
	f.svc = reuseService(t, f.s)
	first := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})

	lost, err := f.cliRefresh(f.svc, first.RefreshToken)
	require.NoError(t, err)
	again, err := f.cliRefresh(f.svc, first.RefreshToken)
	require.NoError(t, err, "inside the window, with the new pair not used, the client gets a fresh pair")
	assert.NotEqual(t, lost.AccessToken, again.AccessToken)
	assert.ErrorIs(t, f.checkGRPC(lost.AccessToken), auth.ErrTokenUnknown, "the pair of the lost answer stops working")
	_, err = f.cliRefresh(f.svc, lost.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	require.NoError(t, f.checkGRPC(again.AccessToken), "a refresh token of the lost answer does not end the sign-in")

	_, err = f.cliRefresh(f.svc, first.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	require.NoError(t, f.checkGRPC(again.AccessToken), "once the new pair is used, a repeat inside the window is refused, and the sign-in stays")

	next, err := f.cliRefresh(f.svc, again.RefreshToken)
	require.NoError(t, err)
	exec(t, f.s, `UPDATE oauth_refresh_generations SET used_at = used_at - interval '1 minute'
		WHERE token_id IN (SELECT id FROM api_tokens WHERE user_id = $1)`, f.user.ID)
	_, err = f.cliRefresh(f.svc, again.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.ErrorIs(t, f.checkGRPC(next.AccessToken), auth.ErrTokenUnknown, "after the window a repeat ends the sign-in")
	assert.Contains(t, f.audited(t), "user.cli_login.replay / a refresh token was shown again")
}

func TestOAuthRefresh_TwoRefreshesAtOnce(t *testing.T) {
	f := newOAuthFixture(t)
	f.svc = reuseService(t, f.s)
	first := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})

	var (
		wg      sync.WaitGroup
		results [2]oauthdomain.Tokens
		errs    [2]error
	)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = f.cliRefresh(f.svc, first.RefreshToken)
		}()
	}
	wg.Wait()
	working := 0
	for i := range results {
		require.NoError(t, errs[i], "both answers come back inside the window")
		if f.checkGRPC(results[i].AccessToken) == nil {
			working++
		}
	}
	assert.Equal(t, 1, working, "one pair stays, the sign-in is not ended")
}

func TestOAuthRefresh_NoWindowMeansAnyRepeatEndsTheSignIn(t *testing.T) {
	f := newOAuthFixture(t)
	first := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	next, err := f.cliRefresh(f.svc, first.RefreshToken)
	require.NoError(t, err)
	_, err = f.cliRefresh(f.svc, first.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.ErrorIs(t, f.checkGRPC(next.AccessToken), auth.ErrTokenUnknown)
}

func TestOAuthRefresh_PairUseIsMarked(t *testing.T) {
	f := newOAuthFixture(t)
	first := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	used := func() int64 {
		return countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1 AND pair_used_at IS NOT NULL`, f.user.ID)
	}
	assert.Zero(t, used())
	require.NoError(t, f.checkGRPC(first.AccessToken))
	assert.Equal(t, int64(1), used())
	_, err := f.cliRefresh(f.svc, first.RefreshToken)
	require.NoError(t, err)
	assert.Zero(t, used(), "a new pair is not used yet")
	assert.True(t, common.IsOAuthAccessTokenFormat(first.AccessToken))
}

func TestOAuthCLI_ReadOnlyIsACeiling(t *testing.T) {
	f := newDeviceFixture(t)
	ctx := context.Background()

	in := cliAuthorizeInput()
	in.OnlySet = oauthdomain.SetExplore
	req, err := f.svc.Authorize(ctx, f.caller, in)
	require.NoError(t, err)
	consent, err := f.svc.Pending(ctx, f.caller, req.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{oauthdomain.SetExplore}, setNames(consent.Sets), "the consent screen offers read-only alone")
	_, errs, err := f.svc.Approve(ctx, f.caller, req.ID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	require.NoError(t, err)
	assert.Contains(t, errs, "set", "every permission is refused for a read-only sign-in")
	location, errs, err := f.svc.Approve(ctx, f.caller, req.ID, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	require.NoError(t, err)
	require.Empty(t, errs)
	ex := exchangeInput(queryOf(t, location).Get("code"))
	ex.ClientID = oauthdomain.CLIClientID
	tokens, err := f.svc.Exchange(ctx, ex)
	require.NoError(t, err)
	assert.Equal(t, oauthdomain.SetExplore, tokens.GrantSet, "the answer names the set, so telescopectl can check it")
	assert.NotEmpty(t, tokens.Grant)

	start, err := f.svc.DeviceAuthorize(ctx, oauthdomain.DeviceAuthorizationInput{
		ClientID: oauthdomain.CLIClientID, Resource: testutil.OAuthGRPCResource, OnlySet: oauthdomain.SetExplore,
	})
	require.NoError(t, err)
	device, err := f.svc.DeviceLookup(ctx, f.caller, start.UserCode)
	require.NoError(t, err)
	assert.Equal(t, []string{oauthdomain.SetExplore}, setNames(device.Sets), "the same with a code")
	errs, err = f.svc.DeviceApprove(ctx, f.caller, device.Request.ID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	require.NoError(t, err)
	assert.Contains(t, errs, "set")

	other := authorizeInput()
	other.OnlySet = oauthdomain.SetExplore
	_, err = f.svc.Authorize(ctx, f.caller, other)
	requireRedirectError(t, err, oauthdomain.CodeInvalidRequest)
	wide := cliAuthorizeInput()
	wide.OnlySet = oauthdomain.SetFull
	_, err = f.svc.Authorize(ctx, f.caller, wide)
	requireRedirectError(t, err, oauthdomain.CodeInvalidRequest)
	_, err = f.svc.DeviceAuthorize(ctx, oauthdomain.DeviceAuthorizationInput{
		ClientID: oauthdomain.CLIClientID, Resource: testutil.OAuthGRPCResource, OnlySet: oauthdomain.SetFull,
	})
	var refused *oauthdomain.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, oauthdomain.CodeInvalidRequest, refused.Code)
}

func TestOAuthCLI_ARefusedChangeOfAGrantIsAudited(t *testing.T) {
	f := newOAuthFixture(t)
	g := testutil.NewGRPC(t, f.s)
	grants := telescopev1.NewOAuthGrantServiceClient(g.Conn)
	readOnly := f.signIn(t, oauthdomain.CLIClientID, oauthdomain.Grant{Name: "read only", Set: oauthdomain.SetExplore})
	all, err := f.svc.AllConnections(context.Background(), f.caller)
	require.NoError(t, err)
	require.Len(t, all, 1)
	slug := all[0].Slug
	denied := func(action string) int64 {
		return countRows(t, f.s, `SELECT count(*) FROM audit_events
			WHERE target_kind = 'user' AND target_id = $1 AND action = $2 AND outcome = 'denied'`, f.user.ID, action)
	}

	ctx := grpcAs(readOnly.AccessToken)
	_, err = grants.UpdateOAuthGrant(ctx, &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slug, Set: telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"set"}},
	})
	require.Equal(t, codes.PermissionDenied, status.Code(err), err)
	assert.Equal(t, int64(1), denied("user.cli_login.update"))
	_, err = grants.DeleteOAuthGrant(ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: slug})
	require.Equal(t, codes.PermissionDenied, status.Code(err), err)
	assert.Equal(t, int64(1), denied("user.cli_login.revoke"))
	_, err = grants.DeleteOAuthGrant(ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: "no-such-grant"})
	require.Equal(t, codes.PermissionDenied, status.Code(err), err)
	assert.Equal(t, int64(1), denied("user.mcp_connection.revoke"), "a slug the caller does not own is audited without its client")
	assert.Equal(t, int64(1), countRows(t, f.s, `SELECT count(*) FROM audit_events
		WHERE target_id = $1 AND outcome = 'denied' AND details->>'token_slug' = 'no-such-grant'`, f.user.ID))
}
