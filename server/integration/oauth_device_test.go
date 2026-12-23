package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	oauthhandler "github.com/iamtelescope/telescope/internal/web/handlers/oauth"
)

const deviceMaxTTL = 24 * time.Hour

func deviceService(s store.Store) oauthdomain.Service {
	cfg := testutil.OAuthConfig()
	cfg.DeviceFlow = true
	cfg.DeviceMaxTTL = deviceMaxTTL
	return oauthdomain.NewService(s, oauthdomain.BuiltinClients(), apitokens.NewScopeResolver(s), testutil.AuditRecorder(), cfg)
}

func newDeviceFixture(t *testing.T) *oauthFixture {
	t.Helper()
	f := newOAuthFixture(t)
	f.svc = deviceService(f.s)
	return f
}

func (f *oauthFixture) deviceStart(t *testing.T) oauthdomain.DeviceAuthorization {
	t.Helper()
	out, err := f.svc.DeviceAuthorize(context.Background(), oauthdomain.DeviceAuthorizationInput{
		ClientID:   oauthdomain.CLIClientID,
		Scope:      oauthdomain.Scope,
		Resource:   testutil.OAuthGRPCResource,
		GrantName:  "telescopectl on build-host",
		ClientAddr: "203.0.113.7",
	})
	require.NoError(t, err)
	return out
}

func (f *oauthFixture) devicePoll(code string) (oauthdomain.Tokens, error) {
	return f.svc.DeviceToken(context.Background(), oauthdomain.DeviceTokenInput{
		DeviceCode: code, ClientID: oauthdomain.CLIClientID, Resource: testutil.OAuthGRPCResource,
	})
}

func (f *oauthFixture) deviceWait(t *testing.T) {
	t.Helper()
	exec(t, f.s, `UPDATE oauth_device_requests SET polled_at = polled_at - interval '1 hour' WHERE polled_at IS NOT NULL`)
}

func (f *oauthFixture) deviceApprove(t *testing.T, userCode string, grant oauthdomain.Grant) oauthdomain.DeviceConsent {
	t.Helper()
	ctx := context.Background()
	consent, err := f.svc.DeviceLookup(ctx, f.caller, userCode)
	require.NoError(t, err)
	errs, err := f.svc.DeviceApprove(ctx, f.caller, consent.Request.ID, grant)
	require.NoError(t, err)
	require.Empty(t, errs)
	return consent
}

func (f *oauthFixture) deviceSignIn(t *testing.T, grant oauthdomain.Grant) oauthdomain.Tokens {
	t.Helper()
	start := f.deviceStart(t)
	f.deviceApprove(t, start.UserCode, grant)
	tokens, err := f.devicePoll(start.DeviceCode)
	require.NoError(t, err)
	return tokens
}

func TestOAuthDevice_OffByDefault(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	assert.False(t, f.svc.DeviceFlow())
	_, err := f.svc.DeviceAuthorize(ctx, oauthdomain.DeviceAuthorizationInput{ClientID: oauthdomain.CLIClientID})
	assert.ErrorIs(t, err, oauthdomain.ErrDeviceFlowOff)
	_, err = f.svc.DeviceToken(ctx, oauthdomain.DeviceTokenInput{DeviceCode: "x", ClientID: oauthdomain.CLIClientID})
	requireOAuthError(t, err, oauthdomain.CodeUnsupportedGrantType)
	_, err = f.svc.DeviceLookup(ctx, f.caller, "BCDF-GHJK")
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	cfg := testutil.OAuthConfig()
	cfg.DeviceFlow, cfg.DeviceMaxTTL, cfg.GRPCResource = true, deviceMaxTTL, ""
	svc := oauthdomain.NewService(f.s, oauthdomain.BuiltinClients(), apitokens.NewScopeResolver(f.s), testutil.AuditRecorder(), cfg)
	assert.False(t, svc.DeviceFlow(), "no gRPC address, no device flow")
}

