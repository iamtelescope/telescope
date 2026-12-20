package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	clisigninpb "github.com/iamtelescope/telescope-e2e/tasks/cli_sign_in"
)

// The public addresses in the config that the telescope_container task
// writes. The issuer and the resources are these, whatever address this task
// reaches the container at.
const (
	issuer   = "http://localhost:9898"
	resource = issuer + "/grpc"
	grpcURL  = "http://localhost:9900"
	clientID = "telescopectl"
	callback = "http://127.0.0.1:53998/callback"
)

type cliSignIn struct{}

type envelope struct {
	Result     bool            `json:"result"`
	Errors     []string        `json:"errors"`
	Data       json.RawMessage `json:"data"`
	Validation struct {
		Result bool              `json:"result"`
		Fields map[string]string `json:"fields"`
	} `json:"validation"`
}

type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Error        string `json:"error"`
}

type run struct {
	ctx      context.Context
	sess     *tele.Session
	base     string
	host     string
	grpcPort int32
	passed   int
}

func (r *run) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	r.passed++
	return nil
}

func (r *run) ok(method, path string, body any) (envelope, error) {
	var code int
	var raw []byte
	var err error
	if method == http.MethodGet {
		code, raw, err = r.sess.GetJSON(r.ctx, path)
	} else {
		code, raw, err = r.sess.SendJSON(r.ctx, method, path, body)
	}
	if err != nil {
		return envelope{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	var env envelope
	if code != http.StatusOK || json.Unmarshal(raw, &env) != nil {
		return envelope{}, fmt.Errorf("%s %s: HTTP %d: %.300s", method, path, code, raw)
	}
	if !env.Result || !env.Validation.Result {
		return env, fmt.Errorf("%s %s: refused: errors=%v fields=%v", method, path, env.Errors, env.Validation.Fields)
	}
	return env, nil
}

func (r *run) token(form url.Values) (int, tokens, error) {
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, r.base+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, tokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, tokens{}, fmt.Errorf("POST /oauth/token: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out tokens
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, tokens{}, fmt.Errorf("POST /oauth/token: HTTP %d: %.300s", resp.StatusCode, raw)
	}
	return resp.StatusCode, out, nil
}

func (r *run) refresh(refreshToken string) (int, tokens, error) {
	return r.token(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
		"resource":      {resource},
	})
}

func (r *run) whoAmI(access string) (*telescopev1.WhoAmiResponse, error) {
	client, err := tele.Dial(r.host, r.grpcPort, access)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.Identity.WhoAmI(r.ctx, &telescopev1.WhoAmiRequest{})
}

func (cliSignIn) Execute(ctx context.Context, in *clisigninpb.Input) (*clisigninpb.Output, error) {
	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	base := fmt.Sprintf("http://%s:%d", in.GetTelescope().GetHost(), in.GetTelescope().GetPort())
	sess, err := tele.Login(ctx, base, username, password)
	if err != nil {
		return nil, err
	}
	r := &run{ctx: ctx, sess: sess, base: base, host: in.GetTelescope().GetHost(), grpcPort: in.GetTelescope().GetGrpcPort()}

	if err := r.metadataNamesTheGRPCAddress(); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("telescopectl @ e2e-%d", time.Now().UnixNano()%1_000_000_000)
	pair, err := r.signIn(name)
	if err != nil {
		return nil, err
	}
	who, err := r.whoAmI(pair.AccessToken)
	if err != nil {
		return nil, fmt.Errorf("WhoAmi with the token of the sign-in: %w", err)
	}
	if err := r.check("the access token of the sign-in works on gRPC as the user, with every permission",
		who.GetName() == username && slices.Contains(who.GetPermissions(), "manage_own_tokens"),
		"got %q %v", who.GetName(), who.GetPermissions()); err != nil {
		return nil, err
	}
	answer, err := tele.MCP(ctx, base, tele.MCPCall{Token: pair.AccessToken})
	if err != nil {
		return nil, err
	}
	if err := r.check("the token of telescopectl does not open MCP", answer.Status == http.StatusUnauthorized,
		"got %d %.200q", answer.Status, answer.Body); err != nil {
		return nil, err
	}
	pair, err = r.refreshAndGiveAgain(pair)
	if err != nil {
		return nil, err
	}
	if err := r.manageTheGrant(pair.AccessToken, name, username); err != nil {
		return nil, err
	}
	if err := r.signInWithACode(name+" device", username); err != nil {
		return nil, err
	}

	sdk.Logger().Info("telescopectl sign-in checked", "checks", r.passed)
	return &clisigninpb.Output{ChecksPassed: int32(r.passed)}, nil
}

func (r *run) metadataNamesTheGRPCAddress() error {
	resp, err := http.Get(r.base + "/.well-known/oauth-protected-resource/grpc")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var meta struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		GRPCURL              string   `json:"telescope_grpc_url"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &meta)
	return r.check("the metadata of the gRPC resource names the server and the gRPC address",
		resp.StatusCode == http.StatusOK && meta.Resource == resource && slices.Equal(meta.AuthorizationServers, []string{issuer}) && meta.GRPCURL == grpcURL,
		"got %d %.300s", resp.StatusCode, raw)
}

func (r *run) signIn(name string) (tokens, error) {
	verifierBytes := make([]byte, 32)
	_, _ = rand.Read(verifierBytes)
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {callback},
		"state":                 {"e2e-state"},
		"scope":                 {"mcp"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"resource":              {resource},
		"telescope_grant_name":  {name},
	}
	code, location, err := r.sess.Location(r.ctx, "/oauth/authorize?"+query.Encode())
	if err != nil {
		return tokens{}, err
	}
	target, _ := url.Parse(location)
	request := ""
	if target != nil {
		request = target.Query().Get("request")
	}
	if err := r.check("the request of telescopectl goes to the consent screen",
		code == http.StatusFound && target.Path == "/oauth/consent" && request != "", "got %d %q", code, location); err != nil {
		return tokens{}, err
	}

	env, err := r.ok(http.MethodGet, "/ui/v1/oauth/requests/"+url.PathEscape(request), nil)
	if err != nil {
		return tokens{}, err
	}
	var consent struct {
		Request struct {
			CLI      bool   `json:"cli"`
			Builtin  bool   `json:"builtin"`
			NameHint string `json:"name_hint"`
		} `json:"request"`
		Sets []struct {
			Name string `json:"name"`
		} `json:"sets"`
	}
	_ = json.Unmarshal(env.Data, &consent)
	sets := []string{}
	for _, s := range consent.Sets {
		sets = append(sets, s.Name)
	}
	if err := r.check("the consent screen knows telescopectl, its name hint, and offers read-only or everything",
		consent.Request.CLI && consent.Request.Builtin && consent.Request.NameHint == name && slices.Equal(sets, []string{"explore", "full"}),
		"got %.400s", env.Data); err != nil {
		return tokens{}, err
	}

	env, err = r.ok(http.MethodPost, "/ui/v1/oauth/requests/"+url.PathEscape(request)+"/approve", map[string]any{"name": name, "set": "full"})
	if err != nil {
		return tokens{}, err
	}
	var approved struct {
		Redirect string `json:"redirect"`
	}
	_ = json.Unmarshal(env.Data, &approved)
	back, _ := url.Parse(approved.Redirect)
	authCode := ""
	if back != nil {
		authCode = back.Query().Get("code")
	}
	if err := r.check("the approval sends the code back to the loopback address of telescopectl",
		strings.HasPrefix(approved.Redirect, callback+"?") && authCode != "" && back.Query().Get("state") == "e2e-state",
		"got %q", approved.Redirect); err != nil {
		return tokens{}, err
	}

	status, pair, err := r.token(url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"code_verifier": {verifier},
		"client_id":     {clientID},
		"redirect_uri":  {callback},
		"resource":      {resource},
	})
	if err != nil {
		return tokens{}, err
	}
	return pair, r.check("the code is exchanged for a pair of tokens",
		status == http.StatusOK && pair.AccessToken != "" && pair.RefreshToken != "", "got %d %q", status, pair.Error)
}

func (r *run) refreshAndGiveAgain(first tokens) (tokens, error) {
	status, second, err := r.refresh(first.RefreshToken)
	if err != nil {
		return tokens{}, err
	}
	if err := r.check("the refresh token gives a new pair", status == http.StatusOK && second.AccessToken != first.AccessToken,
		"got %d %q", status, second.Error); err != nil {
		return tokens{}, err
	}
	status, again, err := r.refresh(first.RefreshToken)
	if err != nil {
		return tokens{}, err
	}
	if err := r.check("a lost answer is given again: the old refresh token, sent again at once, gives a new pair",
		status == http.StatusOK && again.AccessToken != "" && again.AccessToken != second.AccessToken,
		"got %d %q", status, again.Error); err != nil {
		return tokens{}, err
	}
	_, err = r.whoAmI(second.AccessToken)
	if err := r.check("the pair that was given again replaces the lost one", status == http.StatusOK && codeOf(err) == codes.Unauthenticated,
		"got %v", err); err != nil {
		return tokens{}, err
	}
	if _, err := r.whoAmI(again.AccessToken); err != nil {
		return tokens{}, fmt.Errorf("WhoAmi with the pair that was given again: %w", err)
	}
	status, late, err := r.refresh(first.RefreshToken)
	if err != nil {
		return tokens{}, err
	}
	if err := r.check("after the new pair is used, the old refresh token gives nothing",
		status == http.StatusBadRequest && late.Error == "invalid_grant", "got %d %q", status, late.Error); err != nil {
		return tokens{}, err
	}
	_, err = r.whoAmI(again.AccessToken)
	if err := r.check("that refusal does not end the sign-in", err == nil, "got %v", err); err != nil {
		return tokens{}, err
	}
	return again, nil
}

func codeOf(err error) codes.Code { return status.Code(err) }

func (r *run) manageTheGrant(access, name, username string) error {
	client, err := tele.Dial(r.host, r.grpcPort, access)
	if err != nil {
		return err
	}
	defer client.Close()

	list, err := client.OAuthGrants.List(r.ctx, &telescopev1.ListOAuthGrantsRequest{
		Filter: fmt.Sprintf("client_kind='OAUTH_CLIENT_KIND_CLI' and name='%s'", name),
	})
	if err != nil {
		return fmt.Errorf("ListOAuthGrants: %w", err)
	}
	grants := list.GetOauthGrants()
	if err := r.check("telescopectl finds its own sign-in through OAuthGrantService",
		len(grants) == 1 && grants[0].GetClientId() == clientID && grants[0].GetSet() == telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL,
		"got %v", grants); err != nil {
		return err
	}
	slug := grants[0].GetSlug()

	events, err := client.Audit.List(r.ctx, &telescopev1.ListAuditEventsRequest{
		StartTime: timestamppb.New(time.Now().Add(-time.Hour)),
		EndTime:   timestamppb.New(time.Now().Add(time.Minute)),
		Filter:    fmt.Sprintf("action='user.cli_login.create' and target_slug='%s'", username),
	})
	if err != nil {
		return fmt.Errorf("ListAuditEvents: %w", err)
	}
	if err := r.check("the sign-in is in the audit log as a sign-in of telescopectl", len(events.GetAuditEvents()) > 0,
		"got %d events", len(events.GetAuditEvents())); err != nil {
		return err
	}

	renamed := name + " renamed"
	updated, err := client.OAuthGrants.Update(r.ctx, &telescopev1.UpdateOAuthGrantRequest{
		OauthGrant: &telescopev1.OAuthGrant{Slug: slug, Name: renamed},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	if err != nil {
		return fmt.Errorf("UpdateOAuthGrant: %w", err)
	}
	if err := r.check("a sign-in gets a new name, and its permissions stay",
		updated.GetName() == renamed && updated.GetSet() == telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL, "got %v", updated); err != nil {
		return err
	}

	if err := client.OAuthGrants.Delete(r.ctx, &telescopev1.DeleteOAuthGrantRequest{Slug: slug}); err != nil {
		return fmt.Errorf("DeleteOAuthGrant: %w", err)
	}
	_, err = r.whoAmI(access)
	return r.check("the ended sign-in does not open gRPC any more", codeOf(err) == codes.Unauthenticated, "got %v", err)
}

// deviceMaxTTL is oauth.device_flow.max_ttl in the config of telescope_container.
const deviceMaxTTL = 24 * time.Hour

type deviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	Interval        int    `json:"interval"`
	Error           string `json:"error"`
}

// signInWithACode walks the device flow as telescopectl --device and a person
// in a browser on another machine do it.
func (r *run) signInWithACode(name, username string) error {
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, r.base+"/oauth/device_authorization", strings.NewReader(url.Values{
		"client_id":            {clientID},
		"scope":                {"mcp"},
		"resource":             {resource},
		"telescope_grant_name": {name},
	}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("POST /oauth/device_authorization: %w", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var start deviceStart
	_ = json.Unmarshal(raw, &start)
	if err := r.check("telescopectl gets a device code and a code to type at /oauth/device",
		resp.StatusCode == http.StatusOK && start.DeviceCode != "" && len(start.UserCode) == 9 && start.VerificationURI == issuer+"/oauth/device" && start.Interval > 0,
		"got %d %.300s", resp.StatusCode, raw); err != nil {
		return err
	}

	poll := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {start.DeviceCode}, "client_id": {clientID}}
	code, pending, err := r.token(poll)
	if err != nil {
		return err
	}
	if err := r.check("before the answer the poll is told to wait", code == http.StatusBadRequest && pending.Error == "authorization_pending",
		"got %d %q", code, pending.Error); err != nil {
		return err
	}

	// No redirect: without a session the page sends the browser to /login,
	// and the sign-in page may be framed by the allowed origins.
	once := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	page, err := once.Get(r.base + "/oauth/device")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, page.Body)
	page.Body.Close()
	if err := r.check("the page for the code cannot be framed", page.Header.Get("X-Frame-Options") == "DENY",
		"got %d %q", page.StatusCode, page.Header.Get("X-Frame-Options")); err != nil {
		return err
	}

	typed := strings.ToLower(strings.ReplaceAll(start.UserCode, "-", " "))
	env, err := r.ok(http.MethodPost, "/ui/v1/oauth/device/lookup", map[string]string{"user_code": typed})
	if err != nil {
		return err
	}
	var consent struct {
		Request struct {
			ID       string `json:"id"`
			CLI      bool   `json:"cli"`
			NameHint string `json:"name_hint"`
		} `json:"request"`
		ClientAddr    string `json:"client_addr"`
		MaxTTLSeconds int64  `json:"max_ttl_seconds"`
	}
	_ = json.Unmarshal(env.Data, &consent)
	if err := r.check("the code, typed in any case and with spaces, finds the sign-in with its address and the longest it may live",
		consent.Request.CLI && consent.Request.NameHint == name && consent.ClientAddr != "" && consent.MaxTTLSeconds == int64(deviceMaxTTL.Seconds()),
		"got %.400s", env.Data); err != nil {
		return err
	}
	if _, err := r.ok(http.MethodPost, "/ui/v1/oauth/device/"+url.PathEscape(consent.Request.ID)+"/approve", map[string]any{"name": name, "set": "full"}); err != nil {
		return err
	}

	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	case <-time.After(time.Duration(start.Interval)*time.Second + 500*time.Millisecond):
	}
	approvedAt := time.Now()
	code, pair, err := r.token(poll)
	if err != nil {
		return err
	}
	if err := r.check("after the approval the next poll gives a pair of tokens", code == http.StatusOK && pair.AccessToken != "" && pair.RefreshToken != "",
		"got %d %q", code, pair.Error); err != nil {
		return err
	}
	who, err := r.whoAmI(pair.AccessToken)
	if err != nil {
		return fmt.Errorf("WhoAmi with the token of the sign-in with a code: %w", err)
	}
	if err := r.check("the sign-in with a code works on gRPC as the user", who.GetName() == username, "got %q", who.GetName()); err != nil {
		return err
	}

	client, err := tele.Dial(r.host, r.grpcPort, pair.AccessToken)
	if err != nil {
		return err
	}
	list, err := client.OAuthGrants.List(r.ctx, &telescopev1.ListOAuthGrantsRequest{
		Filter: fmt.Sprintf("client_kind='OAUTH_CLIENT_KIND_CLI' and name='%s'", name),
	})
	client.Close()
	if err != nil {
		return fmt.Errorf("ListOAuthGrants: %w", err)
	}
	grants := list.GetOauthGrants()
	if err := r.check("the sign-in with a code ends no later than oauth.device_flow.max_ttl",
		len(grants) == 1 && grants[0].GetExpireTime() != nil && !grants[0].GetExpireTime().AsTime().After(approvedAt.Add(deviceMaxTTL)),
		"got %v", grants); err != nil {
		return err
	}

	code, replay, err := r.token(poll)
	if err != nil {
		return err
	}
	if err := r.check("a used device code gives nothing", code == http.StatusBadRequest && replay.Error == "invalid_grant",
		"got %d %q", code, replay.Error); err != nil {
		return err
	}
	_, err = r.whoAmI(pair.AccessToken)
	return r.check("a device code shown again ends the sign-in", codeOf(err) == codes.Unauthenticated, "got %v", err)
}

func main() {
	sdk.RunProto[*clisigninpb.Input, *clisigninpb.Output](cliSignIn{})
}
