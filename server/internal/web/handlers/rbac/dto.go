package rbac

import "time"

type userResponse struct {
	Username      string     `json:"username"`
	FirstName     string     `json:"first_name"`
	LastName      string     `json:"last_name"`
	LastLogin     *time.Time `json:"last_login"`
	Groups        []groupRef `json:"groups"`
	IsActive      bool       `json:"is_active"`
	Provider      string     `json:"provider"`
	ProviderLogin string     `json:"provider_login,omitempty"`
	Pending       bool       `json:"pending"`
	Roles         []string   `json:"roles"`

	InviteExpiresAt *time.Time `json:"invite_expires_at"`
	InviteExpired   bool       `json:"invite_expired"`

	Manager      string            `json:"manager,omitempty"`
	RoleManagers map[string]string `json:"role_managers,omitempty"`
}

type groupRef struct {
	Slug  string   `json:"slug"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
}

type simpleUserResponse struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type simpleGroupResponse struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type groupResponse struct {
	Slug         string            `json:"slug"`
	Name         string            `json:"name"`
	UserCount    int               `json:"user_count"`
	Roles        []string          `json:"roles"`
	Manager      string            `json:"manager,omitempty"`
	RoleManagers map[string]string `json:"role_managers,omitempty"`
	OIDCManaged  bool              `json:"oidc_managed"`
}

type groupListEntryResponse struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	UserCount int    `json:"user_count"`
	Manager   string `json:"manager,omitempty"`
}

type groupMember struct {
	Username      string     `json:"username"`
	FirstName     string     `json:"first_name"`
	LastName      string     `json:"last_name"`
	IsActive      bool       `json:"is_active"`
	LastLogin     *time.Time `json:"last_login"`
	Provider      string     `json:"provider,omitempty"`
	ProviderLogin string     `json:"provider_login,omitempty"`
}

type newGroupResponse struct {
	Slug string `json:"slug"`
}

type roleResponse struct {
	Slug         string     `json:"slug"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	Builtin      bool       `json:"builtin"`
	Type         string     `json:"type"`
	Permissions  []string   `json:"permissions"`
	Users        int        `json:"users"`
	Groups       int        `json:"groups"`
	BindingCount int        `json:"binding_count"`
	CreatedAt    *time.Time `json:"created_at"`
	UpdatedAt    *time.Time `json:"updated_at"`
	Manager      string     `json:"manager,omitempty"`
}