func TestOAuthDevice_OnlyTelescopectlOnlyTheGRPCAPI(t *testing.T) {
	f := newDeviceFixture(t)
	ctx := context.Background()
	for _, client := range []string{oauthdomain.BuiltinClientID, "https://client.example/doc.json", ""} {
		_, err := f.svc.DeviceAuthorize(ctx, oauthdomain.DeviceAuthorizationInput{ClientID: client})
		requireOAuthError(t, err, oauthdomain.CodeUnauthorizedClient)
	}
	_, err := f.svc.DeviceAuthorize(ctx, oauthdomain.DeviceAuthorizationInput{ClientID: oauthdomain.CLIClientID, Resource: oauthResource})
	requireOAuthError(t, err, oauthdomain.CodeInvalidTarget)
	_, err = f.svc.DeviceAuthorize(ctx, oauthdomain.DeviceAuthorizationInput{ClientID: oauthdomain.CLIClientID, Scope: "admin"})
	requireOAuthError(t, err, oauthdomain.CodeInvalidScope)

	start := f.deviceStart(t)
	assert.Regexp(t, `^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`, start.UserCode)
	assert.Equal(t, 5, start.Interval)
	assert.Equal(t, 10*time.Minute, start.ExpiresIn)
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM oauth_device_requests WHERE device_hash = $1 OR user_code_hash = $2`, start.DeviceCode, start.UserCode),
		"neither code is kept in the clear")

	f.deviceApprove(t, start.UserCode, oauthdomain.Grant{Set: oauthdomain.SetFull})
	_, err = f.svc.DeviceToken(ctx, oauthdomain.DeviceTokenInput{DeviceCode: start.DeviceCode, ClientID: oauthdomain.BuiltinClientID})
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	f.deviceWait(t)
	tokens, err := f.devicePoll(start.DeviceCode)
	require.NoError(t, err)

	g := testutil.NewGRPC(t, f.s)
	who, err := telescopev1.NewIdentityServiceClient(g.Conn).WhoAmi(grpcAs(tokens.AccessToken), &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Equal(t, f.username, who.GetName())
	_, err = auth.AuthenticateOAuthToken(ctx, f.s, testutil.SilentLogger(), tokens.AccessToken, oauthResource)
	assert.ErrorIs(t, err, auth.ErrTokenAudience, "a sign-in with a code does not work on /mcp")
}

func TestOAuthDevice_PollingWaitsForTheAnswer(t *testing.T) {
	f := newDeviceFixture(t)
	start := f.deviceStart(t)

	_, err := f.devicePoll(start.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeAuthorizationPending)
	_, err = f.devicePoll(start.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeSlowDown)
	assert.Equal(t, int64(10), countRows(t, f.s, `SELECT poll_interval FROM oauth_device_requests WHERE user_id IS NULL AND created_at > now() - interval '1 minute' ORDER BY id DESC LIMIT 1`),
		"slow_down adds five seconds to the interval")
	f.deviceWait(t)
	_, err = f.devicePoll(start.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeAuthorizationPending)

	consent := f.deviceApprove(t, "  "+start.UserCode[:4]+" "+start.UserCode[5:]+" ", oauthdomain.Grant{Set: oauthdomain.SetExplore})
	assert.Equal(t, "203.0.113.7", consent.ClientAddr)
	assert.Equal(t, "telescopectl on build-host", consent.Request.NameHint)
	assert.Equal(t, deviceMaxTTL, consent.MaxTTL)
	assert.True(t, consent.CLI)

	f.deviceWait(t)
	tokens, err := f.devicePoll(start.DeviceCode)
	require.NoError(t, err)
	require.NoError(t, f.checkGRPC(tokens.AccessToken))
	assert.Contains(t, f.audited(t), "user.cli_login.approve")
}

func TestOAuthDevice_ACodeIsUsedOnceAndAReplayEndsTheSignIn(t *testing.T) {
	f := newDeviceFixture(t)
	start := f.deviceStart(t)
	f.deviceApprove(t, start.UserCode, oauthdomain.Grant{Set: oauthdomain.SetFull})
	tokens, err := f.devicePoll(start.DeviceCode)
	require.NoError(t, err)
	require.NoError(t, f.checkGRPC(tokens.AccessToken))

	f.deviceWait(t)
	_, err = f.devicePoll(start.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.ErrorIs(t, f.checkGRPC(tokens.AccessToken), auth.ErrTokenUnknown, "a device code shown again ends the sign-in")
	_, err = f.cliRefresh(f.svc, tokens.RefreshToken)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.Contains(t, f.audited(t), "user.cli_login.replay / the device code was shown again")

	_, err = f.svc.DeviceLookup(context.Background(), f.caller, start.UserCode)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "a used code is not found again")
	_, err = f.devicePoll("not-a-code")
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
}

func TestOAuthDevice_ExpiryAndDenial(t *testing.T) {
	f := newDeviceFixture(t)
	ctx := context.Background()

	expired := f.deviceStart(t)
	exec(t, f.s, `UPDATE oauth_device_requests SET expires_at = now() - interval '1 second', created_at = now() - interval '11 minutes' WHERE user_id IS NULL AND decided_at IS NULL AND client_addr = '203.0.113.7' AND expires_at > now()`)
	_, err := f.devicePoll(expired.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeExpiredToken)
	_, err = f.svc.DeviceLookup(ctx, f.caller, expired.UserCode)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)

	denied := f.deviceStart(t)
	consent, err := f.svc.DeviceLookup(ctx, f.caller, denied.UserCode)
	require.NoError(t, err)
	require.NoError(t, f.svc.DeviceDeny(ctx, f.caller, consent.Request.ID))
	_, err = f.devicePoll(denied.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeAccessDenied)
	_, err = f.svc.DeviceApprove(ctx, f.caller, consent.Request.ID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "a denied request is not approved later")
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1`, f.user.ID))
}

