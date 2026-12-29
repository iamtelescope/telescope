package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	grpcapipb "github.com/iamtelescope/telescope-e2e/tasks/grpc_api"
)

const tokenEnv = "TELESCOPE_GRPC_TOKEN"

var wantServices = []string{
	"telescope.v1.AccessService",
	"telescope.v1.AuditService",
	"telescope.v1.ConnectionService",
	"telescope.v1.GroupService",
	"telescope.v1.IdentityService",
	"telescope.v1.GuardrailService",
	"telescope.v1.RoleService",
	"telescope.v1.SavedViewService",
	"telescope.v1.ServiceAccountService",
	"telescope.v1.SourceService",
	"telescope.v1.SystemSettingsService",
	"telescope.v1.TokenService",
	"telescope.v1.UserService",
}

type grpcAPI struct{}

type rpcError struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Details []json.RawMessage `json:"details"`
}

type run struct {
	ctx     context.Context
	image   string
	network string
	target  string
	token   string
	passed  int
	user    string
}

// grpcurl runs one grpcurl invocation in a throwaway container on the suite
// network. The token travels in the environment, never on a command line, and
// the request body on stdin, so nothing needs shell quoting.
func (r *run) grpcurl(withToken bool, body string, args ...string) (stdout, stderr string, err error) {
	full := []string{"run", "--rm", "-i", "--network", r.network}
	flags := []string{"-plaintext", "-format-error"}
	if withToken {
		full = append(full, "-e", tokenEnv)
		flags = append(flags, "-expand-headers", "-H", "authorization: Bearer ${"+tokenEnv+"}")
	}
	if body != "" {
		flags = append(flags, "-d", "@")
	}
	full = append(full, r.image)
	full = append(full, flags...)
	full = append(full, r.target)
	full = append(full, args...)

	cmd := exec.CommandContext(r.ctx, "docker", full...)
	cmd.Env = append(os.Environ(), tokenEnv+"="+r.token)
	cmd.Stdin = strings.NewReader(body)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err = cmd.Run()
	return strings.TrimSpace(out.String()), strings.TrimSpace(errb.String()), err
}

// names reports whether a BadRequest detail of the status points at field.
func (st rpcError) names(field string) bool {
	raw, _ := json.Marshal(st.Details)
	return strings.Contains(string(raw), `"field":"`+field+`"`)
}

// call is a request that must succeed; the reply is decoded into out.
func (r *run) call(method string, req any, out any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	stdout, stderr, err := r.grpcurl(true, string(body), "telescope.v1."+method)
	if err != nil {
		return fmt.Errorf("%s: %v: %s", method, err, stderr)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(stdout), out); err != nil {
		return fmt.Errorf("%s: reply is not JSON: %.300s", method, stdout)
	}
	return nil
}

// refused is a request that must fail; it hands back the gRPC status.
func (r *run) refused(withToken bool, method string, req any) (rpcError, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return rpcError{}, err
	}
	stdout, stderr, err := r.grpcurl(withToken, string(body), "telescope.v1."+method)
	if err == nil {
		return rpcError{}, fmt.Errorf("%s: expected a refusal, got %.300s", method, stdout)
	}
	var st rpcError
	if jerr := json.Unmarshal([]byte(stderr), &st); jerr != nil {
		return rpcError{}, fmt.Errorf("%s: refusal is not a JSON status: %.300s", method, stderr)
	}
	return st, nil
}

func (r *run) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	r.passed++
	return nil
}

func (r *run) refusedWith(what string, code int, withToken bool, method string, req any) (rpcError, error) {
	st, err := r.refused(withToken, method, req)
	if err != nil {
		return st, err
	}
	return st, r.check(what, st.Code == code, "want code %d, got %d (%s)", code, st.Code, st.Message)
}

func runID(prefix string) string {
	return prefix + strconv.FormatInt(time.Now().UnixNano(), 36)
}

const (
	codeInvalidArgument    = 3
	codeNotFound           = 5
	codeFailedPrecondition = 9
	codePermissionDenied   = 7
	codeUnauthenticated    = 16
	codeUnavailable        = 14

	codeResourceExhausted = 8
)

type subject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type resource struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

func source(slug string) resource {
	return resource{Kind: "RESOURCE_KIND_SOURCE", Name: slug}
}

type binding struct {
	Resource   resource `json:"resource"`
	Subject    subject  `json:"subject"`
	Role       string   `json:"role"`
	CreateTime string   `json:"createTime"`
}

type group struct {
	Slug        string `json:"slug"`
	UID         string `json:"uid"`
	Name        string `json:"name"`
	MemberCount int    `json:"memberCount"`
}

