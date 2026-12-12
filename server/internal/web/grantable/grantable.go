package grantable

import "github.com/iamtelescope/telescope/internal/rbac"

type Role struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
	Allowed     bool     `json:"allowed"`
	Missing     []string `json:"missing"`
}

func From(in []rbac.GrantableRole) []Role {
	out := make([]Role, 0, len(in))
	for _, g := range in {
		out = append(out, Role{
			Slug: g.Role.Slug, Name: g.Role.Name, Description: g.Role.Description, Builtin: g.Builtin,
			Permissions: append(append([]string{}, g.Role.Permissions...), g.Role.Unknown...),
			Allowed:     len(g.Missing) == 0, Missing: append([]string{}, g.Missing...),
		})
	}
	return out
}
