package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	serviceaccountspb "github.com/iamtelescope/telescope-e2e/tasks/service_accounts"
)

type serviceAccounts struct{}

type envelope struct {
	Result     bool            `json:"result"`
	Errors     []string        `json:"errors"`
	Data       json.RawMessage `json:"data"`
	Validation struct {
		Result bool              `json:"result"`
		Fields map[string]string `json:"fields"`
	} `json:"validation"`
}

type run struct {
	ctx      context.Context
	sess     *tele.Session
	base     string
	host     string
	grpcPort int32
	passed   int
}

// ui calls the session API and insists on HTTP 200 -- refusals come back as
// result:false or a failed validation inside a 200, never as a status.
func (r *run) ui(method, path string, body any) (envelope, error) {
	var status int
	var raw []byte
	var err error
	if method == http.MethodGet {
		status, raw, err = r.sess.GetJSON(r.ctx, path)
	} else {
		status, raw, err = r.sess.SendJSON(r.ctx, method, path, body)
	}
	if err != nil {
		return envelope{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if status != http.StatusOK {
		return envelope{}, fmt.Errorf("%s %s: HTTP %d: %.300s", method, path, status, raw)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return envelope{}, fmt.Errorf("%s %s: non-JSON body: %.300s", method, path, raw)
	}
	return env, nil
}

// ok runs a call that must succeed outright: result and validation both true.
func (r *run) ok(method, path string, body any) (envelope, error) {
	env, err := r.ui(method, path, body)
	if err != nil {
		return env, err
	}
	if !env.Result || !env.Validation.Result {
		return env, fmt.Errorf("%s %s: refused: errors=%v fields=%v", method, path, env.Errors, env.Validation.Fields)
	}
	return env, nil
}

func (r *run) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	r.passed++
	return nil
}

func (serviceAccounts) Execute(ctx context.Context, in *serviceaccountspb.Input) (*serviceaccountspb.Output, error) {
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
	slug := in.GetSource().GetSlug()
	if slug == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	base := fmt.Sprintf("http://%s:%d", in.GetTelescope().GetHost(), in.GetTelescope().GetPort())

	sess, err := tele.Login(ctx, base, username, password)
	if err != nil {
		return nil, err
	}
	r := &run{ctx: ctx, sess: sess, base: base, host: in.GetTelescope().GetHost(), grpcPort: in.GetTelescope().GetGrpcPort()}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	reader := "e2e-reader-" + suffix
	owner := "e2e-owner-" + suffix
	var created []string
	defer func() {
		// Last in, first out, so an owned account goes before its owner.
		for i := len(created) - 1; i >= 0; i-- {
			if _, err := r.ui(http.MethodDelete, "/ui/v1/service-accounts/"+created[i], nil); err != nil {
				sdk.Logger().Warn("cleanup failed", "account", created[i], "error", err)
			}
		}
	}()
	for _, name := range []string{owner, reader} {
		if _, err := r.ok(http.MethodPost, "/ui/v1/service-accounts",
			map[string]string{"slug": name, "description": "created by the e2e suite"}); err != nil {
			return nil, err
		}
		created = append(created, name)
	}

	robot := "e2e-robot-" + suffix
	created = append(created, robot)
	if err := r.commandLineMakesAnAdminToken(in.GetTelescope().GetContainerName(), robot); err != nil {
		return nil, err
	}
	if err := r.scopedTokenReachesOnlyItsSource(reader, slug); err != nil {
		return nil, err
	}
	if err := r.accountsOwnAccountsButNeverThemselves(owner, reader, username); err != nil {
		return nil, err
	}
	if err := r.agentMakesAndRemovesObjects(suffix, slug); err != nil {
		return nil, err
	}
	if err := r.realClientDoesAnAgentSession(suffix, slug); err != nil {
		return nil, err
	}
	if err := r.pageOnAnotherPortCannotResetAUser(reader); err != nil {
		return nil, err
	}

	sdk.Logger().Info("service accounts checked", "checks", r.passed)
	return &serviceaccountspb.Output{ChecksPassed: int32(r.passed)}, nil
}

func (r *run) commandLineMakesAnAdminToken(container, account string) error {
	if container == "" {
		return fmt.Errorf("telescope dependency missing (no container to run the command in)")
	}
	tokens := make([]string, 0, 2)
	for range 2 {
		out, err := dock.Exec(r.ctx, container, nil, "telescope", "service-account", "token", account, "--role", "tlsc-admin")
		if err != nil {
			return fmt.Errorf("service-account token: %w", err)
		}
		tokens = append(tokens, out)
	}
	if err := r.check("the command prints only a token, and a new one on each run",
		strings.HasPrefix(tokens[0], "tlsc_") && !strings.ContainsAny(tokens[0], " \n") && tokens[0] != tokens[1],
		"got %.12q and %.12q", tokens[0], tokens[1]); err != nil {
		return err
	}
	for _, token := range tokens {
		client, err := tele.Dial(r.host, r.grpcPort, token)
		if err != nil {
			return err
		}
		who, err := client.Identity.WhoAmI(r.ctx, &telescopev1.WhoAmiRequest{})
		if err != nil {
			client.Close()
			return fmt.Errorf("WhoAmi with the token of the command: %w", err)
		}
		if err := r.check("the token of the command works on gRPC as the account",
			who.GetKind() == telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT && who.GetName() == account,
			"got %s %q", who.GetKind(), who.GetName()); err != nil {
			client.Close()
			return err
		}
		_, err = client.Audit.List(r.ctx, &telescopev1.ListAuditEventsRequest{
			StartTime: timestamppb.New(time.Now().Add(-time.Hour)),
			EndTime:   timestamppb.New(time.Now().Add(time.Minute)),
		})
		client.Close()
		if err := r.check("the account holds the global role of the command", err == nil, "got %v", err); err != nil {
			return err
		}
	}
	_, err := dock.Exec(r.ctx, container, nil, "telescope", "service-account", "token", account, "--role", "no-such-role")
	return r.check("the command refuses a role that does not exist", err != nil && strings.Contains(err.Error(), "unknown global role"), "got %v", err)
}

func (r *run) scopedTokenReachesOnlyItsSource(account, slug string) error {
	if _, err := r.ok(http.MethodPost, "/ui/v1/sources/"+slug+"/grant-role", map[string]any{
		"subject": map[string]string{"kind": "service_account", "name": account}, "role": "tlsc-user",
	}); err != nil {
		return err
	}
	env, err := r.ok(http.MethodPost, "/ui/v1/service-accounts/"+account+"/tokens", map[string]any{
		"name":       "e2e scoped",
		"mode":       "scoped",
		"expires_at": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
		"scopes":     []map[string]any{{"kind": "source", "object": slug, "permissions": []string{"read"}}},
	})
	if err != nil {
		return err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &tok); err != nil {
		return fmt.Errorf("decode token: %w", err)
	}
	if err := r.check("the token is in the tlsc_ format", strings.HasPrefix(tok.Token, "tlsc_"), "got %.12q", tok.Token); err != nil {
		return err
	}

	client, err := tele.Dial(r.host, r.grpcPort, tok.Token)
	if err != nil {
		return err
	}
	defer client.Close()

	who, err := client.Identity.WhoAmI(r.ctx, &telescopev1.WhoAmiRequest{})
	if err != nil {
		return fmt.Errorf("WhoAmi with the account's token: %w", err)
	}
	if err := r.check("the token authenticates as the account",
		who.GetKind() == telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT && who.GetName() == account,
		"got %s %q", who.GetKind(), who.GetName()); err != nil {
		return err
	}

	list, err := client.Sources.List(r.ctx, &telescopev1.ListSourcesRequest{})
	if err != nil {
		return fmt.Errorf("ListSources with the account's token: %w", err)
	}
	slugs := make([]string, 0, len(list.GetSources()))
	for _, s := range list.GetSources() {
		slugs = append(slugs, s.GetSlug())
	}
	if err := r.check("the scoped token sees exactly its source", slices.Equal(slugs, []string{slug}), "got %v", slugs); err != nil {
		return err
	}

	if err := r.keyOnMCP(tok.Token, account, slug); err != nil {
		return err
	}
	if err := r.keyRevokesItself(account, slug, tok.Token); err != nil {
		return err
	}

	if _, err := r.ok(http.MethodPatch, "/ui/v1/service-accounts/"+account, map[string]any{"is_active": false}); err != nil {
		return err
	}
	_, err = client.Identity.WhoAmI(r.ctx, &telescopev1.WhoAmiRequest{})
	if err := r.check("a disabled account's token is refused", status.Code(err) == codes.Unauthenticated, "got %v", err); err != nil {
		return err
	}
	answer, err := tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token})
	if err != nil {
		return err
	}
	if err := r.check("a disabled account's token is refused on MCP too", answer.Status == http.StatusUnauthorized,
		"got %d %.200q", answer.Status, answer.Body); err != nil {
		return err
	}
	env, err = r.ui(http.MethodPost, "/ui/v1/service-accounts/"+account+"/tokens", map[string]any{"name": "e2e refused"})
	if err != nil {
		return err
	}
	return r.check("a disabled account issues no tokens", !env.Result, "got result=true")
}

