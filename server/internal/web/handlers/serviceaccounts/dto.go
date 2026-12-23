package serviceaccounts

import (
	"time"

	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
)

type accountResponse struct {
	Slug            string     `json:"slug"`
	Description     string     `json:"description"`
	IsActive        bool       `json:"is_active"`
	CreatedAt       time.Time  `json:"created_at"`
	CreatedBy       string     `json:"created_by"`
	TokenCount      int        `json:"token_count"`
	TokenLastUsedAt *time.Time `json:"token_last_used_at"`
	OwnerUsers      int        `json:"owner_users"`
	OwnerGroups     int        `json:"owner_groups"`
	OwnerAccounts   int        `json:"owner_accounts"`
	HasActiveOwner  *bool      `json:"has_active_owner,omitempty"`
	Permissions     []string   `json:"permissions"`
	Manager         string     `json:"manager,omitempty"`
}

type createRequest struct {
	Slug        string `json:"slug"`
	Description string `json:"description"`
}

type updateRequest struct {
	Description *string `json:"description"`
	IsActive    *bool   `json:"is_active"`
}

type roleBindingResponse struct {
	Role    string            `json:"role"`
	User    *roleBindingUser  `json:"user"`
	Group   *roleBindingGroup `json:"group"`
	Manager string            `json:"manager,omitempty"`
}

type roleBindingUser struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	IsActive  bool   `json:"is_active"`
}

type roleBindingGroup struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type roleMutationRequest struct {
	Subject struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"subject"`
	Role string `json:"role"`
}

func (r roleMutationRequest) toDomain() sadomain.RoleMutationInput {
	return sadomain.RoleMutationInput{
		Subject: sadomain.Subject{Kind: r.Subject.Kind, Name: r.Subject.Name},
		Role:    r.Role,
	}
}

type grantResponse struct {
	Kind    string `json:"kind"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Manager string `json:"manager,omitempty"`
}