func TestOAuthDevice_AClaimedCodeIsNotAnotherUsers(t *testing.T) {
	f := newDeviceFixture(t)
	other := newOAuthFixture(t)
	other.svc = f.svc
	ctx := context.Background()
	start := f.deviceStart(t)

	consent, err := f.svc.DeviceLookup(ctx, f.caller, start.UserCode)
	require.NoError(t, err)
	_, err = other.svc.DeviceLookup(ctx, other.caller, start.UserCode)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)
	_, err = other.svc.DeviceApprove(ctx, other.caller, consent.Request.ID, oauthdomain.Grant{Set: oauthdomain.SetFull})
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound)
	assert.ErrorIs(t, other.svc.DeviceDeny(ctx, other.caller, consent.Request.ID), oauthdomain.ErrRequestNotFound)

	byKey := f.caller
	byKey.Method = common.AuthMethodAPIToken
	_, err = f.svc.DeviceLookup(ctx, byKey, start.UserCode)
	assert.ErrorIs(t, err, oauthdomain.ErrRequestNotFound, "only a person in a browser session types a code")
}

func TestOAuthDevice_TheEndIsCapped(t *testing.T) {
	f := newDeviceFixture(t)
	ctx := context.Background()
	start := time.Now()
	tokens := f.deviceSignIn(t, oauthdomain.Grant{Set: oauthdomain.SetFull})
	conn := f.onlyConnection(t)
	require.NotNil(t, conn.ExpiresAt, "a sign-in with a code always has an end")
	var capAt time.Time
	require.NoError(t, pool(t, f.s).Pool().QueryRow(ctx, `SELECT max_expires_at FROM api_tokens WHERE user_id = $1`, f.user.ID).Scan(&capAt))
	assert.WithinDuration(t, start.Add(deviceMaxTTL), *conn.ExpiresAt, time.Minute)
	assert.WithinDuration(t, start.Add(deviceMaxTTL), capAt, time.Minute)

	next, err := f.cliRefresh(f.svc, tokens.RefreshToken)
	require.NoError(t, err)
	assert.Equal(t, conn.ExpiresAt.Unix(), f.onlyConnection(t).ExpiresAt.Unix(), "a refresh does not move the end")

	errs, err := f.svc.UpdateConnection(ctx, f.caller, conn.Slug, oauthdomain.Grant{Name: "moved", Set: oauthdomain.SetExplore, Until: in(5 * 24 * time.Hour)})
	require.NoError(t, err)
	assert.Contains(t, errs["until"], capAt.UTC().Format(time.RFC3339), "an end past the cap is refused and names the cap")
	assert.Equal(t, conn.Name, f.onlyConnection(t).Name, "a refused update changes nothing")
	assert.Equal(t, conn.ExpiresAt.Unix(), f.onlyConnection(t).ExpiresAt.Unix())
	errs, err = f.svc.UpdateConnection(ctx, f.caller, conn.Slug, oauthdomain.Grant{Name: conn.Name, Set: oauthdomain.SetExplore})
	require.NoError(t, err)
	require.Empty(t, errs)
	assert.NotNil(t, f.onlyConnection(t).ExpiresAt, "no end is not possible either")
	require.NoError(t, f.checkGRPC(next.AccessToken))

	shorter := f.deviceStart(t)
	until := time.Now().Add(2 * time.Hour)
	f.deviceApprove(t, shorter.UserCode, oauthdomain.Grant{Set: oauthdomain.SetExplore, Until: &until})
	_, err = f.devicePoll(shorter.DeviceCode)
	require.NoError(t, err)
	assert.Equal(t, int64(1), countRows(t, f.s, `SELECT count(*) FROM api_tokens WHERE user_id = $1 AND expires_at BETWEEN now() + interval '119 minutes' AND now() + interval '121 minutes'`, f.user.ID),
		"a shorter end chosen by the user stays")

	_, err = pool(t, f.s).Pool().Exec(ctx, `UPDATE api_tokens SET expires_at = max_expires_at + interval '1 hour' WHERE user_id = $1 AND max_expires_at IS NOT NULL`, f.user.ID)
	require.Error(t, err, "the database keeps the end under the cap")
}