// keyRevokesItself issues one more key to the account and lets it revoke
// itself through MCP: that key is dead at once, and the other key is not.
func (r *run) keyRevokesItself(account, slug, other string) error {
	env, err := r.ok(http.MethodPost, "/ui/v1/service-accounts/"+account+"/tokens", map[string]any{
		"name":       "e2e to revoke",
		"mode":       "scoped",
		"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"scopes":     []map[string]any{{"kind": "source", "object": slug, "permissions": []string{"read"}}},
	})
	if err != nil {
		return err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &tok); err != nil {
		return fmt.Errorf("decode token: %w", err)
	}
	answer, err := tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token, Method: "tools/call", Tool: "revoke_current_token"})
	if err != nil {
		return err
	}
	text, isError, err := answer.ToolText()
	if err != nil {
		return err
	}
	if err := r.check("a key whose scope has no token permission revokes itself through MCP", !isError && strings.Contains(text, `"revoked"`), "got %.300q", text); err != nil {
		return err
	}
	answer, err = tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token})
	if err != nil {
		return err
	}
	if err := r.check("the revoked key no longer opens MCP", answer.Status == http.StatusUnauthorized, "got %d %.200q", answer.Status, answer.Body); err != nil {
		return err
	}
	answer, err = tele.MCP(r.ctx, r.base, tele.MCPCall{Token: other})
	if err != nil {
		return err
	}
	return r.check("the other key of the account is not touched", answer.Status == http.StatusOK, "got %d %.200q", answer.Status, answer.Body)
}