func (grpcAPI) Execute(ctx context.Context, in *grpcapipb.Input) (*grpcapipb.Output, error) {
	network := in.GetNetwork().GetNetworkName()
	container := in.GetTelescope().GetContainerName()
	token := in.GetPrepared().GetApiToken()
	sourceSlug := in.GetSource().GetSlug()
	switch {
	case network == "":
		return nil, fmt.Errorf("network dependency missing")
	case container == "":
		return nil, fmt.Errorf("telescope dependency missing")
	case token == "":
		return nil, fmt.Errorf("prepare_telescope gave no API token")
	case sourceSlug == "":
		return nil, fmt.Errorf("source dependency missing")
	}
	image := in.GetImage()
	if image == "" {
		image = "fullstorydev/grpcurl:v1.9.1"
	}
	port := in.GetGrpcPort()
	if port == 0 {
		port = 9900
	}
	r := &run{ctx: ctx, image: image, network: network, target: container + ":" + strconv.Itoa(int(port)), token: token}

	if err := r.services(); err != nil {
		return nil, err
	}
	me, err := r.identity()
	if err != nil {
		return nil, err
	}
	if err := r.sources(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.queries(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.roles(); err != nil {
		return nil, err
	}
	if err := r.groupOnSource(me, sourceSlug); err != nil {
		return nil, err
	}
	if err := r.serviceAccount(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.tokens(); err != nil {
		return nil, err
	}
	if err := r.connectionsAndSources(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.scope(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.rowFilter(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.browse(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.users(); err != nil {
		return nil, err
	}
	if err := r.guardrailOverrides(me, sourceSlug); err != nil {
		return nil, err
	}
	if err := r.systemGuardrails(); err != nil {
		return nil, err
	}
	if err := r.systemSettings(); err != nil {
		return nil, err
	}
	if err := r.audit(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.filters(sourceSlug); err != nil {
		return nil, err
	}
	if err := r.parity(me, sourceSlug); err != nil {
		return nil, err
	}
	if err := r.conditional(); err != nil {
		return nil, err
	}
	return &grpcapipb.Output{ChecksPassed: int32(r.passed)}, nil
}

func (r *run) services() error {
	stdout, stderr, err := r.grpcurl(false, "", "list")
	if err != nil {
		return fmt.Errorf("grpcurl list: %v: %s", err, stderr)
	}
	listed := strings.Fields(stdout)
	var missing []string
	for _, s := range wantServices {
		if !slices.Contains(listed, s) {
			missing = append(missing, s)
		}
	}
	if err := r.check("reflection lists every service", len(missing) == 0, "missing %v in %v", missing, listed); err != nil {
		return err
	}
	_, err = r.refusedWith("a call without a token is refused", codeUnauthenticated, false, "IdentityService/WhoAmi", struct{}{})
	return err
}

func (r *run) identity() (subject, error) {
	var me subject
	if err := r.call("IdentityService/WhoAmi", struct{}{}, &me); err != nil {
		return me, err
	}
	if err := r.check("the token belongs to the admin", me.Kind == "SUBJECT_KIND_USER" && me.Name != "", "got %+v", me); err != nil {
		return me, err
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := r.call("IdentityService/GetVersion", struct{}{}, &version); err != nil {
		return me, err
	}
	return me, r.check("the server reports a version", version.Version != "", "empty version")
}

func (r *run) sources(slug string) error {
	var list struct {
		Sources []struct {
			Slug string `json:"slug"`
		} `json:"sources"`
	}
	if err := r.call("SourceService/ListSources", map[string]any{"pageSize": 200}, &list); err != nil {
		return err
	}
	found := slices.ContainsFunc(list.Sources, func(s struct {
		Slug string `json:"slug"`
	}) bool {
		return s.Slug == slug
	})
	if err := r.check("the created source is listed", found, "%q not in %+v", slug, list.Sources); err != nil {
		return err
	}
	var got struct {
		Slug string `json:"slug"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": slug}, &got); err != nil {
		return err
	}
	if err := r.check("the source reads back by slug", got.Slug == slug, "got %q", got.Slug); err != nil {
		return err
	}
	_, err := r.refusedWith("a missing source is NOT_FOUND", codeNotFound, true, "SourceService/GetSource", map[string]any{"slug": "no-such-source-e2e"})
	return err
}

func (r *run) roles() error {
	var list struct {
		Roles []struct {
			Kind string `json:"kind"`
			Slug string `json:"slug"`
		} `json:"roles"`
	}
	if err := r.call("RoleService/ListRoles", map[string]any{"filter": `kind = "RESOURCE_KIND_SOURCE"`, "pageSize": 200}, &list); err != nil {
		return err
	}
	viewer := false
	for _, role := range list.Roles {
		if role.Kind != "RESOURCE_KIND_SOURCE" {
			return r.check("the kind filter holds", false, "got a %s role", role.Kind)
		}
		viewer = viewer || role.Slug == "tlsc-viewer"
	}
	if err := r.check("source roles include viewer", viewer, "got %+v", list.Roles); err != nil {
		return err
	}
	var role struct {
		Slug        string   `json:"slug"`
		Name        string   `json:"name"`
		Builtin     bool     `json:"builtin"`
		Permissions []string `json:"permissions"`
	}
	if err := r.call("RoleService/GetRole", map[string]any{"kind": "RESOURCE_KIND_SOURCE", "slug": "tlsc-viewer"}, &role); err != nil {
		return err
	}
	return r.check("the viewer role reads back with read",
		role.Slug == "tlsc-viewer" && role.Name == "Viewer" && role.Builtin && slices.Contains(role.Permissions, "read"), "got %+v", role)
}

func (r *run) groupOnSource(me subject, sourceSlug string) error {
	slug := "e2e-grpc-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	st, err := r.refusedWith("a bad slug is INVALID_ARGUMENT", codeInvalidArgument, true, "GroupService/CreateGroup",
		map[string]any{"group": map[string]any{"slug": "Not A Slug", "name": "x"}})
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(st.Details)
	if err := r.check("the refusal names the field", strings.Contains(string(raw), "group.slug"), "details %s", raw); err != nil {
		return err
	}

	var g group
	if err := r.call("GroupService/CreateGroup", map[string]any{"group": map[string]any{"slug": slug, "name": "E2E gRPC"}}, &g); err != nil {
		return err
	}
	defer func() {
		if err := r.call("GroupService/DeleteGroup", map[string]any{"slug": slug}, nil); err != nil {
			sdk.Logger().Warn("group cleanup failed", "slug", slug, "err", err)
		}
	}()
	if err := r.check("the group is created with a uid", g.Slug == slug && g.UID != "", "got %+v", g); err != nil {
		return err
	}
	var renamed group
	if err := r.call("GroupService/UpdateGroup", map[string]any{"group": map[string]any{"slug": slug, "name": "E2E gRPC renamed"}, "updateMask": map[string]any{"paths": []string{"name"}}}, &renamed); err != nil {
		return err
	}
	var got group
	if err := r.call("GroupService/GetGroup", map[string]any{"slug": slug}, &got); err != nil {
		return err
	}
	if err := r.check("the group rename reads back", renamed.Name == "E2E gRPC renamed" && got.Name == renamed.Name && got.UID == g.UID, "update %+v, get %+v", renamed, got); err != nil {
		return err
	}

	member := subject{Kind: "SUBJECT_KIND_USER", Name: me.Name}
	if err := r.call("GroupService/AddGroupMembers", map[string]any{"group": slug, "members": []subject{member}}, nil); err != nil {
		return err
	}
	var mine struct {
		Groups []group `json:"groups"`
	}
	if err := r.call("GroupService/ListGroups", map[string]any{"member": member, "pageSize": 200}, &mine); err != nil {
		return err
	}
	in := slices.ContainsFunc(mine.Groups, func(x group) bool { return x.Slug == slug && x.MemberCount == 1 })
	if err := r.check("the member filter finds the group", in, "%q not in %+v", slug, mine.Groups); err != nil {
		return err
	}

	grant := map[string]any{"resource": source(sourceSlug), "subject": subject{Kind: "SUBJECT_KIND_GROUP", Name: slug}, "role": "tlsc-viewer"}
	var first, again binding
	if err := r.call("AccessService/GrantRole", grant, &first); err != nil {
		return err
	}
	if err := r.call("AccessService/GrantRole", grant, &again); err != nil {
		return err
	}
	if err := r.check("the binding names its resource", first.Resource == source(sourceSlug), "got %+v", first.Resource); err != nil {
		return err
	}
	if err := r.check("a repeated grant returns the stored binding", first.CreateTime != "" && first.CreateTime == again.CreateTime,
		"first %q, again %q", first.CreateTime, again.CreateTime); err != nil {
		return err
	}

	filter := map[string]any{"resource": source(sourceSlug), "subject": subject{Kind: "SUBJECT_KIND_GROUP", Name: slug}}
	var list struct {
		RoleBindings []binding `json:"roleBindings"`
	}
	if err := r.call("AccessService/ListRoleBindings", filter, &list); err != nil {
		return err
	}
	if err := r.check("the subject filter lists the one binding", len(list.RoleBindings) == 1 && list.RoleBindings[0].Role == "tlsc-viewer",
		"got %+v", list.RoleBindings); err != nil {
		return err
	}

	if _, err := r.refusedWith("an unknown role is INVALID_ARGUMENT", codeInvalidArgument, true, "AccessService/GrantRole",
		map[string]any{"resource": source(sourceSlug), "subject": subject{Kind: "SUBJECT_KIND_GROUP", Name: slug}, "role": "no-such-role"}); err != nil {
		return err
	}
	if _, err := r.refusedWith("a role on a missing source is NOT_FOUND", codeNotFound, true, "AccessService/GrantRole",
		map[string]any{"resource": source("no-such-source-e2e"), "subject": subject{Kind: "SUBJECT_KIND_GROUP", Name: slug}, "role": "tlsc-viewer"}); err != nil {
		return err
	}

	for range 2 {
		if err := r.call("AccessService/RevokeRole", grant, nil); err != nil {
			return err
		}
	}
	list.RoleBindings = nil
	if err := r.call("AccessService/ListRoleBindings", filter, &list); err != nil {
		return err
	}
	if err := r.check("revoke, twice, leaves no binding", len(list.RoleBindings) == 0, "got %+v", list.RoleBindings); err != nil {
		return err
	}

	if err := r.call("GroupService/RemoveGroupMembers", map[string]any{"group": slug, "members": []subject{member}}, nil); err != nil {
		return err
	}
	var members struct {
		GroupMembers []json.RawMessage `json:"groupMembers"`
	}
	if err := r.call("GroupService/ListGroupMembers", map[string]any{"group": slug}, &members); err != nil {
		return err
	}
	return r.check("the member is removed", len(members.GroupMembers) == 0, "got %d members", len(members.GroupMembers))
}

func main() {
	sdk.RunProto[*grpcapipb.Input, *grpcapipb.Output](grpcAPI{})
}

// serviceAccount walks automation's path through the public API alone: an
// account, a role on the source, a token scoped to that source, and calls
// made with nothing but that token.
func (r *run) serviceAccount(sourceSlug string) error {
	slug := "e2e-grpc-bot-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	var account struct {
		Slug   string `json:"slug"`
		UID    string `json:"uid"`
		Active bool   `json:"active"`
	}
	if err := r.call("ServiceAccountService/CreateServiceAccount", map[string]any{"serviceAccount": map[string]any{"slug": slug, "description": "e2e"}}, &account); err != nil {
		return err
	}
	defer func() {
		if err := r.call("ServiceAccountService/DeleteServiceAccount", map[string]any{"slug": slug}, nil); err != nil {
			sdk.Logger().Warn("service account cleanup failed", "slug", slug, "err", err)
		}
	}()
	if err := r.check("the account is created active", account.Slug == slug && account.UID != "" && account.Active, "got %+v", account); err != nil {
		return err
	}
	var accounts struct {
		ServiceAccounts []struct {
			Slug string `json:"slug"`
		} `json:"serviceAccounts"`
	}
	if err := r.call("ServiceAccountService/ListServiceAccounts", map[string]any{"filter": `slug = "` + slug + `"`}, &accounts); err != nil {
		return err
	}
	if err := r.check("the search finds the account", len(accounts.ServiceAccounts) == 1 && accounts.ServiceAccounts[0].Slug == slug, "got %+v", accounts.ServiceAccounts); err != nil {
		return err
	}
	var described struct {
		Description string `json:"description"`
	}
	if err := r.call("ServiceAccountService/UpdateServiceAccount", map[string]any{"serviceAccount": map[string]any{"slug": slug, "description": "e2e, changed"}, "updateMask": map[string]any{"paths": []string{"description"}}}, nil); err != nil {
		return err
	}
	if err := r.call("ServiceAccountService/GetServiceAccount", map[string]any{"slug": slug}, &described); err != nil {
		return err
	}
	if err := r.check("the account description change reads back", described.Description == "e2e, changed", "got %q", described.Description); err != nil {
		return err
	}

	robot := subject{Kind: "SUBJECT_KIND_SERVICE_ACCOUNT", Name: slug}
	if err := r.call("AccessService/GrantRole", map[string]any{"resource": source(sourceSlug), "subject": robot, "role": "tlsc-viewer"}, nil); err != nil {
		return err
	}
	var held struct {
		RoleBindings []binding `json:"roleBindings"`
	}
	if err := r.call("AccessService/ListRoleBindings", map[string]any{"subject": robot}, &held); err != nil {
		return err
	}
	if err := r.check("the account's roles list without a resource", len(held.RoleBindings) == 1 && held.RoleBindings[0].Resource == source(sourceSlug),
		"got %+v", held.RoleBindings); err != nil {
		return err
	}

	var tok struct {
		Slug   string `json:"slug"`
		Secret string `json:"secret"`
	}
	scope := map[string]any{"kind": "RESOURCE_KIND_SOURCE", "name": sourceSlug, "permissions": []string{"read"}}
	if err := r.call("ServiceAccountService/CreateServiceAccountToken", map[string]any{
		"serviceAccount": slug,
		"token":          map[string]any{"name": "e2e", "mode": "TOKEN_MODE_SCOPED", "scopes": []any{scope}},
	}, &tok); err != nil {
		return err
	}
	if err := r.check("the secret is in the create response", strings.HasPrefix(tok.Secret, "tlsc_"), "got %q", tok.Secret); err != nil {
		return err
	}
	var accountTokens tokenList
	if err := r.call("ServiceAccountService/ListServiceAccountTokens", map[string]any{"serviceAccount": slug}, &accountTokens); err != nil {
		return err
	}
	if err := r.check("the account lists its token, without the secret", accountTokens.has(tok.Slug) && accountTokens.Tokens[0].Secret == "", "got %+v", accountTokens.Tokens); err != nil {
		return err
	}

	as := *r
	as.token, as.passed = tok.Secret, 0
	defer func() { r.passed += as.passed }()
	var me subject
	if err := as.call("IdentityService/WhoAmi", struct{}{}, &me); err != nil {
		return err
	}
	if err := as.check("the token signs in as the account", me == robot, "got %+v", me); err != nil {
		return err
	}
	var seen struct {
		Sources []struct {
			Slug string `json:"slug"`
		} `json:"sources"`
	}
	if err := as.call("SourceService/ListSources", map[string]any{"pageSize": 200}, &seen); err != nil {
		return err
	}
	if err := as.check("the token sees only its source", len(seen.Sources) == 1 && seen.Sources[0].Slug == sourceSlug, "got %+v", seen.Sources); err != nil {
		return err
	}
	if _, err := as.refusedWith("reading logs with read but not use is PERMISSION_DENIED", codePermissionDenied, true, "QueryService/QueryLogs",
		map[string]any{"source": sourceSlug, "query": map[string]any{}}); err != nil {
		return err
	}
	if _, err := as.refusedWith("a scoped token issues no tokens", codePermissionDenied, true, "TokenService/CreateToken",
		map[string]any{"token": map[string]any{"name": "wider", "mode": "TOKEN_MODE_FULL"}}); err != nil {
		return err
	}

	if err := r.call("ServiceAccountService/DeleteServiceAccountToken", map[string]any{"serviceAccount": slug, "slug": tok.Slug}, nil); err != nil {
		return err
	}
	_, err := as.refusedWith("a revoked token stops working", codeUnauthenticated, true, "IdentityService/WhoAmi", struct{}{})
	return err
}

type tokenList struct {
	Tokens []struct {
		Slug   string `json:"slug"`
		Secret string `json:"secret"`
	} `json:"tokens"`
}

func (l tokenList) has(slug string) bool {
	for _, t := range l.Tokens {
		if t.Slug == slug {
			return true
		}
	}
	return false
}

func (r *run) tokens() error {
	var perms struct {
		TokenPermissions []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"tokenPermissions"`
	}
	if err := r.call("TokenService/ListTokenPermissions", map[string]any{"filter": `kind = "RESOURCE_KIND_SOURCE"`, "pageSize": 200}, &perms); err != nil {
		return err
	}
	read := slices.ContainsFunc(perms.TokenPermissions, func(p struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}) bool {
		return p.Kind == "RESOURCE_KIND_SOURCE" && p.Name == "read"
	})
	if err := r.check("a token can be scoped to read on sources", read, "got %+v", perms.TokenPermissions); err != nil {
		return err
	}

	name := runID("e2e-grpc-token-")
	var tok struct {
		Slug   string `json:"slug"`
		Secret string `json:"secret"`
	}
	if err := r.call("TokenService/CreateToken", map[string]any{"token": map[string]any{"name": name, "mode": "TOKEN_MODE_FULL"}}, &tok); err != nil {
		return err
	}
	if err := r.check("an own token is created with a secret", tok.Slug != "" && strings.HasPrefix(tok.Secret, "tlsc_"), "got slug %q", tok.Slug); err != nil {
		return err
	}
	var mine tokenList
	if err := r.call("TokenService/ListTokens", map[string]any{"filter": `name = "` + name + `"`}, &mine); err != nil {
		return err
	}
	if err := r.check("the own token is listed", mine.has(tok.Slug), "got %+v", mine.Tokens); err != nil {
		return err
	}
	if err := r.call("TokenService/DeleteToken", map[string]any{"slug": tok.Slug}, nil); err != nil {
		return err
	}
	mine = tokenList{}
	if err := r.call("TokenService/ListTokens", map[string]any{"filter": `name = "` + name + `"`}, &mine); err != nil {
		return err
	}
	return r.check("the deleted token is gone", !mine.has(tok.Slug), "got %+v", mine.Tokens)
}

func (r *run) connectionsAndSources(sourceSlug string) error {
	var src struct {
		Connection string `json:"connection"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": sourceSlug}, &src); err != nil {
		return err
	}
	tested := r.call("ConnectionService/TestConnection", map[string]any{"slug": src.Connection}, nil)
	if err := r.check("the suite's connection reaches ClickHouse", tested == nil, "%v", tested); err != nil {
		return err
	}
	if err := r.clickhouseFacets(sourceSlug); err != nil {
		return err
	}

	type connection struct {
		Slug        string `json:"slug"`
		UID         string `json:"uid"`
		Description string `json:"description"`
	}
	connSlug := runID("e2e-grpc-conn-")
	var conn connection
	if err := r.call("ConnectionService/CreateConnection", map[string]any{"connection": map[string]any{
		"slug": connSlug, "name": connSlug, "docker": map[string]any{"address": "unix:///var/run/docker.sock"},
	}}, &conn); err != nil {
		return err
	}
	connDeleted := false
	defer func() {
		if connDeleted {
			return
		}
		if err := r.call("ConnectionService/DeleteConnection", map[string]any{"slug": connSlug}, nil); err != nil {
			sdk.Logger().Warn("connection cleanup failed", "slug", connSlug, "err", err)
		}
	}()
	if err := r.check("the connection is created with a uid", conn.Slug == connSlug && conn.UID != "", "got %+v", conn); err != nil {
		return err
	}
	var conns struct {
		Connections []connection `json:"connections"`
	}
	if err := r.call("ConnectionService/ListConnections", map[string]any{"filter": `slug = "` + connSlug + `"`}, &conns); err != nil {
		return err
	}
	if err := r.check("the filter finds the connection", len(conns.Connections) == 1 && conns.Connections[0].Slug == connSlug, "got %+v", conns.Connections); err != nil {
		return err
	}
	if err := r.call("ConnectionService/UpdateConnection", map[string]any{"connection": map[string]any{"slug": connSlug, "description": "changed"}, "updateMask": map[string]any{"paths": []string{"description"}}}, nil); err != nil {
		return err
	}
	var gotConn connection
	if err := r.call("ConnectionService/GetConnection", map[string]any{"slug": connSlug}, &gotConn); err != nil {
		return err
	}
	if err := r.check("the connection change reads back", gotConn.Description == "changed" && gotConn.UID == conn.UID, "got %+v", gotConn); err != nil {
		return err
	}

	type source struct {
		Slug        string `json:"slug"`
		Connection  string `json:"connection"`
		Description string `json:"description"`
	}
	srcSlug := runID("e2e-grpc-src-")
	var created source
	if err := r.call("SourceService/CreateSource", map[string]any{"source": map[string]any{
		"slug": srcSlug, "name": srcSlug, "connection": connSlug, "docker": map[string]any{},
	}}, &created); err != nil {
		return err
	}
	srcDeleted := false
	defer func() {
		if srcDeleted {
			return
		}
		if err := r.call("SourceService/DeleteSource", map[string]any{"slug": srcSlug}, nil); err != nil {
			sdk.Logger().Warn("source cleanup failed", "slug", srcSlug, "err", err)
		}
	}()
	if err := r.check("the source is created on the connection", created.Slug == srcSlug && created.Connection == connSlug, "got %+v", created); err != nil {
		return err
	}
	if err := r.call("SourceService/UpdateSource", map[string]any{"source": map[string]any{"slug": srcSlug, "description": "changed"}, "updateMask": map[string]any{"paths": []string{"description"}}}, nil); err != nil {
		return err
	}
	var gotSrc source
	if err := r.call("SourceService/GetSource", map[string]any{"slug": srcSlug}, &gotSrc); err != nil {
		return err
	}
	if err := r.check("the source change reads back", gotSrc.Description == "changed", "got %+v", gotSrc); err != nil {
		return err
	}
	if err := r.sourceFacets(srcSlug); err != nil {
		return err
	}
	if err := r.savedViews(srcSlug); err != nil {
		return err
	}
	if err := r.dockerSource(srcSlug); err != nil {
		return err
	}

	if err := r.call("SourceService/DeleteSource", map[string]any{"slug": srcSlug}, nil); err != nil {
		return err
	}
	srcDeleted = true
	if _, err := r.refusedWith("a deleted source is NOT_FOUND", codeNotFound, true, "SourceService/GetSource", map[string]any{"slug": srcSlug}); err != nil {
		return err
	}
	if err := r.call("ConnectionService/DeleteConnection", map[string]any{"slug": connSlug}, nil); err != nil {
		return err
	}
	connDeleted = true
	_, err := r.refusedWith("a deleted connection is NOT_FOUND", codeNotFound, true, "ConnectionService/GetConnection", map[string]any{"slug": connSlug})
	return err
}

func (r *run) facetColumns(slug string) ([]string, error) {
	var src struct {
		Columns []struct {
			Name  string `json:"name"`
			Facet bool   `json:"facet"`
		} `json:"columns"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": slug}, &src); err != nil {
		return nil, err
	}
	out := []string{}
	for _, c := range src.Columns {
		if c.Facet {
			out = append(out, c.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (r *run) sourceFacets(slug string) error {
	got, err := r.facetColumns(slug)
	if err != nil {
		return err
	}
	want := []string{"container_name", "severity", "status", "stream"}
	return r.check("a new docker source has the default facets", slices.Equal(got, want), "want %v, got %v", want, got)
}

func (r *run) clickhouseFacets(slug string) error {
	var src struct {
		Columns []map[string]any `json:"columns"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": slug}, &src); err != nil {
		return err
	}
	mapColumn, scalarColumn := "", ""
	timeColumn := "Timestamp"
	for _, c := range src.Columns {
		name, _ := c["name"].(string)
		typ, _ := c["type"].(string)
		switch {
		case mapColumn == "" && strings.HasPrefix(typ, "Map("):
			mapColumn = name
		case scalarColumn == "" && strings.Contains(typ, "String") && !strings.Contains(typ, "Map("):
			scalarColumn = name
		}
	}
	if err := r.check("the suite's source has a Map and a string column", mapColumn != "" && scalarColumn != "", "got %v", src.Columns); err != nil {
		return err
	}
	update := func(cols []map[string]any) map[string]any {
		return map[string]any{
			"source":     map[string]any{"slug": slug, "clickhouse": map[string]any{"columns": cols}},
			"updateMask": map[string]any{"paths": []string{"clickhouse.columns"}},
		}
	}
	withFacet := func(name string) map[string]any {
		cols := make([]map[string]any, 0, len(src.Columns))
		for _, c := range src.Columns {
			next := maps.Clone(c)
			next["facet"] = next["name"] == name
			cols = append(cols, next)
		}
		return update(cols)
	}
	st, err := r.refusedWith("the time column cannot be a facet", codeInvalidArgument, true, "SourceService/UpdateSource", withFacet(timeColumn))
	if err != nil {
		return err
	}
	if err := r.check("the facet refusal says why", st.says("cannot be a facet"), "got %+v", st); err != nil {
		return err
	}
	defer func() {
		if err := r.call("SourceService/UpdateSource", update(src.Columns), nil); err != nil {
			sdk.Logger().Warn("facet restore failed", "slug", slug, "err", err)
		}
	}()
	for _, name := range []string{scalarColumn, mapColumn} {
		if err := r.call("SourceService/UpdateSource", withFacet(name), nil); err != nil {
			return err
		}
		got, err := r.facetColumns(slug)
		if err != nil {
			return err
		}
		if err := r.check("the facet flag sent reads back", slices.Equal(got, []string{name}), "want [%s], got %v", name, got); err != nil {
			return err
		}
	}
	return nil
}

// scope makes two sources over the suite's own table: a generic one that
// holds the names of the services, and one of logs that takes the values of a
// required scope field from it. The values, and a read narrowed by one of
// them, go to the real ClickHouse.
func (r *run) scope(sourceSlug string) error {
	var suite struct {
		Connection string `json:"connection"`
		Clickhouse struct {
			Database string `json:"database"`
			Table    string `json:"table"`
		} `json:"clickhouse"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": sourceSlug}, &suite); err != nil {
		return err
	}
	generic, logs := runID("e2e-grpc-values-"), runID("e2e-grpc-scoped-")
	remove := func(slug string) {
		if err := r.call("SourceService/DeleteSource", map[string]any{"slug": slug}, nil); err != nil {
			sdk.Logger().Warn("source cleanup failed", "slug", slug, "err", err)
		}
	}
	table := func(more map[string]any) map[string]any {
		out := map[string]any{
			"database": suite.Clickhouse.Database, "table": suite.Clickhouse.Table,
			"columns": []map[string]any{
				{"name": "Body", "type": "String"},
				{"name": "ServiceName", "type": "LowCardinality(String)", "facet": true},
				{"name": "Timestamp", "type": "DateTime64(9)"},
			},
			"default_chosen_columns": []string{"ServiceName"},
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	if err := r.call("SourceService/CreateSource", map[string]any{"source": map[string]any{
		"slug": generic, "name": generic, "connection": suite.Connection, "type": "SOURCE_TYPE_GENERIC", "clickhouse": table(nil),
	}}, nil); err != nil {
		return err
	}
	defer remove(generic)

	var made struct {
		Type       string `json:"type"`
		Clickhouse struct {
			GraphWindow string           `json:"graphWindow"`
			Scope       []map[string]any `json:"scope"`
		} `json:"clickhouse"`
	}
	if err := r.call("SourceService/CreateSource", map[string]any{"source": map[string]any{
		"slug": logs, "name": logs, "connection": suite.Connection, "clickhouse": table(map[string]any{
			"time_column":  "Timestamp",
			"graph_window": "7200s",
			"scope": []map[string]any{{
				"column": "ServiceName", "required": true, "source": map[string]any{"source": generic, "column": "ServiceName"},
			}},
		}),
	}}, &made); err != nil {
		return err
	}
	defer remove(logs)
	if err := r.check("a source without a type is logs, with the scope and the graph window that were sent",
		made.Type == "SOURCE_TYPE_LOGS" && made.Clickhouse.GraphWindow == "7200s" && len(made.Clickhouse.Scope) == 1, "got %+v", made); err != nil {
		return err
	}

	var values struct {
		Values []string `json:"values"`
		Total  string   `json:"total"`
	}
	if err := r.call("QueryService/QueryScopeValues", map[string]any{"source": logs, "column": "ServiceName"}, &values); err != nil {
		return err
	}
	if err := r.check("the scope values come from the generic source", len(values.Values) > 1 && values.Total == strconv.Itoa(len(values.Values)), "got %+v", values); err != nil {
		return err
	}
	service := values.Values[0]
	values.Values = nil
	if err := r.call("QueryService/QueryScopeValues", map[string]any{"source": logs, "column": "ServiceName", "search": strings.ToUpper(service)}, &values); err != nil {
		return err
	}
	if err := r.check("the search finds a value in any case", slices.Contains(values.Values, service), "no %q in %+v", service, values); err != nil {
		return err
	}

	count := func(source string, query map[string]any) (string, error) {
		var h struct {
			Total string `json:"total"`
		}
		err := r.call("QueryService/QueryHistogram", map[string]any{"source": source, "query": query, "start": "now-3650d", "wholeWindow": true}, &h)
		return h.Total, err
	}
	scoped, err := count(logs, map[string]any{"context_columns": map[string]string{"ServiceName": service}})
	if err != nil {
		return err
	}
	filtered, err := count(sourceSlug, map[string]any{"query": "ServiceName = '" + service + "'"})
	if err != nil {
		return err
	}
	whole, err := count(sourceSlug, map[string]any{})
	if err != nil {
		return err
	}
	if err := r.check("a read takes only the rows of its scope", scoped != "" && scoped == filtered && scoped != whole,
		"scope %s, filter %s, whole table %s", scoped, filtered, whole); err != nil {
		return err
	}

	var facets struct {
		Total  string `json:"total"`
		Facets []struct {
			Values []map[string]any `json:"values"`
		} `json:"facets"`
	}
	if err := r.call("QueryService/QueryFacets", map[string]any{
		"source": logs, "start": "now-3650d", "columns": []string{"ServiceName"},
		"query": map[string]any{"context_columns": map[string]string{"ServiceName": service}},
	}, &facets); err != nil {
		return err
	}
	if err := r.check("the facets count only the rows of the scope",
		facets.Total == scoped && len(facets.Facets) == 1 && len(facets.Facets[0].Values) == 1, "scope %s, got %+v", scoped, facets); err != nil {
		return err
	}
	if _, err := r.refusedWith("facets without a required scope field are INVALID_ARGUMENT", codeInvalidArgument, true, "QueryService/QueryFacets",
		map[string]any{"source": logs, "query": map[string]any{}}); err != nil {
		return err
	}

	st, err := r.refusedWith("a read without a required scope field is INVALID_ARGUMENT", codeInvalidArgument, true, "QueryService/QueryLogs",
		map[string]any{"source": logs, "query": map[string]any{}})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names context_columns", st.names("context_columns"), "got %+v", st); err != nil {
		return err
	}
	if _, err := r.refusedWith("a generic source is not read as logs", codeFailedPrecondition, true, "QueryService/QueryLogs",
		map[string]any{"source": generic, "query": map[string]any{}}); err != nil {
		return err
	}
	_, err = r.refusedWith("a source that a scope uses is not deleted", codeFailedPrecondition, true, "SourceService/DeleteSource", map[string]any{"slug": generic})
	return err
}

// rowFilter makes a source over the suite's own table that gives the rows of
// one service only. The condition is an OR, and so is the raw query: each has
// to stay in its own parentheses.
func (r *run) rowFilter(sourceSlug string) error {
	const service = "nginx"
	const condition = "ServiceName = '" + service + "' OR ServiceName = 'no-such-service'"
	var suite struct {
		Connection string `json:"connection"`
		Clickhouse struct {
			Database string `json:"database"`
			Table    string `json:"table"`
		} `json:"clickhouse"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": sourceSlug}, &suite); err != nil {
		return err
	}
	slug := runID("e2e-grpc-row-filter-")
	create := func(filter string) map[string]any {
		return map[string]any{"source": map[string]any{
			"slug": slug, "name": slug, "connection": suite.Connection, "clickhouse": map[string]any{
				"database": suite.Clickhouse.Database, "table": suite.Clickhouse.Table,
				"columns": []map[string]any{
					{"name": "ServiceName", "type": "LowCardinality(String)", "facet": true},
					{"name": "Timestamp", "type": "DateTime64(9)"},
				},
				"time_column": "Timestamp", "default_chosen_columns": []string{"ServiceName"}, "row_filter": filter,
			},
		}}
	}
	st, err := r.refusedWith("a row filter that ClickHouse does not accept is INVALID_ARGUMENT", codeInvalidArgument, true, "SourceService/CreateSource", create("NoSuchColumn = 1"))
	if err != nil {
		return err
	}
	if err := r.check("the refusal names row_filter and says what ClickHouse said",
		st.names("source.clickhouse.row_filter") && strings.Contains(st.text(), "NoSuchColumn"), "got %s", st.text()); err != nil {
		return err
	}
	var made struct {
		Clickhouse struct {
			RowFilter string `json:"rowFilter"`
		} `json:"clickhouse"`
	}
	if err := r.call("SourceService/CreateSource", create(condition), &made); err != nil {
		return err
	}
	defer func() {
		if err := r.call("SourceService/DeleteSource", map[string]any{"slug": slug}, nil); err != nil {
			sdk.Logger().Warn("source cleanup failed", "slug", slug, "err", err)
		}
	}()
	if err := r.check("the row filter reads back", made.Clickhouse.RowFilter == condition, "got %+v", made); err != nil {
		return err
	}

	count := func(source string, query map[string]any) (string, error) {
		var h struct {
			Total string `json:"total"`
		}
		err := r.call("QueryService/QueryHistogram", map[string]any{"source": source, "query": query, "start": "now-3650d", "wholeWindow": true}, &h)
		return h.Total, err
	}
	want, err := count(sourceSlug, map[string]any{"query": "ServiceName = '" + service + "'"})
	if err != nil {
		return err
	}
	whole, err := count(sourceSlug, map[string]any{})
	if err != nil {
		return err
	}
	for what, query := range map[string]map[string]any{
		"no query":               {},
		"a query with an or":     {"query": "ServiceName = '" + service + "' or ServiceName != '" + service + "'"},
		"a raw query with an OR": {"raw_query": "1 = 1 OR 2 = 2"},
	} {
		got, err := count(slug, query)
		if err != nil {
			return err
		}
		if err := r.check("the histogram counts only the rows of the row filter: "+what, got != "" && got == want && got != whole,
			"got %s, want %s of %s", got, want, whole); err != nil {
			return err
		}
		var page struct {
			Rows []struct {
				Values []any `json:"values"`
			} `json:"rows"`
		}
		if err := r.call("QueryService/QueryLogs", map[string]any{"source": slug, "query": query, "start": "now-3650d", "pageSize": 200}, &page); err != nil {
			return err
		}
		others := 0
		for _, row := range page.Rows {
			raw, _ := json.Marshal(row.Values)
			if !strings.Contains(string(raw), `"`+service+`"`) {
				others++
			}
		}
		if err := r.check("the rows are only those of the row filter: "+what, len(page.Rows) > 0 && others == 0,
			"%d of %d rows are of another service", others, len(page.Rows)); err != nil {
			return err
		}
	}
	var values struct {
		Values []any `json:"values"`
	}
	if err := r.call("QueryService/QueryColumnValues", map[string]any{"source": slug, "column": "ServiceName", "start": "now-3650d"}, &values); err != nil {
		return err
	}
	return r.check("the values of a column are only those of the row filter", len(values.Values) == 1, "got %v", values.Values)
}

func (r *run) browse(sourceSlug string) error {
	var src struct {
		Connection string `json:"connection"`
		Clickhouse struct {
			Database string `json:"database"`
			Table    string `json:"table"`
		} `json:"clickhouse"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": sourceSlug}, &src); err != nil {
		return err
	}
	database, table := src.Clickhouse.Database, src.Clickhouse.Table
	var dbs struct {
		ConnectionDatabases []struct {
			Name string `json:"name"`
		} `json:"connectionDatabases"`
	}
	if err := r.call("ConnectionService/ListConnectionDatabases", map[string]any{"connection": src.Connection, "filter": `name = "` + database + `"`}, &dbs); err != nil {
		return err
	}
	if err := r.check("ClickHouse lists the source's database", len(dbs.ConnectionDatabases) == 1 && dbs.ConnectionDatabases[0].Name == database, "got %+v", dbs.ConnectionDatabases); err != nil {
		return err
	}
	var tables struct {
		ConnectionTables []struct {
			Name string `json:"name"`
		} `json:"connectionTables"`
	}
	if err := r.call("ConnectionService/ListConnectionTables", map[string]any{"connection": src.Connection, "database": database, "filter": `name = "` + table + `"`}, &tables); err != nil {
		return err
	}
	if err := r.check("ClickHouse lists the source's table", len(tables.ConnectionTables) == 1 && tables.ConnectionTables[0].Name == table, "got %+v", tables.ConnectionTables); err != nil {
		return err
	}
	var got struct {
		Columns []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Facet       bool   `json:"facet"`
		} `json:"columns"`
	}
	if err := r.call("ConnectionService/GetConnectionTable", map[string]any{"connection": src.Connection, "database": database, "table": table}, &got); err != nil {
		return err
	}
	description := ""
	facets := map[string]bool{}
	for _, c := range got.Columns {
		facets[c.Name] = c.Facet
		if c.Name == "Body" {
			description = c.Description
		}
	}
	if err := r.check("a column comment arrives as its description", description == "The log line, as the service wrote it", "got %+v", got.Columns); err != nil {
		return err
	}
	if err := r.check("the loaded columns are facets, the time is not", facets["SeverityText"] && facets["LogAttributes"] && !facets["Timestamp"], "got %+v", got.Columns); err != nil {
		return err
	}
	tables.ConnectionTables = nil
	if err := r.call("ConnectionService/ListConnectionTables", map[string]any{"connection": src.Connection, "database": "no_such_db_e2e"}, &tables); err != nil {
		return err
	}
	return r.check("a database the user cannot see has no tables", len(tables.ConnectionTables) == 0, "got %+v", tables.ConnectionTables)
}

func (r *run) users() error {
	type user struct {
		Username string `json:"username"`
		UID      string `json:"uid"`
		Active   bool   `json:"active"`
		Invite   struct {
			Code string `json:"code"`
		} `json:"invite"`
	}
	name := runID("e2e-grpc-user-")
	r.user = name
	var created user
	if err := r.call("UserService/CreateUser", map[string]any{"user": map[string]any{"username": name, "firstName": "E2E", "lastName": "gRPC"}}, &created); err != nil {
		return err
	}
	if err := r.check("the user is created active, with an invite", created.Username == name && created.UID != "" && created.Active && created.Invite.Code != "", "got %+v", created); err != nil {
		return err
	}
	var list struct {
		Users []user `json:"users"`
	}
	if err := r.call("UserService/ListUsers", map[string]any{"filter": `username = "` + name + `"`}, &list); err != nil {
		return err
	}
	if err := r.check("the filter finds the user, without the invite code", len(list.Users) == 1 && list.Users[0].Username == name && list.Users[0].Invite.Code == "", "got %+v", list.Users); err != nil {
		return err
	}
	var again user
	if err := r.call("UserService/RegenerateInvite", map[string]any{"username": name}, &again); err != nil {
		return err
	}
	if err := r.check("a new invite has a new code", again.Invite.Code != "" && again.Invite.Code != created.Invite.Code, "got %q", again.Invite.Code); err != nil {
		return err
	}
	if err := r.call("UserService/SetUserActive", map[string]any{"username": name, "active": false}, nil); err != nil {
		return err
	}
	var got user
	if err := r.call("UserService/GetUser", map[string]any{"username": name}, &got); err != nil {
		return err
	}
	if err := r.check("the deactivated user reads back inactive", !got.Active && got.UID == created.UID, "got %+v", got); err != nil {
		return err
	}
	_, err := r.refusedWith("a missing user is NOT_FOUND", codeNotFound, true, "UserService/GetUser", map[string]any{"username": "no-such-user-e2e"})
	return err
}

func (r *run) savedViews(sourceSlug string) error {
	type view struct {
		Slug             string  `json:"slug"`
		Name             string  `json:"name"`
		Columns          *string `json:"columns"`
		Query            string  `json:"query"`
		Start            string  `json:"start"`
		GraphGroupColumn *string `json:"graphGroupColumn"`
	}
	columns := `time, stream|split(",") as parts`
	st, err := r.refusedWith("bad column syntax is INVALID_ARGUMENT", codeInvalidArgument, true, "SavedViewService/CreateSavedView", map[string]any{
		"source": sourceSlug, "savedView": map[string]any{"name": "Bad", "scope": "SAVED_VIEW_SCOPE_PERSONAL", "columns": "Body|split("},
	})
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(st.Details)
	if err := r.check("the refusal names the columns", strings.Contains(string(raw), "saved_view.columns"), "details %s", raw); err != nil {
		return err
	}

	var created view
	if err := r.call("SavedViewService/CreateSavedView", map[string]any{"source": sourceSlug, "savedView": map[string]any{
		"name": "E2E gRPC", "scope": "SAVED_VIEW_SCOPE_SOURCE", "columns": columns, "query": "stream='stderr'",
		"start": "now-1h", "graphGroupColumn": "",
	}}, &created); err != nil {
		return err
	}
	deleted := false
	defer func() {
		if deleted {
			return
		}
		if err := r.call("SavedViewService/DeleteSavedView", map[string]any{"source": sourceSlug, "slug": created.Slug}, nil); err != nil {
			sdk.Logger().Warn("saved view cleanup failed", "slug", created.Slug, "err", err)
		}
	}()
	same := created.Columns != nil && *created.Columns == columns && created.GraphGroupColumn != nil && *created.GraphGroupColumn == ""
	if err := r.check("the view keeps its columns and its empty grouping", same, "got %+v", created); err != nil {
		return err
	}

	var list struct {
		SavedViews []view `json:"savedViews"`
	}
	if err := r.call("SavedViewService/ListSavedViews", map[string]any{"source": sourceSlug, "filter": `name = "E2E gRPC"`}, &list); err != nil {
		return err
	}
	if err := r.check("the search finds the view", len(list.SavedViews) == 1 && list.SavedViews[0].Slug == created.Slug, "got %+v", list.SavedViews); err != nil {
		return err
	}

	var updated view
	if err := r.call("SavedViewService/UpdateSavedView", map[string]any{"source": sourceSlug, "savedView": map[string]any{"slug": created.Slug, "name": "E2E gRPC renamed"}, "updateMask": map[string]any{"paths": []string{"name"}}}, &updated); err != nil {
		return err
	}
	kept := updated.Name == "E2E gRPC renamed" && updated.Columns != nil && *updated.Columns == columns && updated.Query == created.Query && updated.Start == "now-1h"
	if err := r.check("a rename keeps the rest of the view", kept, "got %+v", updated); err != nil {
		return err
	}
	var got view
	if err := r.call("SavedViewService/GetSavedView", map[string]any{"source": sourceSlug, "slug": created.Slug}, &got); err != nil {
		return err
	}
	if err := r.check("the view reads back by slug", got.Name == updated.Name, "got %+v", got); err != nil {
		return err
	}

	if err := r.call("SavedViewService/DeleteSavedView", map[string]any{"source": sourceSlug, "slug": created.Slug}, nil); err != nil {
		return err
	}
	deleted = true
	_, err = r.refusedWith("a deleted view is NOT_FOUND", codeNotFound, true, "SavedViewService/GetSavedView", map[string]any{"source": sourceSlug, "slug": created.Slug})
	return err
}

// queries reads the source through QueryService. The window reaches far back
// because the seeded rows sit at fixed dates: a page of one row out of
// thousands is sure to come with a next page token.
func (r *run) queries(sourceSlug string) error {
	logs := map[string]any{
		"source":   sourceSlug,
		"query":    map[string]any{"columns": "Timestamp, SeverityText"},
		"start":    "now-3650d",
		"pageSize": 1,
	}
	var page struct {
		Columns []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"columns"`
		Rows []struct {
			LogTime string            `json:"logTime"`
			Values  []json.RawMessage `json:"values"`
		} `json:"rows"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := r.call("QueryService/QueryLogs", logs, &page); err != nil {
		return err
	}
	if err := r.check("QueryLogs types the columns", len(page.Columns) == 2 && page.Columns[0].Name == "Timestamp" && page.Columns[0].Type == "VALUE_TYPE_TIME",
		"got %+v", page.Columns); err != nil {
		return err
	}
	if err := r.check("QueryLogs gives a page and a token for the next", len(page.Rows) == 1 && page.Rows[0].LogTime != "" && page.NextPageToken != "",
		"got %d rows, token %q", len(page.Rows), page.NextPageToken); err != nil {
		return err
	}
	logs["pageToken"] = page.NextPageToken
	if err := r.call("QueryService/QueryLogs", logs, nil); err != nil {
		return err
	}
	logs["query"] = map[string]any{"columns": "Timestamp, SeverityText", "query": "SeverityText='ERROR'"}
	st, err := r.refusedWith("a page token with other parameters is INVALID_ARGUMENT", codeInvalidArgument, true, "QueryService/QueryLogs", logs)
	if err != nil {
		return err
	}
	if err := r.check("the refusal names page_token", st.names("page_token"), "got %+v", st); err != nil {
		return err
	}

	var hist struct {
		Step        string   `json:"step"`
		BucketTimes []string `json:"bucketTimes"`
		Series      []struct {
			Counts []string `json:"counts"`
		} `json:"series"`
	}
	if err := r.call("QueryService/QueryHistogram", map[string]any{"source": sourceSlug, "query": map[string]any{}, "start": "now-1h"}, &hist); err != nil {
		return err
	}
	if err := r.check("QueryHistogram is dense, one series without a group column",
		hist.Step == "20s" && len(hist.BucketTimes) >= 180 && len(hist.Series) == 1 && len(hist.Series[0].Counts) == len(hist.BucketTimes),
		"got step %q, %d intervals, %d series", hist.Step, len(hist.BucketTimes), len(hist.Series)); err != nil {
		return err
	}
	st, err = r.refusedWith("more than 1000 intervals is INVALID_ARGUMENT", codeInvalidArgument, true, "QueryService/QueryHistogram",
		map[string]any{"source": sourceSlug, "query": map[string]any{}, "start": "now-1h", "step": "0.001s"})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names step", st.names("step"), "got %+v", st); err != nil {
		return err
	}
	var whole struct {
		BucketTimes []string `json:"bucketTimes"`
		Series      []struct {
			Counts []string `json:"counts"`
			Others bool     `json:"others"`
		} `json:"series"`
		Total string `json:"total"`
	}
	if err := r.call("QueryService/QueryHistogram", map[string]any{
		"source": sourceSlug, "query": map[string]any{}, "start": "now-3650d",
		"groupColumn": "SeverityText", "wholeWindow": true, "maxGroups": 1,
	}, &whole); err != nil {
		return err
	}
	sum := 0
	for _, s := range whole.Series {
		for _, c := range s.Counts {
			n, _ := strconv.Atoi(c)
			sum += n
		}
	}
	if err := r.check("QueryHistogram over the whole window keeps the largest group and puts the rest in others",
		len(whole.BucketTimes) == 1 && len(whole.Series) == 2 && !whole.Series[0].Others && whole.Series[1].Others &&
			len(whole.Series[0].Counts) == 1 && strconv.Itoa(sum) == whole.Total,
		"got %+v", whole); err != nil {
		return err
	}
	if err := r.unreachableSource(); err != nil {
		return err
	}
	return r.columnKeys(sourceSlug)
}

// unreachableSource reads the demo StarRocks source, whose host does not
// exist. The refusal must say that the data source could not be reached and
// must not name the host, the port or the user of the connection: a caller
// who may read a source is not a caller who may see where its database is.
func (r *run) unreachableSource() error {
	st, err := r.refusedWith("a source whose database is not there is UNAVAILABLE", codeUnavailable, true, "QueryService/QueryLogs",
		map[string]any{"source": "sr-audit-logs", "query": map[string]any{}, "start": "now-1h", "pageSize": 1})
	if err != nil {
		return err
	}
	leaks := strings.Contains(st.Message, "starrocks.internal") || strings.Contains(st.Message, "9030") || strings.Contains(st.Message, "telescope@")
	return r.check("the refusal says the data source could not be reached and does not name its address",
		strings.Contains(st.Message, "could not be reached") && !leaks, "got %q", st.Message)
}

func (r *run) columnKeys(sourceSlug string) error {
	var keys struct {
		Keys []struct {
			Path     []string `json:"path"`
			FlyqlKey string   `json:"flyqlKey"`
			Types    []string `json:"types"`
			RowCount int      `json:"rowCount"`
		} `json:"keys"`
		SampledRows int `json:"sampledRows"`
	}
	req := map[string]any{"source": sourceSlug, "column": "LogAttributes", "start": "now-3650d", "sampleSize": 100}
	if err := r.call("QueryService/QueryColumnKeys", req, &keys); err != nil {
		return err
	}
	if err := r.check("QueryColumnKeys reads a sample of the Map column", keys.SampledRows > 0 && keys.SampledRows <= 100 && len(keys.Keys) > 0,
		"got %d rows, %d keys", keys.SampledRows, len(keys.Keys)); err != nil {
		return err
	}
	k := keys.Keys[0]
	if err := r.check("a key has a path, a FlyQL key, a type and a row count",
		len(k.Path) == 1 && strings.HasPrefix(k.FlyqlKey, "LogAttributes.") && len(k.Types) == 1 && k.Types[0] == "VALUE_TYPE_STRING" && k.RowCount > 0,
		"got %+v", k); err != nil {
		return err
	}
	st, err := r.refusedWith("a column without keys is INVALID_ARGUMENT", codeInvalidArgument, true, "QueryService/QueryColumnKeys",
		map[string]any{"source": sourceSlug, "column": "SeverityText", "start": "now-3650d"})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names column", st.names("column"), "got %+v", st); err != nil {
		return err
	}
	return r.validateQuery(sourceSlug)
}

type queryDiagnostic struct {
	Field    string `json:"field"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Range    *struct {
		Start int `json:"start"`
		End   int `json:"end"`
	} `json:"range"`
}

func (r *run) validateQuery(sourceSlug string) error {
	var checked struct {
		Valid       bool              `json:"valid"`
		Diagnostics []queryDiagnostic `json:"diagnostics"`
	}
	if err := r.call("QueryService/ValidateQuery", map[string]any{
		"source": sourceSlug, "query": "LogAttributes.anything = 'x'", "columns": "SeverityText, LogAttributes.anything",
	}, &checked); err != nil {
		return err
	}
	if err := r.check("ValidateQuery passes a query that fits the source", checked.Valid && len(checked.Diagnostics) == 0,
		"got %+v", checked); err != nil {
		return err
	}
	checked.Valid, checked.Diagnostics = false, nil
	if err := r.call("QueryService/ValidateQuery", map[string]any{"source": sourceSlug, "query": "no_such_column = 1"}, &checked); err != nil {
		return err
	}
	if err := r.check("ValidateQuery names an unknown column and where it is",
		!checked.Valid && len(checked.Diagnostics) == 1 && checked.Diagnostics[0].Code == "unknown_column" &&
			checked.Diagnostics[0].Range != nil && checked.Diagnostics[0].Range.End == 14,
		"got %+v", checked); err != nil {
		return err
	}
	st, err := r.refusedWith("QueryLogs refuses a query that fails the check", codeInvalidArgument, true, "QueryService/QueryLogs",
		map[string]any{"source": sourceSlug, "query": map[string]any{"query": "no_such_column = 1", "columns": "SeverityText"}})
	if err != nil {
		return err
	}
	var diags []queryDiagnostic
	for _, raw := range st.Details {
		var d struct {
			Type        string            `json:"@type"`
			Diagnostics []queryDiagnostic `json:"diagnostics"`
		}
		if json.Unmarshal(raw, &d) == nil && strings.HasSuffix(d.Type, "telescope.v1.QueryDiagnostics") {
			diags = d.Diagnostics
		}
	}
	return r.check("the refusal holds the diagnostics", len(diags) == 1 && diags[0].Field == "query.query" && diags[0].Code == "unknown_column",
		"got %+v", st)
}

type guardrailOverride struct {
	Resource             resource `json:"resource"`
	Subject              subject  `json:"subject"`
	MaxConcurrentPerUser *int     `json:"maxConcurrentPerUser"`
	Timeout              string   `json:"timeout"`
	BypassShared         bool     `json:"bypassShared"`
}

func (r *run) guardrailOverrides(me subject, sourceSlug string) error {
	address := map[string]any{"resource": source(sourceSlug), "subject": me}
	create := map[string]any{"guardrailOverride": map[string]any{
		"resource":             source(sourceSlug),
		"subject":              me,
		"maxConcurrentPerUser": 0,
		"timeout":              "120s",
	}}
	var created guardrailOverride
	if err := r.call("GuardrailService/CreateGuardrailOverride", create, &created); err != nil {
		return err
	}
	defer func() { _ = r.call("GuardrailService/DeleteGuardrailOverride", address, nil) }()
	unlimited := created.MaxConcurrentPerUser != nil && *created.MaxConcurrentPerUser == 0
	if err := r.check("an override is created", created.Subject.Name == me.Name && created.Timeout == "120s" && unlimited,
		"got %+v", created); err != nil {
		return err
	}

	st, err := r.refusedWith("a second override for the same subject is refused", codeInvalidArgument, true, "GuardrailService/CreateGuardrailOverride", create)
	if err != nil {
		return err
	}
	if err := r.check("the refusal names the subject", st.names("guardrail_override.subject"), "details %+v", st.Details); err != nil {
		return err
	}

	var list struct {
		GuardrailOverrides []guardrailOverride `json:"guardrailOverrides"`
	}
	if err := r.call("GuardrailService/ListGuardrailOverrides", map[string]any{"subject": me, "pageSize": 200}, &list); err != nil {
		return err
	}
	listed := slices.ContainsFunc(list.GuardrailOverrides, func(o guardrailOverride) bool { return o.Resource.Name == sourceSlug })
	if err := r.check("the subject's overrides list it", listed, "got %+v", list.GuardrailOverrides); err != nil {
		return err
	}

	var quota struct {
		PersonalResources []resource `json:"personalResources"`
	}
	if err := r.call("GuardrailService/GetQuota", map[string]any{"source": sourceSlug}, &quota); err != nil {
		return err
	}
	if err := r.check("the quota says the limits are the caller's own", slices.Contains(quota.PersonalResources, source(sourceSlug)),
		"got %+v", quota.PersonalResources); err != nil {
		return err
	}

	var updated guardrailOverride
	update := map[string]any{
		"guardrailOverride": map[string]any{"resource": source(sourceSlug), "subject": me, "timeout": "90s"},
		"updateMask":        map[string]any{"paths": []string{"timeout"}},
	}
	if err := r.call("GuardrailService/UpdateGuardrailOverride", update, &updated); err != nil {
		return err
	}
	if err := r.check("an update changes only the masked field", updated.Timeout == "90s" && updated.MaxConcurrentPerUser != nil,
		"got %+v", updated); err != nil {
		return err
	}

	if err := r.call("GuardrailService/DeleteGuardrailOverride", address, nil); err != nil {
		return err
	}
	_, err = r.refusedWith("a removed override is gone", codeNotFound, true, "GuardrailService/GetGuardrailOverride", address)
	return err
}

type rateLimit struct {
	Requests int    `json:"requests"`
	Period   string `json:"period"`
}

type systemLimits struct {
	APIRatePerUser *rateLimit `json:"apiRatePerUser"`
	MCPRatePerUser *rateLimit `json:"mcpRatePerUser"`
}

type systemOverride struct {
	Subject        subject    `json:"subject"`
	APIRatePerUser *rateLimit `json:"apiRatePerUser"`
	MCPRatePerUser *rateLimit `json:"mcpRatePerUser"`
}

type systemCounter struct {
	Operation string `json:"operation"`
	Used      int    `json:"used"`
	Limit     int    `json:"limit"`
	Personal  bool   `json:"personal"`
}

// systemGuardrails sets a limit for everyone on MCP only: a limit on the API
// would apply to the admin token this task and the others call with. The low
// API limit is an override on a service account made here, and the refusal is
// met with that account's own token.
func (r *run) systemGuardrails() error {
	mcpOnly := map[string]any{"paths": []string{"mcp_rate_per_user"}}
	var set systemLimits
	if err := r.call("GuardrailService/UpdateSystemGuardrails", map[string]any{
		"systemGuardrails": map[string]any{"mcpRatePerUser": map[string]any{"requests": 30, "period": "3600s"}},
		"updateMask":       mcpOnly,
	}, &set); err != nil {
		return err
	}
	defer func() {
		_ = r.call("GuardrailService/UpdateSystemGuardrails", map[string]any{"systemGuardrails": map[string]any{}, "updateMask": mcpOnly}, nil)
	}()
	if err := r.check("a system limit is set", set.MCPRatePerUser != nil && set.MCPRatePerUser.Requests == 30 && set.MCPRatePerUser.Period == "3600s",
		"got %+v", set); err != nil {
		return err
	}
	var got systemLimits
	if err := r.call("GuardrailService/GetSystemGuardrails", struct{}{}, &got); err != nil {
		return err
	}
	if err := r.check("the system limits read back, the API one not set", got.MCPRatePerUser != nil && got.APIRatePerUser == nil, "got %+v", got); err != nil {
		return err
	}
	st, err := r.refusedWith("a rate of zero calls is refused", codeInvalidArgument, true, "GuardrailService/UpdateSystemGuardrails", map[string]any{
		"systemGuardrails": map[string]any{"mcpRatePerUser": map[string]any{"requests": 0, "period": "60s"}},
		"updateMask":       mcpOnly,
	})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names the rate", st.says("mcp_rate_per_user"), "got %+v", st); err != nil {
		return err
	}

	slug := runID("e2e-limited-")
	robot := subject{Kind: "SUBJECT_KIND_SERVICE_ACCOUNT", Name: slug}
	if err := r.call("ServiceAccountService/CreateServiceAccount", map[string]any{"serviceAccount": map[string]any{"slug": slug, "description": "e2e system guardrails"}}, nil); err != nil {
		return err
	}
	defer func() { _ = r.call("ServiceAccountService/DeleteServiceAccount", map[string]any{"slug": slug}, nil) }()
	var tok struct {
		Secret string `json:"secret"`
	}
	if err := r.call("ServiceAccountService/CreateServiceAccountToken", map[string]any{
		"serviceAccount": slug,
		"token":          map[string]any{"name": "e2e", "mode": "TOKEN_MODE_FULL"},
	}, &tok); err != nil {
		return err
	}

	address := map[string]any{"subject": robot}
	create := map[string]any{"systemGuardrailOverride": map[string]any{
		"subject":        robot,
		"apiRatePerUser": map[string]any{"requests": 2, "period": "3600s"},
	}}
	var created systemOverride
	if err := r.call("GuardrailService/CreateSystemGuardrailOverride", create, &created); err != nil {
		return err
	}
	defer func() { _ = r.call("GuardrailService/DeleteSystemGuardrailOverride", address, nil) }()
	if err := r.check("a system override is created, the MCP rate as for everyone",
		created.Subject == robot && created.APIRatePerUser != nil && created.APIRatePerUser.Requests == 2 && created.MCPRatePerUser == nil,
		"got %+v", created); err != nil {
		return err
	}
	st, err = r.refusedWith("a second system override for the same subject is refused", codeInvalidArgument, true, "GuardrailService/CreateSystemGuardrailOverride", create)
	if err != nil {
		return err
	}
	if err := r.check("the refusal names the subject", st.names("system_guardrail_override.subject"), "details %+v", st.Details); err != nil {
		return err
	}
	var list struct {
		Overrides []systemOverride `json:"systemGuardrailOverrides"`
	}
	if err := r.call("GuardrailService/ListSystemGuardrailOverrides", map[string]any{"filter": `subject.name = "` + slug + `"`}, &list); err != nil {
		return err
	}
	if err := r.check("the filter finds the system override", len(list.Overrides) == 1 && list.Overrides[0].Subject == robot, "got %+v", list.Overrides); err != nil {
		return err
	}

	as := *r
	as.token, as.passed = tok.Secret, 0
	defer func() { r.passed += as.passed }()
	if err := as.call("IdentityService/WhoAmi", struct{}{}, nil); err != nil {
		return err
	}
	var quota struct {
		Counters []systemCounter `json:"counters"`
	}
	if err := as.call("GuardrailService/GetSystemQuota", struct{}{}, &quota); err != nil {
		return err
	}
	api := slices.IndexFunc(quota.Counters, func(c systemCounter) bool { return c.Operation == "SYSTEM_OPERATION_API" })
	if err := as.check("the quota shows the account its own API limit, spent by this call too",
		api >= 0 && quota.Counters[api].Limit == 2 && quota.Counters[api].Used >= 1 && quota.Counters[api].Personal,
		"got %+v", quota.Counters); err != nil {
		return err
	}
	st, err = as.refusedWith("a call over the API rate is RESOURCE_EXHAUSTED", codeResourceExhausted, true, "IdentityService/WhoAmi", struct{}{})
	if err != nil {
		return err
	}
	if err := as.check("the refusal names the system limit and when to retry", st.says("system/api") && st.says("retryDelay"), "got %+v", st); err != nil {
		return err
	}
	var me subject
	if err := r.call("IdentityService/WhoAmi", struct{}{}, &me); err != nil {
		return err
	}
	if err := r.check("another subject is not refused", me.Name != "" && me != robot, "got %+v", me); err != nil {
		return err
	}

	var updated systemOverride
	if err := r.call("GuardrailService/UpdateSystemGuardrailOverride", map[string]any{
		"systemGuardrailOverride": map[string]any{"subject": robot, "apiRatePerUser": map[string]any{"requests": 0}},
		"updateMask":              map[string]any{"paths": []string{"api_rate_per_user"}},
	}, &updated); err != nil {
		return err
	}
	if err := r.check("zero requests in an override is no limit", updated.APIRatePerUser != nil && updated.APIRatePerUser.Requests == 0, "got %+v", updated); err != nil {
		return err
	}
	if err := as.call("IdentityService/WhoAmi", struct{}{}, nil); err != nil {
		return fmt.Errorf("the account is let through once its limit is lifted: %w", err)
	}

	if err := r.call("GuardrailService/DeleteSystemGuardrailOverride", address, nil); err != nil {
		return err
	}
	_, err = r.refusedWith("a removed system override is gone", codeNotFound, true, "GuardrailService/GetSystemGuardrailOverride", address)
	return err
}

// systemSettings changes who may use MCP and puts it back.
func (r *run) systemSettings() error {
	var got struct {
		MCPAccess string `json:"mcpAccess"`
	}
	if err := r.call("SystemSettingsService/GetSystemSettings", struct{}{}, &got); err != nil {
		return err
	}
	if err := r.check("MCP is for everyone until someone says otherwise", got.MCPAccess == "MCP_ACCESS_EVERYONE", "got %q", got.MCPAccess); err != nil {
		return err
	}
	set := func(access string) map[string]any {
		return map[string]any{"systemSettings": map[string]any{"mcpAccess": access}}
	}
	if err := r.call("SystemSettingsService/UpdateSystemSettings", set("MCP_ACCESS_PERMISSION"), &got); err != nil {
		return err
	}
	defer func() { _ = r.call("SystemSettingsService/UpdateSystemSettings", set("MCP_ACCESS_EVERYONE"), nil) }()
	if err := r.check("the MCP setting is changed", got.MCPAccess == "MCP_ACCESS_PERMISSION", "got %q", got.MCPAccess); err != nil {
		return err
	}
	got.MCPAccess = ""
	if err := r.call("SystemSettingsService/GetSystemSettings", struct{}{}, &got); err != nil {
		return err
	}
	if err := r.check("the MCP setting reads back", got.MCPAccess == "MCP_ACCESS_PERMISSION", "got %q", got.MCPAccess); err != nil {
		return err
	}
	_, err := r.refusedWith("a setting without a value is refused", codeInvalidArgument, true, "SystemSettingsService/UpdateSystemSettings", set("MCP_ACCESS_UNSPECIFIED"))
	return err
}

type auditEvent struct {
	Action     string `json:"action"`
	Outcome    string `json:"outcome"`
	ActorKind  string `json:"actorKind"`
	Via        string `json:"via"`
	TargetKind string `json:"targetKind"`
	TargetSlug string `json:"targetSlug"`
}

// audit reads back what the earlier checks did: users() created a person,
// regenerated the invite and switched them off, all over this API.
func (r *run) audit(sourceSlug string) error {
	start := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	end := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	var page struct {
		AuditEvents []auditEvent `json:"auditEvents"`
	}
	if err := r.call("AuditService/ListAuditEvents", map[string]any{
		"startTime": start, "endTime": end, "orderBy": "create_time",
		"filter": `target_kind = "user" and target_slug = "` + r.user + `"`,
	}, &page); err != nil {
		return err
	}
	var got []string
	for _, e := range page.AuditEvents {
		got = append(got, e.Action)
	}
	want := []string{"user.create", "user.invite.regenerate", "user.deactivate"}
	if err := r.check("the log holds what was done to the person, in order", slices.Equal(got, want), "want %v, got %v", want, got); err != nil {
		return err
	}
	first := page.AuditEvents[0]
	if err := r.check("a change over the API is recorded as the token's owner, via api",
		first.ActorKind == "user" && first.Via == "api" && first.Outcome == "ok", "got %+v", first); err != nil {
		return err
	}

	if err := r.call("AuditService/ListAuditEvents", map[string]any{
		"startTime": start, "endTime": end,
		"resource": source(sourceSlug),
	}, &page); err != nil {
		return err
	}
	created := slices.ContainsFunc(page.AuditEvents, func(e auditEvent) bool { return e.Action == "source.create" })
	if err := r.check("the source's history holds its creation", created, "got %+v", page.AuditEvents); err != nil {
		return err
	}

	if err := r.call("AuditService/ListAuditEvents", map[string]any{"startTime": start, "endTime": end, "mine": true}, &page); err != nil {
		return err
	}
	if err := r.check("the caller reads its own history", len(page.AuditEvents) > 0, "got none"); err != nil {
		return err
	}

	st, err := r.refusedWith("the window is required", codeInvalidArgument, true, "AuditService/ListAuditEvents", map[string]any{"endTime": end})
	if err != nil {
		return err
	}
	return r.check("the refusal names start_time", st.names("start_time"), "got %+v", st)
}

func (st rpcError) says(text string) bool {
	raw, _ := json.Marshal(st.Details)
	return strings.Contains(string(raw), text) || strings.Contains(st.Message, text)
}

func (r *run) filters(sourceSlug string) error {
	var sources struct {
		Sources []struct {
			Slug string `json:"slug"`
		} `json:"sources"`
	}
	if err := r.call("SourceService/ListSources", map[string]any{
		"filter": `kind = "CONNECTION_KIND_CLICKHOUSE" and slug = "` + sourceSlug + `"`,
	}, &sources); err != nil {
		return err
	}
	if err := r.check("a filter on an enum and a slug finds the source", len(sources.Sources) == 1 && sources.Sources[0].Slug == sourceSlug, "got %+v", sources.Sources); err != nil {
		return err
	}

	st, err := r.refusedWith("an enum by its stored value is refused", codeInvalidArgument, true, "SourceService/ListSources", map[string]any{"filter": `kind = "clickhouse"`})
	if err != nil {
		return err
	}
	if err := r.check("the refusal lists the values there are", st.names("filter") && st.says("CONNECTION_KIND_CLICKHOUSE"), "got %+v", st); err != nil {
		return err
	}
	st, err = r.refusedWith("an unknown field is refused", codeInvalidArgument, true, "SourceService/ListSources", map[string]any{"filter": `table = "otel_logs"`})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names the field and lists the known ones", st.says("unknown field") && st.says("table") && st.says("create_time"), "got %+v", st); err != nil {
		return err
	}

	var owners struct {
		RoleBindings []binding `json:"roleBindings"`
	}
	if err := r.call("AccessService/ListRoleBindings", map[string]any{
		"resource": source(sourceSlug),
		"filter":   `subject.kind = "SUBJECT_KIND_USER" and role = "tlsc-owner"`,
	}, &owners); err != nil {
		return err
	}
	ownersOnly := len(owners.RoleBindings) > 0
	for _, b := range owners.RoleBindings {
		ownersOnly = ownersOnly && b.Role == "tlsc-owner" && b.Subject.Kind == "SUBJECT_KIND_USER"
	}
	if err := r.check("a nested field filters the bindings", ownersOnly, "got %+v", owners.RoleBindings); err != nil {
		return err
	}

	type role struct {
		Name string `json:"name"`
	}
	var roles struct {
		Roles         []role `json:"roles"`
		NextPageToken string `json:"nextPageToken"`
	}
	onSources := `kind = "RESOURCE_KIND_SOURCE"`
	if err := r.call("RoleService/ListRoles", map[string]any{"filter": onSources, "orderBy": "name desc", "pageSize": 200}, &roles); err != nil {
		return err
	}
	names := make([]string, len(roles.Roles))
	for i, x := range roles.Roles {
		names[i] = x.Name
	}
	descending := len(names) > 1 && slices.IsSortedFunc(names, func(a, b string) int { return strings.Compare(b, a) })
	if err := r.check("order_by sorts the filtered list", descending, "got %v", names); err != nil {
		return err
	}

	if err := r.call("RoleService/ListRoles", map[string]any{"filter": onSources, "pageSize": 1}, &roles); err != nil {
		return err
	}
	if err := r.check("a filtered list pages", roles.NextPageToken != "", "no next page"); err != nil {
		return err
	}
	st, err = r.refusedWith("a page token is bound to its filter", codeInvalidArgument, true, "RoleService/ListRoles",
		map[string]any{"filter": `kind = "RESOURCE_KIND_CONNECTION"`, "pageSize": 1, "pageToken": roles.NextPageToken})
	if err != nil {
		return err
	}
	return r.check("the refusal names page_token", st.names("page_token"), "got %+v", st)
}

func (st rpcError) text() string {
	raw, _ := json.Marshal(st.Details)
	return st.Message + " " + string(raw)
}

func (r *run) dockerSource(srcSlug string) error {
	st, err := r.refused(true, "QueryService/QueryDockerContainers", map[string]any{"source": srcSlug, "filter": `state = "running"`})
	if err != nil {
		return err
	}
	if err := r.check("the containers of a Docker source without a daemon are UNAVAILABLE", st.Code == codeUnavailable && strings.Contains(st.text(), "DATA_SOURCE_ERROR"),
		"got %d: %s", st.Code, st.text()); err != nil {
		return err
	}
	if _, err := r.refusedWith("a Docker source has no Kubernetes streams", codeFailedPrecondition, true, "QueryService/QueryKubernetesStreams", map[string]any{"source": srcSlug}); err != nil {
		return err
	}

	target := source(srcSlug)
	if err := r.call("GuardrailService/UpdateGuardrails", map[string]any{
		"guardrails": map[string]any{"resource": target, "maxConcurrent": 7}, "updateMask": map[string]any{"paths": []string{"max_concurrent"}},
	}, nil); err != nil {
		return err
	}
	var listed struct {
		Guardrails []struct {
			Resource      resource `json:"resource"`
			MaxConcurrent int      `json:"maxConcurrent"`
		} `json:"guardrails"`
	}
	if err := r.call("GuardrailService/ListGuardrails", map[string]any{"filter": `resource.name = "` + srcSlug + `" and max_concurrent = 7`}, &listed); err != nil {
		return err
	}
	if err := r.check("ListGuardrails finds the guardrails of the source by a filter",
		len(listed.Guardrails) == 1 && listed.Guardrails[0].Resource.Name == srcSlug && listed.Guardrails[0].MaxConcurrent == 7, "got %+v", listed.Guardrails); err != nil {
		return err
	}
	_, err = r.refusedWith("a duration cannot be filtered on", codeInvalidArgument, true, "GuardrailService/ListGuardrails", map[string]any{"filter": "timeout = 1"})
	return err
}

func (r *run) parity(me subject, sourceSlug string) error {
	var src struct {
		Connection  string   `json:"connection"`
		Permissions []string `json:"permissions"`
	}
	if err := r.call("SourceService/GetSource", map[string]any{"slug": sourceSlug}, &src); err != nil {
		return err
	}
	if err := r.check("a source names what the caller may do with it", slices.Contains(src.Permissions, "read") && slices.IsSorted(src.Permissions),
		"got %v", src.Permissions); err != nil {
		return err
	}
	var conn map[string]any
	if err := r.call("ConnectionService/GetConnection", map[string]any{"slug": src.Connection}, &conn); err != nil {
		return err
	}
	ch, _ := conn["clickhouse"].(map[string]any)
	if err := r.check("a connection names what the caller may do with it", ch != nil && conn["permissions"] != nil, "got %v", conn); err != nil {
		return err
	}

	if err := r.call("ConnectionService/TestConnection", map[string]any{"slug": src.Connection, "connection": map[string]any{"clickhouse": ch}}, nil); err != nil {
		return err
	}
	const secret = "e2e-draft-secret"
	draft := map[string]any{"host": ch["host"], "port": 1, "user": ch["user"], "ssl": false, "verify": false, "password": secret}
	st, err := r.refusedWith("a draft that reaches nothing is FAILED_PRECONDITION", codeFailedPrecondition, true, "ConnectionService/TestConnection",
		map[string]any{"connection": map[string]any{"clickhouse": draft}})
	if err != nil {
		return err
	}
	if err := r.check("the refusal of a draft does not carry its password", !strings.Contains(st.text(), secret), "got %s", st.Message); err != nil {
		return err
	}
	if _, err := r.refusedWith("a test with neither slug nor connection is INVALID_ARGUMENT", codeInvalidArgument, true, "ConnectionService/TestConnection", map[string]any{}); err != nil {
		return err
	}

	type block struct {
		Key   string `json:"key"`
		Error string `json:"error"`
	}
	var status struct {
		Kind   string  `json:"kind"`
		Blocks []block `json:"blocks"`
	}
	if err := r.call("ConnectionService/GetConnectionStatus", map[string]any{"slug": src.Connection}, &status); err != nil {
		return err
	}
	hasServer := slices.ContainsFunc(status.Blocks, func(b block) bool { return b.Key == "server" && b.Error == "" })
	if err := r.check("the status of a ClickHouse connection has a server block", status.Kind == "CONNECTION_KIND_CLICKHOUSE" && hasServer, "got %+v", status); err != nil {
		return err
	}
	status.Blocks = nil
	if err := r.call("SourceService/GetSourceStatus", map[string]any{"slug": sourceSlug}, &status); err != nil {
		return err
	}
	hasTable := slices.ContainsFunc(status.Blocks, func(b block) bool { return b.Key == "table" })
	if err := r.check("the status of a ClickHouse source has a table block", hasTable, "got %+v", status); err != nil {
		return err
	}
	if _, err := r.refusedWith("a ClickHouse source has no Kubernetes metadata", codeFailedPrecondition, true, "SourceService/GetKubernetesMetadataStatus", map[string]any{"slug": sourceSlug}); err != nil {
		return err
	}
	if _, err := r.refusedWith("a ClickHouse source has no Docker containers", codeFailedPrecondition, true, "QueryService/QueryDockerContainers", map[string]any{"source": sourceSlug}); err != nil {
		return err
	}

	var values struct {
		Values []string `json:"values"`
	}
	if err := r.call("QueryService/QueryColumnValues", map[string]any{"source": sourceSlug, "column": "ServiceName", "start": "now-3650d"}, &values); err != nil {
		return err
	}
	if err := r.check("QueryColumnValues reads the values of a column", len(values.Values) > 0, "got %v", values.Values); err != nil {
		return err
	}
	st, err = r.refusedWith("a bad start is INVALID_ARGUMENT", codeInvalidArgument, true, "QueryService/QueryColumnValues",
		map[string]any{"source": sourceSlug, "column": "ServiceName", "start": "yesterday-ish"})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names start", st.names("start"), "got %+v", st); err != nil {
		return err
	}

	var grantable struct {
		GrantableRoles []struct {
			Role      string `json:"role"`
			Grantable bool   `json:"grantable"`
		} `json:"grantableRoles"`
		TotalSize int `json:"totalSize"`
	}
	if err := r.call("AccessService/ListGrantableRoles", map[string]any{"resource": source(sourceSlug), "filter": `role = "tlsc-owner"`}, &grantable); err != nil {
		return err
	}
	if err := r.check("the admin may grant the owner role on a source",
		len(grantable.GrantableRoles) == 1 && grantable.GrantableRoles[0].Role == "tlsc-owner" && grantable.GrantableRoles[0].Grantable, "got %+v", grantable); err != nil {
		return err
	}

	var subjects struct {
		Subjects []struct {
			Subject subject `json:"subject"`
		} `json:"subjects"`
	}
	if err := r.call("AccessService/ListSubjects", map[string]any{"kind": "SUBJECT_KIND_USER", "filter": `subject.name = "` + me.Name + `"`}, &subjects); err != nil {
		return err
	}
	if err := r.check("ListSubjects finds the caller by name", len(subjects.Subjects) == 1 && subjects.Subjects[0].Subject == me, "got %+v", subjects.Subjects); err != nil {
		return err
	}
	if _, err := r.refusedWith("ListSubjects needs a kind", codeInvalidArgument, true, "AccessService/ListSubjects", map[string]any{}); err != nil {
		return err
	}

	if err := r.call("ServiceAccountService/GetOrphanedServiceAccounts", map[string]any{"disabledUser": me.Name}, nil); err != nil {
		return err
	}
	if _, err := r.refusedWith("an unknown user is NOT_FOUND", codeNotFound, true, "ServiceAccountService/GetOrphanedServiceAccounts", map[string]any{"disabledUser": runID("e2e-nobody-")}); err != nil {
		return err
	}
	if _, err := r.refusedWith("a request without a change is INVALID_ARGUMENT", codeInvalidArgument, true, "ServiceAccountService/GetOrphanedServiceAccounts", map[string]any{}); err != nil {
		return err
	}

	var schema struct {
		Fields []struct {
			Name string `json:"name"`
		} `json:"fields"`
	}
	if err := r.call("AuditService/GetAuditFilterSchema", struct{}{}, &schema); err != nil {
		return err
	}
	hasIP := slices.ContainsFunc(schema.Fields, func(f struct {
		Name string `json:"name"`
	}) bool {
		return f.Name == "ip"
	})
	return r.check("the admin's audit filter schema has the client fields", hasIP, "got %+v", schema.Fields)
}

func (st rpcError) reason(reason string) bool {
	raw, _ := json.Marshal(st.Details)
	return strings.Contains(string(raw), `"reason":"`+reason+`"`)
}

func (r *run) conditional() error {
	type connection struct {
		Slug        string `json:"slug"`
		Description string `json:"description"`
		Etag        string `json:"etag"`
	}
	slug := runID("e2e-grpc-cond-")
	body := map[string]any{"slug": slug, "name": slug, "docker": map[string]any{"address": "unix:///var/run/docker.sock"}}
	get := func() (connection, error) {
		var c connection
		return c, r.call("ConnectionService/GetConnection", map[string]any{"slug": slug}, &c)
	}
	update := func(description, etag string, validate bool) error {
		return r.call("ConnectionService/UpdateConnection", map[string]any{
			"connection":   map[string]any{"slug": slug, "description": description, "etag": etag},
			"updateMask":   map[string]any{"paths": []string{"description"}},
			"validateOnly": validate,
		}, nil)
	}

	if err := r.call("ConnectionService/CreateConnection", map[string]any{"connection": body, "validateOnly": true}, nil); err != nil {
		return err
	}
	if _, err := r.refusedWith("validate_only creates nothing", 5, true, "ConnectionService/GetConnection", map[string]any{"slug": slug}); err != nil {
		return err
	}
	if err := r.call("ConnectionService/CreateConnection", map[string]any{"connection": body}, nil); err != nil {
		return err
	}
	deleted := false
	defer func() {
		if !deleted {
			_ = r.call("ConnectionService/DeleteConnection", map[string]any{"slug": slug}, nil)
		}
	}()
	first, err := get()
	if err != nil {
		return err
	}
	if err := r.check("a connection has an etag", first.Etag != "", "got %+v", first); err != nil {
		return err
	}
	if err := update("dry", first.Etag, true); err != nil {
		return err
	}
	if err := update(first.Description, "", false); err != nil {
		return err
	}
	same, err := get()
	if err != nil {
		return err
	}
	if err := r.check("validate_only and an update without a change keep the etag", same.Etag == first.Etag && same.Description == first.Description, "got %+v, was %+v", same, first); err != nil {
		return err
	}
	if err := update("changed", first.Etag, false); err != nil {
		return err
	}
	changed, err := get()
	if err != nil {
		return err
	}
	if err := r.check("a change gives a new etag", changed.Etag != first.Etag, "etag stayed %s", first.Etag); err != nil {
		return err
	}
	st, err := r.refusedWith("an update with a stale etag is aborted", 10, true, "ConnectionService/UpdateConnection", map[string]any{
		"connection": map[string]any{"slug": slug, "description": "stale", "etag": first.Etag},
		"updateMask": map[string]any{"paths": []string{"description"}},
	})
	if err != nil {
		return err
	}
	if err := r.check("the refusal names ETAG_MISMATCH", st.reason("ETAG_MISMATCH"), "got %s", st.text()); err != nil {
		return err
	}
	if _, err := r.refusedWith("a delete with a stale etag is aborted", 10, true, "ConnectionService/DeleteConnection", map[string]any{"slug": slug, "etag": first.Etag}); err != nil {
		return err
	}
	if err := r.call("ConnectionService/DeleteConnection", map[string]any{"slug": slug, "etag": changed.Etag, "validateOnly": true}, nil); err != nil {
		return err
	}
	if _, err := get(); err != nil {
		return r.check("validate_only deletes nothing", false, "%v", err)
	}
	if err := r.call("ConnectionService/DeleteConnection", map[string]any{"slug": slug, "etag": changed.Etag}, nil); err != nil {
		return err
	}
	deleted = true

	cluster := map[string]any{"slug": runID("e2e-grpc-k8s-"), "name": "e2e k8s", "kubernetes": map[string]any{
		"credentials": map[string]any{"server": "https://kubernetes.example:6443"},
	}}
	if _, err := r.refusedWith("a dry run without the token fails as the real call would", 3, true, "ConnectionService/CreateConnection",
		map[string]any{"connection": cluster, "validateOnly": true}); err != nil {
		return err
	}
	if err := r.call("ConnectionService/CreateConnection", map[string]any{"connection": cluster, "validateOnly": true, "uncheckedSecrets": []string{"token"}}, nil); err != nil {
		return r.check("a token named in unchecked_secrets counts as sent", false, "%v", err)
	}
	_, err = r.refusedWith("unchecked_secrets goes only with validate_only", 3, true, "ConnectionService/CreateConnection",
		map[string]any{"connection": cluster, "uncheckedSecrets": []string{"token"}})
	return err
}