func TestOAuthDevice_PasswordResetDropsTheRequests(t *testing.T) {
	f := newDeviceFixture(t)
	start := f.deviceStart(t)
	f.deviceApprove(t, start.UserCode, oauthdomain.Grant{Set: oauthdomain.SetFull})
	f.resetPassword(t)
	_, err := f.devicePoll(start.DeviceCode)
	requireOAuthError(t, err, oauthdomain.CodeInvalidGrant)
	assert.Zero(t, countRows(t, f.s, `SELECT count(*) FROM oauth_device_requests WHERE user_id = $1`, f.user.ID))
}

func newDeviceHTTP(t *testing.T) *oauthHTTP {
	t.Helper()
	f := newDeviceFixture(t)
	srv, _ := testutil.NewServer(t, testutil.NewRouterWithRoutes(t, f.s, oauthhandler.NewHandler(oauthhandler.Options{
		Throttle: auth.NewThrottle(f.s, oauthLimiterKey),
		Logger:   testutil.SilentLogger(),
		Service:  f.svc, Issuer: oauthIssuer, Resource: oauthResource,
		GRPCResource: testutil.OAuthGRPCResource, GRPCURL: oauthGRPCURL,
	})))
	return &oauthHTTP{oauthFixture: f, srv: srv, client: newCookieClient(t)}
}