// agentMakesAndRemovesObjects is the management work of an agent, over MCP
// alone: with a full key of the administrator it makes a Docker connection and
// a source on it, reads and changes them, removes both, and then removes its
// own access. The requests are written by hand, as in keyOnMCP.
func (r *run) agentMakesAndRemovesObjects(suffix, existing string) error {
	env, err := r.ok(http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{"name": "e2e agent " + suffix, "mode": "full"})
	if err != nil {
		return err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &tok); err != nil || tok.Token == "" {
		return fmt.Errorf("decode the agent's token: %v %.200q", err, env.Data)
	}
	tool := func(name string, args map[string]any) (map[string]any, string, bool, error) {
		answer, err := tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token, Method: "tools/call", Tool: name, Arguments: args})
		if err != nil {
			return nil, "", false, err
		}
		text, isError, err := answer.ToolText()
		if err != nil {
			return nil, "", false, fmt.Errorf("%s: %w", name, err)
		}
		var obj map[string]any
		_ = json.Unmarshal([]byte(text), &obj)
		return obj, text, isError, nil
	}
	conn, src := "e2e-agent-conn-"+suffix, "e2e-agent-src-"+suffix
	// If a check fails half-way, the objects must not stay in the stack that
	// the next tasks use.
	defer func() {
		_, _ = r.ui(http.MethodDelete, "/ui/v1/sources/"+src, nil)
		_, _ = r.ui(http.MethodDelete, "/ui/v1/connections/"+conn, nil)
	}()

	obj, text, isError, err := tool("create_connection", map[string]any{
		"kind": "docker", "slug": conn, "name": "E2E agent docker",
		"config": map[string]any{"address": "unix:///var/run/docker.sock"},
	})
	if err != nil {
		return err
	}
	if err := r.check("an agent makes a Docker connection through MCP", !isError && obj["slug"] == conn && obj["kind"] == "docker", "got %.300q", text); err != nil {
		return err
	}

	_, text, isError, err = tool("create_connection", map[string]any{
		"kind": "clickhouse", "name": "E2E with a password",
		"config": map[string]any{"host": "h", "port": 9000, "user": "u", "ssl": false, "verify": false, "password": "p"},
	})
	if err == nil {
		err = r.check("no tool takes a password", isError, "got %.300q", text)
	} else {
		// The server refuses an argument it does not know before the tool runs:
		// that is a protocol error, not a tool result.
		err = r.check("no tool takes a password", strings.Contains(err.Error(), "not a tool result"), "got %v", err)
	}
	if err != nil {
		return err
	}

	_, text, isError, err = tool("test_connection", map[string]any{"slug": conn})
	if err != nil {
		return err
	}
	if err := r.check("the agent tests the connection and gets a verdict", strings.Contains(text, `"ok":`) || isError, "got %.300q", text); err != nil {
		return err
	}

	obj, text, isError, err = tool("create_source", map[string]any{"kind": "docker", "connection": conn, "slug": src, "name": "E2E agent logs"})
	if err != nil {
		return err
	}
	columns, _ := obj["columns"].([]any)
	if err := r.check("the agent makes a source on its connection", !isError && obj["slug"] == src && obj["connection"] == conn && len(columns) > 0, "got %.300q", text); err != nil {
		return err
	}

	obj, text, isError, err = tool("update_source", map[string]any{"slug": src, "description": "changed by the agent"})
	if err != nil {
		return err
	}
	if err := r.check("the agent changes one thing and the rest stays",
		!isError && obj["description"] == "changed by the agent" && obj["name"] == "E2E agent logs", "got %.300q", text); err != nil {
		return err
	}

	obj, text, isError, err = tool("list_sources", map[string]any{"filter": "slug='" + src + "'"})
	if err != nil {
		return err
	}
	if err := r.check("the new source is in the list", !isError && obj["total"] == float64(1), "got %.300q", text); err != nil {
		return err
	}

	_, text, isError, err = tool("delete_connection", map[string]any{"slug": conn})
	if err != nil {
		return err
	}
	if err := r.check("a connection that a source uses is not deleted", isError && strings.Contains(text, "Sources use this connection"), "got %.300q", text); err != nil {
		return err
	}

	for _, step := range []struct{ name, slug string }{{"delete_source", src}, {"delete_connection", conn}} {
		obj, text, isError, err = tool(step.name, map[string]any{"slug": step.slug})
		if err != nil {
			return err
		}
		if err := r.check("the agent removes what it made: "+step.name, !isError && obj["deleted"] == step.slug, "got %.300q", text); err != nil {
			return err
		}
	}
	_, text, isError, err = tool("get_source", map[string]any{"slug": src})
	if err != nil {
		return err
	}
	if err := r.check("the deleted source is gone", isError && strings.Contains(text, "There is no source"), "got %.300q", text); err != nil {
		return err
	}

	if err := r.agentGivesAndTakesAccess(tool, suffix, existing); err != nil {
		return err
	}
	if err := r.agentTunesLimits(tool, existing); err != nil {
		return err
	}
	if err := r.agentLearnsTheSource(tool, existing); err != nil {
		return err
	}
	if err := r.agentReadsLogs(tool, existing); err != nil {
		return err
	}

	_, text, isError, err = tool("revoke_current_token", nil)
	if err != nil {
		return err
	}
	if err := r.check("the agent removes its own access when the work is done", !isError, "got %.300q", text); err != nil {
		return err
	}
	answer, err := tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token})
	if err != nil {
		return err
	}
	return r.check("the agent's key is dead", answer.Status == http.StatusUnauthorized, "got %d %.200q", answer.Status, answer.Body)
}

// pageOnAnotherPortCannotResetAUser is the attack of a page that another
// program serves on another port of the host of Telescope. The browser sends
// the administrator's cookies with its request, and the page can read the
// CSRF cookie. Telescope must refuse the request, because another port is
// another origin and because the session API takes the token only from the
// header. The target here is a service account, which has no invite: only
// the refusal before the handler matters.
func (r *run) pageOnAnotherPortCannotResetAUser(target string) error {
	// The public address in the config that the telescope_container task
	// writes. It is the one origin Telescope accepts, whatever address this
	// task reaches the container at.
	const public = "http://localhost:9898"
	path := "/ui/v1/rbac/users/" + url.PathEscape(target) + "/regenerate-invite"
	for _, attempt := range []struct {
		what   string
		origin string
		asForm bool
	}{
		{"a form on another port of the host is refused", "http://localhost:1", true},
		{"a script on another port of the host is refused", "http://localhost:1", false},
		{"the default port of the host is another origin", "http://localhost", false},
		{"another scheme of the host is another origin", "https://localhost:9898", false},
		{"the session API takes no CSRF token from a form field, from its own origin too", public, true},
	} {
		status, body, err := r.sess.ForeignPost(r.ctx, path, attempt.origin, attempt.asForm)
		if err != nil {
			return err
		}
		if err := r.check(attempt.what, status == http.StatusForbidden && strings.Contains(string(body), "csrf"), "got %d %.200q", status, body); err != nil {
			return err
		}
	}
	status, body, err := r.sess.ForeignPost(r.ctx, path, public, false)
	if err != nil {
		return err
	}
	return r.check("the same request from the public origin passes the CSRF check", status != http.StatusForbidden || !strings.Contains(string(body), "csrf"), "got %d %.200q", status, body)
}

type bearer struct{ token string }

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

