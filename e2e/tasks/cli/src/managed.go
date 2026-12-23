package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
)

// managedObject is a connection that another tool manages: telescopectl, the
// web API and an agent each change it only after an explicit confirmation.
func (r *run) managedObject() error {
	x := &resources{run: r, suffix: fmt.Sprint(time.Now().UnixNano() % 1_000_000)}
	conn := "cli-tf-" + x.suffix
	defer func() {
		_, _ = x.dev("", "connection", "delete", conn, "--yes", "--ignore-manager")
	}()
	if _, err := x.must("", "connection", "create", conn, "--kind", "docker", "--name", conn, "--address", "unix:///var/run/docker.sock"); err != nil {
		return err
	}
	label := fmt.Sprintf(`{"connection":{"slug":%q,"manager":"terraform"},"update_mask":"manager"}`, conn)
	if _, err := x.must("", "api", "ConnectionService/UpdateConnection", "-d", label); err != nil {
		return err
	}

	res, err := x.dev("", "connection", "update", conn, "--description", "from the CLI", "-o", "json")
	if err != nil {
		return err
	}
	env, _ := parse(res.stdout, nil)
	if err := r.check("telescopectl refuses to change a connection that Terraform manages, and offers --ignore-manager",
		res.code == 1 && env.Error != nil && env.Error.Code == "managed_elsewhere" && strings.Contains(res.stdout, `"--ignore-manager"`),
		"exit %d %s", res.code, res.stdout); err != nil {
		return err
	}
	out, err := x.must("", "connection", "update", conn, "--description", "from the CLI", "--ignore-manager", "-o", "json")
	if err != nil {
		return err
	}
	if err := r.check("--ignore-manager changes it and keeps the label",
		strings.Contains(out, `"description": "from the CLI"`) && strings.Contains(out, `"manager": "terraform"`), "%s", out); err != nil {
		return err
	}
	out, err = x.must("", "connection", "get", conn, "-o", "yaml")
	if err != nil {
		return err
	}
	if err := r.check("a manifest has no manager", !strings.Contains(out, "manager"), "%s", out); err != nil {
		return err
	}

	path := "/ui/v1/connections/" + conn
	change := map[string]any{"kind": "docker", "slug": conn, "name": conn, "description": "from the web"}
	code, raw, err := r.sess.SendJSONWith(r.ctx, http.MethodPatch, path, change, nil)
	if err != nil {
		return err
	}
	var refused struct {
		Result bool `json:"result"`
		Data   struct {
			Managed struct {
				Manager string `json:"manager"`
			} `json:"managed"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &refused)
	if err := r.check("the web API refuses it and names the manager", code == http.StatusOK && !refused.Result && refused.Data.Managed.Manager == "terraform", "HTTP %d %.300s", code, raw); err != nil {
		return err
	}
	code, raw, err = r.sess.SendJSONWith(r.ctx, http.MethodPatch, path, change, map[string]string{"X-Telescope-Ignore-Manager": "true"})
	if err != nil {
		return err
	}
	if err := r.check("the web API changes it after the confirmation", code == http.StatusOK && strings.Contains(string(raw), `"result":true`), "HTTP %d %.300s", code, raw); err != nil {
		return err
	}

	data, err := r.ok(http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{"name": "e2e managed " + x.suffix, "mode": "full"})
	if err != nil {
		return err
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &tok); err != nil || tok.Token == "" {
		return fmt.Errorf("decode the agent's token: %v %.200q", err, data)
	}
	defer func() {
		_, _ = tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token, Method: "tools/call", Tool: "revoke_current_token"})
	}()
	tool := func(name string, args map[string]any) (string, bool, error) {
		answer, err := tele.MCP(r.ctx, r.base, tele.MCPCall{Token: tok.Token, Method: "tools/call", Tool: name, Arguments: args})
		if err != nil {
			return "", false, err
		}
		text, isError, err := answer.ToolText()
		if err != nil {
			return "", false, fmt.Errorf("%s: %w", name, err)
		}
		return text, isError, nil
	}
	text, isError, err := tool("get_connection", map[string]any{"slug": conn})
	if err != nil {
		return err
	}
	if err := r.check("an agent sees the manager as data", !isError && strings.Contains(text, `"manager":"terraform"`), "%.300q", text); err != nil {
		return err
	}
	text, isError, err = tool("delete_connection", map[string]any{"slug": conn})
	if err != nil {
		return err
	}
	if err := r.check("an agent is told who manages it and deletes nothing", isError && strings.Contains(text, `managed by "terraform"`) && strings.Contains(text, "ignore_manager"), "%.300q", text); err != nil {
		return err
	}
	text, isError, err = tool("delete_connection", map[string]any{"slug": conn, "ignore_manager": true})
	if err != nil {
		return err
	}
	return r.check("an agent deletes it with ignore_manager", !isError && strings.Contains(text, conn), "%.300q", text)
}
