package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	customrolespb "github.com/iamtelescope/telescope-e2e/tasks/custom_roles"
)

type customRoles struct{}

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
	ctx    context.Context
	sess   *tele.Session
	source string
	passed int
}

func (r *run) ui(method, path string, body any) (envelope, error) {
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
	if code != http.StatusOK {
		return envelope{}, fmt.Errorf("%s %s: HTTP %d: %.300s", method, path, code, raw)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return envelope{}, fmt.Errorf("%s %s: non-JSON body: %.300s", method, path, raw)
	}
	return env, nil
}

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

func (customRoles) Execute(ctx context.Context, in *customrolespb.Input) (*customrolespb.Output, error) {
	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	tc := in.GetTelescope()
	if tc.GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	source := in.GetSource().GetSlug()
	if source == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	sess, err := tele.Login(ctx, fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort()), username, password)
	if err != nil {
		return nil, err
	}
	r := &run{ctx: ctx, sess: sess, source: source}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	role := "e2e-delegates-" + suffix
	actor := "e2e-role-actor-" + suffix
	target := "e2e-role-target-" + suffix
	roleDeleted := false
	var accounts []string
	defer func() {
		if !roleDeleted {
			if _, err := r.ui(http.MethodDelete, "/ui/v1/rbac/roles/source/"+role, nil); err != nil {
				sdk.Logger().Warn("cleanup failed", "role", role, "error", err)
			}
		}
		for _, a := range accounts {
			if _, err := r.ui(http.MethodDelete, "/ui/v1/service-accounts/"+a, nil); err != nil {
				sdk.Logger().Warn("cleanup failed", "account", a, "error", err)
			}
		}
	}()

	env, err := r.ok(http.MethodPost, "/ui/v1/rbac/roles", map[string]any{
		"kind": "source", "slug": role, "name": "E2E delegates " + suffix,
		"description": "created by the e2e suite", "permissions": []string{"read", "grant"},
	})
	if err != nil {
		return nil, err
	}
	var created struct {
		Slug        string   `json:"slug"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(env.Data, &created); err != nil {
		return nil, fmt.Errorf("decode role: %w", err)
	}
	slices.Sort(created.Permissions)
	if err := r.check("the custom role is created with its slug and permissions",
		created.Slug == role && slices.Equal(created.Permissions, []string{"grant", "read"}), "got %+v", created); err != nil {
		return nil, err
	}

	for _, a := range []string{actor, target} {
		if _, err := r.ok(http.MethodPost, "/ui/v1/service-accounts", map[string]string{"slug": a, "description": "created by the e2e suite"}); err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	if _, err := r.ok(http.MethodPost, "/ui/v1/sources/"+source+"/grant-role", map[string]any{
		"subject": map[string]string{"kind": "service_account", "name": actor}, "role": role,
	}); err != nil {
		return nil, err
	}

	env, err = r.ok(http.MethodPost, "/ui/v1/service-accounts/"+actor+"/tokens", map[string]any{
		"name": "e2e full", "mode": "full", "expires_at": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &tok); err != nil {
		return nil, fmt.Errorf("decode token: %w", err)
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), tok.Token)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	if err := r.grantsWithinTheRole(c, role, target); err != nil {
		return nil, err
	}
	if err := r.aChangeReachesTheHolder(c, role, target); err != nil {
		return nil, err
	}
	if err := r.builtinRolesStay(); err != nil {
		return nil, err
	}
	if err := r.deletingTheRoleRevokesIt(c, role); err != nil {
		return nil, err
	}
	roleDeleted = true

	sdk.Logger().Info("custom roles checked", "checks", r.passed)
	return &customrolespb.Output{ChecksPassed: int32(r.passed)}, nil
}

func (r *run) resource() *telescopev1.Resource {
	return &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: r.source}
}

func account(name string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: name}
}

func (r *run) grantsWithinTheRole(c *client.Client, role, target string) error {
	got, err := c.Sources.Get(r.ctx, &telescopev1.GetSourceRequest{Slug: r.source})
	if err != nil {
		return fmt.Errorf("GetSource through the custom role: %w", err)
	}
	if err := r.check("the custom role opens the source", got.GetSlug() == r.source, "got %q", got.GetSlug()); err != nil {
		return err
	}

	_, err = c.Access.Grant(r.ctx, &telescopev1.GrantRoleRequest{Resource: r.resource(), Subject: account(target), Role: "tlsc-owner"})
	if err := r.check("granting a wider role is refused by the coverage rule",
		client.IsReason(err, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS), "got %v", err); err != nil {
		return err
	}

	binding, err := c.Access.Grant(r.ctx, &telescopev1.GrantRoleRequest{Resource: r.resource(), Subject: account(target), Role: role})
	if err != nil {
		return fmt.Errorf("granting the role the caller holds: %w", err)
	}
	return r.check("the holder may grant the role it holds", binding.GetRole() == role, "got %q", binding.GetRole())
}

func (r *run) aChangeReachesTheHolder(c *client.Client, role, target string) error {
	if _, err := r.ok(http.MethodPatch, "/ui/v1/rbac/roles/source/"+role, map[string]any{"permissions": []string{"read"}}); err != nil {
		return err
	}
	err := c.Access.Revoke(r.ctx, &telescopev1.RevokeRoleRequest{Resource: r.resource(), Subject: account(target), Role: role})
	if err := r.check("without grant in the role, the holder can no longer revoke", status.Code(err) == codes.PermissionDenied, "got %v", err); err != nil {
		return err
	}
	env, err := r.ok(http.MethodGet, "/ui/v1/rbac/roles/source/"+role, nil)
	if err != nil {
		return err
	}
	var got struct {
		Permissions  []string `json:"permissions"`
		BindingCount int      `json:"binding_count"`
	}
	if err := json.Unmarshal(env.Data, &got); err != nil {
		return fmt.Errorf("decode role: %w", err)
	}
	return r.check("the changed role has its new permissions and both bindings",
		slices.Equal(got.Permissions, []string{"read"}) && got.BindingCount == 2, "got %+v", got)
}

func (r *run) builtinRolesStay() error {
	env, err := r.ui(http.MethodDelete, "/ui/v1/rbac/roles/source/tlsc-owner", nil)
	if err != nil {
		return err
	}
	return r.check("a built-in role cannot be deleted", !env.Result, "got result=true")
}

func (r *run) deletingTheRoleRevokesIt(c *client.Client, role string) error {
	if _, err := r.ok(http.MethodDelete, "/ui/v1/rbac/roles/source/"+role, nil); err != nil {
		return err
	}
	_, err := c.Sources.Get(r.ctx, &telescopev1.GetSourceRequest{Slug: r.source})
	if err := r.check("after the role is deleted the holder no longer sees the source", status.Code(err) == codes.NotFound, "got %v", err); err != nil {
		return err
	}
	env, err := r.ui(http.MethodGet, "/ui/v1/rbac/roles/source/"+role, nil)
	if err != nil {
		return err
	}
	return r.check("the deleted role is gone", !env.Result, "got result=true")
}

func main() {
	sdk.RunProto[*customrolespb.Input, *customrolespb.Output](customRoles{})
}
