package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	uismokepb "github.com/iamtelescope/telescope-e2e/tasks/ui_smoke"
)

type uiSmoke struct{}

type check struct {
	method string
	path   string
	body   any
}

func (uiSmoke) Execute(ctx context.Context, in *uismokepb.Input) (*uismokepb.Output, error) {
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
	slug := in.GetSource().GetSlug()
	if slug == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	connSlug := in.GetConnection().GetSlug()

	log := sdk.Logger()
	log.Info("logging in", "base", base, "username", username)
	sess, err := tele.Login(ctx, base, username, password)
	if err != nil {
		return nil, err
	}

	timeRange := map[string]any{"from": 1750000000000, "to": 1750003600000}
	checks := []check{
		{method: "GET", path: "/ui/v1/config"},
		{method: "GET", path: "/ui/v1/auth/whoami"},
		{method: "GET", path: "/ui/v1/auth/api-tokens"},
		{method: "GET", path: "/ui/v1/auth/api-tokens/permissions"},
		{method: "GET", path: "/ui/v1/service-accounts"},
		{method: "GET", path: "/ui/v1/service-accounts?mine=true"},
		{method: "GET", path: "/ui/v1/rbac/simple-users?kind=service_account"},
		{method: "GET", path: "/ui/v1/rbac/simple-users"},
		{method: "GET", path: "/ui/v1/rbac/users"},
		{method: "GET", path: "/ui/v1/rbac/simple-groups"},
		{method: "GET", path: "/ui/v1/rbac/groups"},
		{method: "GET", path: "/ui/v1/rbac/roles"},
		{method: "GET", path: "/ui/v1/connections"},
		{method: "GET", path: "/ui/v1/connections/" + connSlug},
		{method: "GET", path: "/ui/v1/connections/" + connSlug + "/role-bindings?subject=user"},
		{method: "GET", path: "/ui/v1/connections/" + connSlug + "/role-bindings?subject=group"},
		{method: "GET", path: "/ui/v1/connections/" + connSlug + "/role-bindings?subject=service_account"},
		{method: "GET", path: "/ui/v1/sources"},
		{method: "GET", path: "/ui/v1/sources/" + slug},
		{method: "GET", path: "/ui/v1/sources/" + slug + "/role-bindings?subject=user"},
		{method: "GET", path: "/ui/v1/sources/" + slug + "/role-bindings?subject=group"},
		{method: "GET", path: "/ui/v1/sources/" + slug + "/role-bindings?subject=service_account"},
		{method: "GET", path: "/ui/v1/sources/" + slug + "/saved-views"},
		{method: "GET", path: "/ui/v1/sources/" + slug + "/context-columns-data"},

		{method: "POST", path: "/ui/v1/sources/" + slug + "/data", body: merge(timeRange, map[string]any{
			"columns": "Timestamp,Body", "query": "", "limit": 10,
			"context_columns": map[string]any{},
		})},
		{method: "POST", path: "/ui/v1/sources/" + slug + "/graph-data", body: merge(timeRange, map[string]any{
			"query": "", "group_by": "",
			"context_columns": map[string]any{},
		})},
		{method: "POST", path: "/ui/v1/sources/" + slug + "/autocomplete", body: merge(timeRange, map[string]any{
			"column": "SeverityText", "value": "",
		})},
	}

	var failures []string
	fail := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Error("check failed", "detail", msg)
		failures = append(failures, msg)
	}
	for _, c := range checks {
		var status int
		var body []byte
		var err error
		if c.method == "GET" {
			status, body, err = sess.GetJSON(ctx, c.path)
		} else {
			status, body, err = sess.PostJSON(ctx, c.path, c.body)
		}
		if err != nil {
			fail("%s %s: %v", c.method, c.path, err)
			continue
		}
		if status != 200 {
			fail("%s %s: HTTP %d: %.300s", c.method, c.path, status, body)
			continue
		}
		var env struct {
			Result *bool `json:"result"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			fail("%s %s: non-JSON body: %.300s", c.method, c.path, body)
			continue
		}
		if env.Result == nil || !*env.Result {
			fail("%s %s: result != true: %.300s", c.method, c.path, body)
			continue
		}
		log.Info("ok", "method", c.method, "path", c.path)
	}

	if len(failures) > 0 {
		return nil, fmt.Errorf("%d/%d endpoints failed:\n  %s",
			len(failures), len(checks), strings.Join(failures, "\n  "))
	}
	log.Info("ui surface swept", "endpoints", len(checks))
	return &uismokepb.Output{EndpointsChecked: int32(len(checks))}, nil
}

func merge(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func main() {
	sdk.RunProto[*uismokepb.Input, *uismokepb.Output](uiSmoke{})
}