func TestOAuthDeviceHTTP_OffByDefault(t *testing.T) {
	h := newOAuthHTTP(t, true)
	resp, _ := h.post(t, oauthhandler.DeviceAuthorizationPath, url.Values{"client_id": {oauthdomain.CLIClientID}})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	resp, body := h.post(t, oauthhandler.TokenPath, url.Values{"grant_type": {oauthdomain.DeviceGrantType}, "device_code": {"x"}, "client_id": {oauthdomain.CLIClientID}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, oauthdomain.CodeUnsupportedGrantType, body["error"])

	meta, err := http.Get(h.srv.URL + "/.well-known/oauth-authorization-server")
	require.NoError(t, err)
	raw := readAndClose(t, meta)
	assert.NotContains(t, string(raw), "device")
}

func TestOAuthDeviceHTTP_TheWholeFlow(t *testing.T) {
	h := newDeviceHTTP(t)

	meta, err := http.Get(h.srv.URL + "/.well-known/oauth-authorization-server")
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(readAndClose(t, meta), &doc))
	assert.Equal(t, oauthIssuer+oauthhandler.DeviceAuthorizationPath, doc["device_authorization_endpoint"])
	assert.Contains(t, doc["grant_types_supported"], oauthdomain.DeviceGrantType)

	resp, body := h.post(t, oauthhandler.DeviceAuthorizationPath, url.Values{"client_id": {oauthdomain.BuiltinClientID}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, oauthdomain.CodeUnauthorizedClient, body["error"])

	resp, body = h.post(t, oauthhandler.DeviceAuthorizationPath, url.Values{
		"client_id": {oauthdomain.CLIClientID}, "scope": {oauthdomain.Scope}, "resource": {testutil.OAuthGRPCResource},
	})
	require.Equal(t, http.StatusOK, resp.StatusCode, "%v", body)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, oauthIssuer+oauthhandler.DevicePath, body["verification_uri"])
	assert.NotContains(t, body, "verification_uri_complete", "the code is always typed, never carried in a link")
	deviceCode, userCode := body["device_code"].(string), body["user_code"].(string)

	poll := url.Values{"grant_type": {oauthdomain.DeviceGrantType}, "device_code": {deviceCode}, "client_id": {oauthdomain.CLIClientID}}
	resp, body = h.post(t, oauthhandler.TokenPath, poll)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, oauthdomain.CodeAuthorizationPending, body["error"])

	anonymous, err := mutateJSON(t, h.srv, newCookieClient(t), http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": userCode})
	require.NoError(t, err)
	_ = readAndClose(t, anonymous)
	assert.NotEqual(t, http.StatusOK, anonymous.StatusCode, "only a signed-in person looks up a code")

	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	wrong := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": "BBBB-BBBB"})
	require.True(t, wrong.Result)
	assert.Contains(t, wrong.Validation.Fields, "user_code")

	found := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": userCode})
	require.True(t, found.Result, "%v", found.Errors)
	var consent struct {
		Request struct {
			ID  string `json:"id"`
			CLI bool   `json:"cli"`
		} `json:"request"`
		ClientAddr    string `json:"client_addr"`
		MaxTTLSeconds int64  `json:"max_ttl_seconds"`
	}
	require.NoError(t, json.Unmarshal(found.Data, &consent))
	assert.True(t, consent.Request.CLI)
	assert.NotEmpty(t, consent.ClientAddr)
	assert.Equal(t, int64(deviceMaxTTL.Seconds()), consent.MaxTTLSeconds)

	approved := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/device/"+consent.Request.ID+"/approve",
		map[string]any{"name": "laptop", "set": "full", "raw_query": false, "sources": []string{}})
	require.True(t, approved.Result, "%v", approved.Errors)
	require.Empty(t, approved.Validation.Fields)

	h.deviceWait(t)
	resp, body = h.post(t, oauthhandler.TokenPath, poll)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%v", body)
	require.NoError(t, h.checkGRPC(body["access_token"].(string)))
	assert.NotEmpty(t, body["refresh_token"])

	again := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/device/"+consent.Request.ID+"/deny", nil)
	assert.False(t, again.Result, "a decided request takes no second answer")
}

func TestOAuthDeviceHTTP_GuessingCodesIsThrottled(t *testing.T) {
	h := newDeviceHTTP(t)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	for range oauthhandler.DeviceLookupUserRule.Max {
		r := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": "BBBB-BBBB"})
		require.True(t, r.Result, "%v", r.Errors)
	}
	start := h.deviceStart(t)
	r := oauthCall(t, h.srv, h.client, http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": start.UserCode})
	assert.False(t, r.Result, "after the limit even the right code is refused")
	assert.Contains(t, r.Errors, "Too many codes were tried. Wait 15 minutes and try again.")
}