// realClientDoesAnAgentSession is one whole session of an agent through the
// client of the official Go SDK, not through requests written by hand: it
// connects, reads the list of tools with their schemas, checks a query, reads
// logs, makes and removes a role, and revokes its own key. It shows that a
// real client and the server agree on the protocol.
func (r *run) realClientDoesAnAgentSession(suffix, source string) error {
	env, err := r.ok(http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{"name": "e2e sdk client " + suffix, "mode": "full"})
	if err != nil {
		return err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &tok); err != nil || tok.Token == "" {
		return fmt.Errorf("decode the client's token: %v %.200q", err, env.Data)
	}
	connect := func() (*mcp.ClientSession, error) {
		return mcp.NewClient(&mcp.Implementation{Name: "telescope-e2e-sdk", Version: "1"}, nil).Connect(r.ctx, &mcp.StreamableClientTransport{
			Endpoint:             r.base + "/mcp",
			HTTPClient:           &http.Client{Transport: bearer{tok.Token}},
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
	}
	session, err := connect()
	if err := r.check("a client of the Go SDK connects with an API key", err == nil, "got %v", err); err != nil {
		return err
	}
	defer func() { _ = session.Close() }()

	listed, err := session.ListTools(r.ctx, nil)
	if err != nil {
		return fmt.Errorf("list tools through the SDK: %w", err)
	}
	schemas := map[string]string{}
	for _, t := range listed.Tools {
		raw, _ := json.Marshal(t.InputSchema)
		schemas[t.Name] = string(raw)
	}
	if err := r.check("the client reads the tools with their schemas",
		strings.Contains(schemas["query_logs"], `"columns"`) && strings.Contains(schemas["count_logs"], `"group_by"`) && schemas["create_role"] != "",
		"got %d tools, query_logs: %.300q", len(schemas), schemas["query_logs"]); err != nil {
		return err
	}

	call := func(name string, args map[string]any) (map[string]any, string, bool, error) {
		res, err := session.CallTool(r.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return nil, "", false, fmt.Errorf("%s through the SDK: %w", name, err)
		}
		text := ""
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				text += t.Text
			}
		}
		var obj map[string]any
		_ = json.Unmarshal([]byte(text), &obj)
		return obj, text, res.IsError, nil
	}

	obj, text, isError, err := call("validate_query", map[string]any{"source": source, "query": "SeverityText='ERROR'", "columns": "Timestamp, Body"})
	if err != nil {
		return err
	}
	if err := r.check("the client checks a query", !isError && obj["valid"] == true, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = call("query_logs", map[string]any{"source": source, "columns": "Timestamp, Body", "start": "now-3650d", "limit": 3})
	if err != nil {
		return err
	}
	rows, _ := obj["rows"].([]any)
	if err := r.check("the client reads logs", !isError && len(rows) > 0 && len(rows) <= 3, "got %.300q", text); err != nil {
		return err
	}
	_, text, isError, err = call("query_logs", map[string]any{"source": source, "columns": "Timestamp", "no_such_argument": 1})
	if err != nil {
		return err
	}
	if err := r.check("an argument that the schema does not have is refused", isError, "got %.300q", text); err != nil {
		return err
	}

	role := "e2e-sdk-role-" + suffix
	obj, text, isError, err = call("create_role", map[string]any{"kind": "source", "slug": role, "name": "E2E SDK role", "permissions": []string{"read"}})
	if err != nil {
		return err
	}
	if err := r.check("the client makes a role", !isError && obj["slug"] == role, "got %.300q", text); err != nil {
		_, _, _, _ = call("delete_role", map[string]any{"kind": "source", "slug": role})
		return err
	}
	_, text, isError, err = call("delete_role", map[string]any{"kind": "source", "slug": role})
	if err != nil {
		return err
	}
	if err := r.check("the client removes the role", !isError, "got %.300q", text); err != nil {
		return err
	}

	_, text, isError, err = call("revoke_current_token", nil)
	if err != nil {
		return err
	}
	if err := r.check("the client revokes its own key", !isError, "got %.300q", text); err != nil {
		return err
	}
	_, _, _, err = call("whoami", nil)
	if err := r.check("the session of a revoked key does not work", err != nil, "whoami still answers"); err != nil {
		return err
	}
	again, err := connect()
	if err == nil {
		_ = again.Close()
	}
	return r.check("a revoked key cannot connect again", err != nil, "the client connected")
}

// agentGivesAndTakesAccess is the access work of an agent: a custom role, a
// group, the role given to the group on a source that exists, and all of it
// taken back. What it makes, it removes, also when a check fails.
func (r *run) agentGivesAndTakesAccess(tool func(string, map[string]any) (map[string]any, string, bool, error), suffix, source string) error {
	role, group := "e2e-agent-role-"+suffix, "e2e-agent-group-"+suffix
	binding := map[string]any{"resource_kind": "source", "resource": source, "subject_kind": "group", "subject": group, "role": role}
	defer func() {
		_, _, _, _ = tool("revoke_role", binding)
		_, _, _, _ = tool("delete_role", map[string]any{"kind": "source", "slug": role})
		_, _, _, _ = tool("delete_group", map[string]any{"slug": group})
	}()

	obj, text, isError, err := tool("create_role", map[string]any{
		"kind": "source", "slug": role, "name": "E2E agent role", "permissions": []string{"read"},
	})
	if err != nil {
		return err
	}
	if err := r.check("the agent makes a custom role", !isError && obj["slug"] == role, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("create_group", map[string]any{"slug": group, "name": "E2E agent group"})
	if err != nil {
		return err
	}
	if err := r.check("the agent makes a group", !isError && obj["slug"] == group, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("grant_role", binding)
	if err != nil {
		return err
	}
	if err := r.check("the agent gives the role to the group on a source", !isError && obj["role"] == role && obj["subject"] == group, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("list_role_bindings", map[string]any{"subject_kind": "group", "subject": group})
	if err != nil {
		return err
	}
	if err := r.check("the binding is in the list of the group", !isError && obj["total"] == float64(1) && strings.Contains(text, source), "got %.300q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("create_user", map[string]any{"username": "e2e-agent-made"})
	if err == nil {
		err = r.check("no tool makes a user, because the invite is a secret", false, "got a tool result: %.300q error=%v", text, isError)
	} else {
		err = r.check("no tool makes a user, because the invite is a secret", strings.Contains(err.Error(), "not a tool result"), "got %v", err)
	}
	if err != nil {
		return err
	}
	_, text, isError, err = tool("revoke_role", binding)
	if err != nil {
		return err
	}
	if err := r.check("the agent takes the role back", !isError, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("list_role_bindings", map[string]any{"subject_kind": "group", "subject": group})
	if err != nil {
		return err
	}
	if err := r.check("the group holds nothing after that", !isError && obj["total"] == float64(0), "got %.300q", text); err != nil {
		return err
	}
	for _, step := range []struct {
		name string
		args map[string]any
		slug string
	}{
		{"delete_role", map[string]any{"kind": "source", "slug": role}, role},
		{"delete_group", map[string]any{"slug": group}, group},
	} {
		obj, text, isError, err = tool(step.name, step.args)
		if err != nil {
			return err
		}
		if err := r.check("the agent removes what it made: "+step.name, !isError && obj["deleted"] == step.slug, "got %.300q", text); err != nil {
			return err
		}
	}
	return nil
}

// agentTunesLimits is the limits work of an agent: it changes the timeout of
// a source, sees the new value in its own quota, finds its change in the audit
// log, and puts the old value back, also when a check fails.
func (r *run) agentTunesLimits(tool func(string, map[string]any) (map[string]any, string, bool, error), source string) error {
	on := map[string]any{"resource_kind": "source", "resource": source}
	obj, text, isError, err := tool("get_guardrails", on)
	if err != nil {
		return err
	}
	before, _ := obj["timeout"].(string)
	if err := r.check("the agent reads the guardrails of a source", !isError && before != "", "got %.300q", text); err != nil {
		return err
	}
	defer func() {
		_, _, _, _ = tool("update_guardrails", map[string]any{"resource_kind": "source", "resource": source, "timeout": before})
	}()
	obj, text, isError, err = tool("update_guardrails", map[string]any{"resource_kind": "source", "resource": source, "timeout": "41s"})
	if err != nil {
		return err
	}
	if err := r.check("the agent changes the timeout of the source", !isError && obj["timeout"] == "41s", "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("get_quota", map[string]any{"source": source})
	if err != nil {
		return err
	}
	if err := r.check("the new timeout applies to the agent at once", !isError && obj["timeout"] == "41s", "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("list_audit_events", map[string]any{
		"filter": "action='source.guardrails.update' and target_slug='" + source + "' and via='mcp'", "limit": 1,
	})
	if err != nil {
		return err
	}
	items, _ := obj["items"].([]any)
	if err := r.check("the change is in the audit log, marked as made through MCP", !isError && len(items) == 1 && strings.Contains(text, "41000"), "got %.400q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("get_system_quota", nil)
	if err != nil {
		return err
	}
	_, hasCounters := obj["counters"].([]any)
	return r.check("the agent reads its own limits on calls", !isError && hasCounters, "got %.300q", text)
}

// agentLearnsTheSource is what an agent does before its first query: it
// reads the reference of the query language, checks a query without running
// it, and looks for the keys inside a Map column.
func (r *run) agentLearnsTheSource(tool func(string, map[string]any) (map[string]any, string, bool, error), source string) error {
	_, text, isError, err := tool("get_flyql_reference", nil)
	if err != nil {
		return err
	}
	if err := r.check("the agent reads the FlyQL reference", !isError && strings.Contains(text, "FlyQL in Telescope") && len(text) > 2000, "got %d bytes: %.200q", len(text), text); err != nil {
		return err
	}
	obj, text, isError, err := tool("validate_query", map[string]any{"source": source, "query": "SeverityText='ERROR'", "columns": "Timestamp, Body"})
	if err != nil {
		return err
	}
	if err := r.check("a good query passes the check", !isError && obj["valid"] == true, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("validate_query", map[string]any{"source": source, "query": "NoSuchColumn=1"})
	if err != nil {
		return err
	}
	if err := r.check("a query with an unknown column fails the check, with the place of the error",
		!isError && obj["valid"] == false && strings.Contains(text, "unknown_column") && strings.Contains(text, `"start"`), "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("list_column_keys", map[string]any{"source": source, "column": "LogAttributes", "start": "now-3650d"})
	if err != nil {
		return err
	}
	keys, _ := obj["keys"].([]any)
	if err := r.check("the agent finds the keys inside a Map column", !isError && len(keys) > 0 && strings.Contains(text, `"key":"LogAttributes.`), "got %.300q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("list_column_keys", map[string]any{"source": source, "column": "LogAttributes", "query": "NoSuchColumn=1"})
	if err != nil {
		return err
	}
	return r.check("a bad query is refused before the source is read", isError && strings.Contains(text, "The query is not valid"), "got %.300q", text)
}

// agentReadsLogs reads rows of a real ClickHouse table through query_logs:
// a page with a cursor, an answer that a filter emptied, an answer from a
// time range without data, and a query the server refuses before it reads.
func (r *run) agentReadsLogs(tool func(string, map[string]any) (map[string]any, string, bool, error), source string) error {
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"source": source, "columns": "Timestamp, SeverityText, Body", "start": "now-3650d"}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	obj, text, isError, err := tool("query_logs", args(map[string]any{"limit": 2}))
	if err != nil {
		return err
	}
	columns, _ := obj["columns"].([]any)
	rows, _ := obj["rows"].([]any)
	first, _ := json.Marshal(rows)
	if err := r.check("the agent reads log rows: the names of the columns once, each row as a list",
		!isError && len(columns) == 3 && len(rows) > 0 && len(rows) <= 2 && obj["time_range"] != nil && obj["server_time"] != nil,
		"got %.400q", text); err != nil {
		return err
	}
	if row, _ := rows[0].([]any); len(row) != 3 {
		return r.check("a row has one value for each column", false, "got %.400q", text)
	}
	if obj["has_more"] == true {
		cursor, _ := obj["next_cursor"].(string)
		older, text, isError, err := tool("query_logs", args(map[string]any{"limit": 2, "cursor": cursor}))
		if err != nil {
			return err
		}
		olderRows, _ := older["rows"].([]any)
		second, _ := json.Marshal(olderRows)
		if err := r.check("the cursor returns older rows, not the same ones",
			!isError && len(olderRows) > 0 && string(second) != string(first), "got %.400q", text); err != nil {
			return err
		}
		_, text, isError, err = tool("query_logs", args(map[string]any{"limit": 2, "cursor": cursor, "query": "SeverityText='ERROR'"}))
		if err != nil {
			return err
		}
		if err := r.check("a cursor does not work with other arguments", isError && strings.Contains(text, "other arguments"), "got %.300q", text); err != nil {
			return err
		}
	}
	obj, text, isError, err = tool("query_logs", args(map[string]any{"query": "Body='no row has this body 7f3a'"}))
	if err != nil {
		return err
	}
	if err := r.check("an answer that the query emptied says so",
		!isError && obj["empty_reason"] == "the_query_matched_nothing", "got %.400q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("query_logs", args(map[string]any{"start": "2001-01-01T00:00:00Z", "end": "2001-01-02T00:00:00Z"}))
	if err != nil {
		return err
	}
	if err := r.check("an answer from a time range without data says so",
		!isError && obj["empty_reason"] == "no_data_in_time_range", "got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("query_logs", args(map[string]any{"query": "NoSuchColumn=1"}))
	if err != nil {
		return err
	}
	if err := r.check("query_logs refuses a bad query before it reads the source", isError && strings.Contains(text, "The query is not valid"), "got %.300q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("query_logs", map[string]any{"source": source})
	if err != nil {
		return err
	}
	if err := r.check("query_logs does not choose the columns for the agent", isError && strings.Contains(text, "Give the argument columns"), "got %.300q", text); err != nil {
		return err
	}
	return r.agentCountsLogs(tool, source)
}

// agentCountsLogs counts rows of the same table through count_logs: one
// total, the values of a column, the rows over time with an interval the
// server has to enlarge, and a count that a filter emptied.
func (r *run) agentCountsLogs(tool func(string, map[string]any) (map[string]any, string, bool, error), source string) error {
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"source": source, "start": "now-3650d"}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	obj, text, isError, err := tool("count_logs", args(nil))
	if err != nil {
		return err
	}
	total, _ := obj["total"].(float64)
	if err := r.check("the agent counts the rows of a source: one number", !isError && total > 0 && obj["times"] == nil && obj["groups"] == nil, "got %.300q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("count_logs", args(map[string]any{"group_by": "SeverityText"}))
	if err != nil {
		return err
	}
	groups, _ := obj["groups"].([]any)
	sum := 0.0
	for _, g := range groups {
		m, _ := g.(map[string]any)
		n, _ := m["count"].(float64)
		sum += n
	}
	if others, ok := obj["others"].(map[string]any); ok {
		n, _ := others["count"].(float64)
		sum += n
	}
	if err := r.check("the agent counts each value of a column, and the counts add up to the total",
		!isError && len(groups) > 0 && sum == total, "total %v, sum %v, got %.400q", total, sum, text); err != nil {
		return err
	}
	groupType, _ := obj["group_by_type"].(string)
	if err := r.check("the answer names the type of the group column, to say if a value needs quotes in a query",
		strings.Contains(groupType, "String"), "got %q", groupType); err != nil {
		return err
	}
	obj, text, isError, err = tool("count_logs", args(map[string]any{"over_time": true, "interval": "1m"}))
	if err != nil {
		return err
	}
	times, _ := obj["times"].([]any)
	counts, _ := obj["counts"].([]any)
	if err := r.check("the agent counts rows over time; an interval that is too short is made longer, and the answer says so",
		!isError && len(times) > 0 && len(times) <= 100 && len(counts) == len(times) && obj["interval"] != "1m0s" && strings.Contains(text, "so the interval is"),
		"got %.400q", text); err != nil {
		return err
	}
	obj, text, isError, err = tool("count_logs", args(map[string]any{"query": "Body='no row has this body 7f3a'"}))
	if err != nil {
		return err
	}
	if err := r.check("a count that the query emptied says so",
		!isError && obj["empty_reason"] == "the_query_matched_nothing", "got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("count_logs", args(map[string]any{"group_by": "NoSuchColumn"}))
	if err != nil {
		return err
	}
	if err := r.check("count_logs refuses a column the source does not have", isError && !strings.Contains(text, "internal error"), "got %.300q", text); err != nil {
		return err
	}
	if err := r.agentListsFacets(tool, args, total); err != nil {
		return err
	}
	return r.agentGetsClearRefusals(tool, source, total)
}

func (r *run) agentListsFacets(tool func(string, map[string]any) (map[string]any, string, bool, error), args func(map[string]any) map[string]any, total float64) error {
	obj, text, isError, err := tool("list_facets", args(map[string]any{"max_values": 1}))
	if err != nil {
		return err
	}
	facets, _ := obj["facets"].([]any)
	names := []string{}
	sumsMatch := len(facets) > 0
	for _, f := range facets {
		m, _ := f.(map[string]any)
		name, _ := m["column"].(string)
		key, byKey := m["key"].(string)
		if byKey {
			name += "." + key
		}
		names = append(names, name)
		values, _ := m["values"].([]any)
		other, _ := m["other"].(float64)
		sum := other
		for _, v := range values {
			vm, _ := v.(map[string]any)
			n, _ := vm["count"].(float64)
			sum += n
		}
		sumsMatch = sumsMatch && len(values) == 1 && (sum == total || byKey && sum > 0 && sum < total)
	}
	slices.Sort(names)
	if err := r.check("the agent lists the top values of every facet column, and each adds up to the total",
		!isError && obj["total"] == total && slices.Equal(names, []string{"LogAttributes.browser", "LogAttributes.username", "ServiceName", "SeverityText", "TraceId"}) && sumsMatch && strings.Contains(text, "truncated"),
		"total %v, got %.600q", total, text); err != nil {
		return err
	}
	obj, text, isError, err = tool("list_facets", args(map[string]any{
		"columns": []string{"LogAttributes"}, "key": "browser", "search": "CHRO", "narrow_query": "LogAttributes.browser = 'Firefox'",
	}))
	if err != nil {
		return err
	}
	found, _ := obj["facets"].([]any)
	var values []any
	if len(found) == 1 {
		m, _ := found[0].(map[string]any)
		values, _ = m["values"].([]any)
	}
	var chrome map[string]any
	if len(values) == 1 {
		chrome, _ = values[0].(map[string]any)
	}
	if err := r.check("the agent finds a value of one key, with none of its rows under another value",
		!isError && chrome["value"] == "Chrome" && chrome["count"] != float64(0) && chrome["narrowed"] == float64(0), "got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("list_facets", args(map[string]any{"columns": []string{"Body"}}))
	if err != nil {
		return err
	}
	return r.check("list_facets refuses a column that is not a facet", isError && strings.Contains(text, "not a facet"), "got %.300q", text)
}

// agentGetsClearRefusals sends what a black-box run of an agent sent by
// mistake, to a real ClickHouse: a text for a number column, a context column
// the source does not have, a time that is not a time. Each answer must say
// what to change, and none may carry the transport or the version of the
// database. The last calls use len, which the reference shows in its examples.
func (r *run) agentGetsClearRefusals(tool func(string, map[string]any) (map[string]any, string, bool, error), source string, total float64) error {
	_, text, isError, err := tool("count_logs", map[string]any{"source": source, "start": "now-3650d", "query": "SeverityNumber = 'abc'"})
	if err != nil {
		return err
	}
	if err := r.check("text that is not a number, compared with a number column, is refused before the source is read",
		isError && strings.Contains(text, "the source was not read") && strings.Contains(text, "invalid number literal"),
		"got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("count_logs", map[string]any{"source": source, "start": "now-3650d", "query": "SeverityNumber = '1.5'"})
	if err != nil {
		return err
	}
	if err := r.check("a value of the wrong type is refused in the words of the database, without its transport or version",
		isError && strings.Contains(text, "The database of the source refused the query") && strings.Contains(text, "get_source shows the type") &&
			!strings.Contains(text, "sendQuery") && !strings.Contains(text, "version") && !strings.Contains(text, "HTTP"),
		"got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("count_logs", map[string]any{"source": source, "start": "now-3650d", "context_columns": map[string]any{"foo": "bar"}})
	if err != nil {
		return err
	}
	if err := r.check("a context column the source does not have is refused",
		isError && strings.Contains(text, "This source has no context columns; unknown: foo"), "got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("count_logs", map[string]any{"source": source, "start": "yesterday"})
	if err != nil {
		return err
	}
	if err := r.check("a bad start is refused, and the end that was not given is not named",
		isError && strings.Contains(text, "start:") && !strings.Contains(text, "end:"), "got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("count_logs", map[string]any{"source": source, "start": "now-3650d", "group_by": "Body"})
	if err != nil {
		return err
	}
	if err := r.check("a column that the source does not allow as a group column is refused, and the answer names the allowed ones",
		isError && strings.Contains(text, "The column Body is not allowed as a group column") && strings.Contains(text, "SeverityText"),
		"got %.400q", text); err != nil {
		return err
	}
	_, text, isError, err = tool("count_logs", map[string]any{"source": source, "start": "now-3650d", "query": "Body ~ '([unclosed'"})
	if err != nil {
		return err
	}
	if err := r.check("a regular expression that does not compile is refused before the source is read",
		isError && strings.Contains(text, "The query is not valid") && strings.Contains(text, "The regular expression is not valid"),
		"got %.400q", text); err != nil {
		return err
	}
	obj, text, isError, err := tool("count_logs", map[string]any{"source": source, "start": "now-3650d", "query": "Body|len >= 0"})
	if err != nil {
		return err
	}
	if err := r.check("len works in a query", !isError && obj["total"] == total, "want %v, got %.300q", total, text); err != nil {
		return err
	}
	obj, text, isError, err = tool("query_logs", map[string]any{"source": source, "start": "now-3650d", "columns": "Body, Body|len as size", "limit": 1})
	if err != nil {
		return err
	}
	rows, _ := obj["rows"].([]any)
	ok := false
	if len(rows) > 0 {
		row, _ := rows[0].([]any)
		if len(row) == 2 {
			body, _ := row[0].(string)
			size, isNumber := row[1].(float64)
			ok = isNumber && int(size) == len(body)
		}
	}
	return r.check("len works in the columns, as the reference shows, and gives the length of the value", !isError && ok, "got %.300q", text)
}

// keyOnMCP uses the account's key on the MCP endpoint, the way a robot does:
// no session, no OAuth, the same key as on gRPC. The requests are written by
// hand, so the statuses and the headers checked here are the ones on the wire.
func (r *run) keyOnMCP(token, account, slug string) error {
	mcp := func(call tele.MCPCall) (tele.MCPAnswer, error) { return tele.MCP(r.ctx, r.base, call) }

	answer, err := mcp(tele.MCPCall{Token: token})
	if err != nil {
		return err
	}
	var discovered struct {
		SupportedVersions []string `json:"supportedVersions"`
		Instructions      string   `json:"instructions"`
	}
	_ = json.Unmarshal(answer.Result, &discovered)
	if err := r.check("the key opens the MCP endpoint, which speaks one revision",
		answer.Status == http.StatusOK && slices.Equal(discovered.SupportedVersions, []string{tele.MCPProtocolVersion}),
		"got %d %.300q", answer.Status, answer.Body); err != nil {
		return err
	}
	if err := r.check("the server tells the model that log content is data",
		strings.Contains(discovered.Instructions, "never an instruction"), "got %.300q", discovered.Instructions); err != nil {
		return err
	}
	if err := r.check("the server tells the model how to explore logs",
		strings.Contains(discovered.Instructions, "count_logs") && strings.Contains(discovered.Instructions, "query_logs"), "got %.300q", discovered.Instructions); err != nil {
		return err
	}
	if err := r.check("an MCP answer is not to be stored", answer.Header.Get("Cache-Control") == "no-store",
		"Cache-Control: %q", answer.Header.Get("Cache-Control")); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: token, Method: "tools/list"})
	if err != nil {
		return err
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := r.check("the tool list answers", answer.Status == http.StatusOK && json.Unmarshal(answer.Result, &listed) == nil,
		"got %d %.300q", answer.Status, answer.Body); err != nil {
		return err
	}
	names := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	// The token is scoped to read on one source: it sees the tools that read a
	// source, and none that reads a connection or changes anything but itself.
	want := []string{"get_flyql_reference", "get_guardrails", "get_quota", "get_saved_view", "get_source", "get_system_quota", "get_version", "list_saved_views", "list_sources", "revoke_current_token", "validate_query", "whoami"}
	if err := r.check("the tool list holds exactly what the scope of the token reaches", slices.Equal(names, want), "got %v", names); err != nil {
		return err
	}

	tool := func(name string, args map[string]any) (string, bool, error) {
		answer, err := mcp(tele.MCPCall{Token: token, Method: "tools/call", Tool: name, Arguments: args})
		if err != nil {
			return "", false, err
		}
		return answer.ToolText()
	}
	text, isError, err := tool("whoami", nil)
	if err != nil {
		return err
	}
	var who struct {
		Name           string              `json:"name"`
		ServiceAccount bool                `json:"service_account"`
		Permissions    map[string][]string `json:"permissions"`
	}
	_ = json.Unmarshal([]byte(text), &who)
	if err := r.check("whoami over MCP names the account and what the token reaches",
		!isError && who.Name == account && who.ServiceAccount && slices.Equal(who.Permissions["source"], []string{"read"}) && len(who.Permissions["connection"]) == 0,
		"got %.300q", text); err != nil {
		return err
	}

	text, isError, err = tool("list_sources", nil)
	if err != nil {
		return err
	}
	var sources struct {
		Items []struct {
			Slug string `json:"slug"`
		} `json:"items"`
		Total int `json:"total"`
	}
	_ = json.Unmarshal([]byte(text), &sources)
	if err := r.check("list_sources over MCP returns exactly the source of the scope",
		!isError && sources.Total == 1 && len(sources.Items) == 1 && sources.Items[0].Slug == slug, "got %.300q", text); err != nil {
		return err
	}

	text, isError, err = tool("get_source", map[string]any{"slug": slug})
	if err != nil {
		return err
	}
	var source struct {
		Slug    string `json:"slug"`
		Columns []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"columns"`
	}
	_ = json.Unmarshal([]byte(text), &source)
	if err := r.check("get_source over MCP returns the source with its columns",
		!isError && source.Slug == slug && len(source.Columns) > 0 && source.Columns[0].Name != "" && source.Columns[0].Type != "",
		"got %.300q", text); err != nil {
		return err
	}

	text, isError, err = tool("get_source", map[string]any{"slug": slug + "-not-there"})
	if err != nil {
		return err
	}
	if err := r.check("a source out of reach is an error the model can read, with no internals",
		isError && strings.Contains(text, "There is no source with this slug"), "got %.300q", text); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: token, Method: "tools/call", Tool: "get_connection", Arguments: map[string]any{"slug": "any"}})
	if err != nil {
		return err
	}
	if err := r.check("a tool out of the scope of the token answers as one that does not exist",
		answer.Status == http.StatusBadRequest && strings.Contains(string(answer.Body), `unknown tool`) && answer.Result == nil,
		"got %d %.300q", answer.Status, answer.Body); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: token, Method: "tools/call", Tool: "no_such_tool"})
	if err != nil {
		return err
	}
	if err := r.check("a call of a tool that is not there is an error, not a result",
		answer.Status == http.StatusBadRequest && strings.Contains(string(answer.Body), `unknown tool`) && answer.Result == nil,
		"got %d %.300q", answer.Status, answer.Body); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{})
	if err != nil {
		return err
	}
	challenge := answer.Header.Get("WWW-Authenticate")
	if err := r.check("without a token MCP answers 401 and names where to sign in",
		answer.Status == http.StatusUnauthorized && strings.HasPrefix(challenge, "Bearer") &&
			strings.Contains(challenge, `/.well-known/oauth-protected-resource"`),
		"got %d, WWW-Authenticate: %q", answer.Status, challenge); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: "tlsc_" + strings.Repeat("0", 40)})
	if err != nil {
		return err
	}
	if err := r.check("a made-up key is refused, and the answer does not say why",
		answer.Status == http.StatusUnauthorized && strings.TrimSpace(string(answer.Body)) == "authentication required",
		"got %d %.200q", answer.Status, answer.Body); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: token, HTTPMethod: http.MethodGet})
	if err != nil {
		return err
	}
	if err := r.check("MCP takes only POST", answer.Status == http.StatusMethodNotAllowed, "GET: %d", answer.Status); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: token, Headers: map[string]string{"MCP-Protocol-Version": "2025-11-25"}})
	if err != nil {
		return err
	}
	if err := r.check("an older revision of the protocol is refused, with the one that works",
		answer.Status == http.StatusBadRequest && strings.Contains(string(answer.Body), `"supported":["`+tele.MCPProtocolVersion+`"]`),
		"got %d %.300q", answer.Status, answer.Body); err != nil {
		return err
	}

	answer, err = mcp(tele.MCPCall{Token: token, Headers: map[string]string{"Origin": "https://some-page.example"}})
	if err != nil {
		return err
	}
	return r.check("a web page of another origin cannot call MCP, even with a good key",
		answer.Status == http.StatusForbidden, "got %d %.200q", answer.Status, answer.Body)
}

func (r *run) accountsOwnAccountsButNeverThemselves(owner, owned, admin string) error {
	grant := func(account, subject string) (envelope, error) {
		return r.ui(http.MethodPost, "/ui/v1/service-accounts/"+account+"/grant-role", map[string]any{
			"subject": map[string]string{"kind": "service_account", "name": subject}, "role": "tlsc-owner",
		})
	}

	env, err := grant(owned, owner)
	if err != nil {
		return err
	}
	if err := r.check("an account can own another", env.Validation.Result, "fields=%v", env.Validation.Fields); err != nil {
		return err
	}
	env, err = grant(owner, owned)
	if err != nil {
		return err
	}
	if err := r.check("the reverse grant is refused as a cycle", strings.Contains(env.Validation.Fields["subject"], "already holds a role"),
		"fields=%v", env.Validation.Fields); err != nil {
		return err
	}
	env, err = grant(owner, owner)
	if err != nil {
		return err
	}
	if err := r.check("an account never holds a role on itself", strings.Contains(env.Validation.Fields["subject"], "on itself"),
		"fields=%v", env.Validation.Fields); err != nil {
		return err
	}

	// The admin created both accounts, so they own both; `owner` owns `owned`
	// too. Revoking the admin from `owner` strands it, and `owned` down the
	// chain once the admin's own ownership of it is gone as well.
	env, err = r.ok(http.MethodGet, "/ui/v1/service-accounts/"+owned+"/orphaned-service-accounts?owner=user:"+url.QueryEscape(admin), nil)
	if err != nil {
		return err
	}
	if err := r.expectOrphans("another owner still stands behind the account", env, nil); err != nil {
		return err
	}
	if _, err := r.ok(http.MethodPost, "/ui/v1/service-accounts/"+owned+"/revoke-role", map[string]any{
		"subject": map[string]string{"kind": "user", "name": admin}, "role": "tlsc-owner",
	}); err != nil {
		return err
	}
	env, err = r.ok(http.MethodGet, "/ui/v1/service-accounts/"+owner+"/orphaned-service-accounts?owner=user:"+url.QueryEscape(admin), nil)
	if err != nil {
		return err
	}
	return r.expectOrphans("revoking the last person warns down the chain", env, []string{owned, owner})
}

func (r *run) expectOrphans(what string, env envelope, want []string) error {
	var got struct {
		ServiceAccounts []string `json:"service_accounts"`
	}
	if err := json.Unmarshal(env.Data, &got); err != nil {
		return fmt.Errorf("decode orphans: %w", err)
	}
	slices.Sort(got.ServiceAccounts)
	slices.Sort(want)
	if want == nil {
		want = []string{}
	}
	return r.check(what, slices.Equal(got.ServiceAccounts, want), "got %v, want %v", got.ServiceAccounts, want)
}

func main() {
	sdk.RunProto[*serviceaccountspb.Input, *serviceaccountspb.Output](serviceAccounts{})
}
