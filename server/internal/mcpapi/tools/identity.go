package tools

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

type whoamiOut struct {
	Name           string              `json:"name"`
	ServiceAccount bool                `json:"service_account"`
	Token          string              `json:"token,omitempty"`
	Permissions    map[string][]string `json:"permissions"`
}

type versionOut struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

func (d Deps) identityTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "whoami",
			Title: "Who am I",
			Description: "Returns who this connection acts as and what it may do. " +
				"permissions.global holds on the whole server. permissions.source, permissions.connection and " +
				"permissions.service_account hold on at least one object of that kind, not on all of them: " +
				"the object lists show what is reachable.",
			ReadOnly: true,
			Needs:    needsNothing,
			Visible:  everyone,
		}, func(ctx context.Context, caller model.Principal, _ struct{}) (string, error) {
			id, err := d.Users.WhoAmI(ctx, caller)
			if err != nil {
				return "", err
			}
			reach, err := d.Users.Reach(ctx, caller)
			if err != nil {
				return "", err
			}
			out := whoamiOut{Name: id.Username, ServiceAccount: id.ServiceAccount, Token: caller.TokenSlug, Permissions: map[string][]string{}}
			for _, kind := range rbac.RoleKinds() {
				out.Permissions[kind] = reach.Permissions(kind)
			}
			return asJSON(out)
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "get_version",
			Title:       "Server version",
			Description: "Returns the version of the Telescope server.",
			ReadOnly:    true,
			Needs:       needsNothing,
			Visible:     everyone,
		}, func(context.Context, model.Principal, struct{}) (string, error) {
			return asJSON(versionOut{Version: d.Version, Commit: d.Commit})
		}),
	}
}
