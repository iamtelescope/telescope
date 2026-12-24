package connections

import (
	"encoding/json"
	"time"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
)

type connectionResponse struct {
	Kind        string                    `json:"kind"`
	Slug        string                    `json:"slug"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Data        connsdomain.Data          `json:"data"`
	Secrets     map[string]secretPresence `json:"secrets"`
	CreatedAt   time.Time                 `json:"created_at"`
	UpdatedAt   time.Time                 `json:"updated_at"`
	Permissions []string                  `json:"permissions"`
	Manager     string                    `json:"manager,omitempty"`
}

type secretPresence struct {
	Set        bool       `json:"set"`
	Unreadable bool       `json:"unreadable,omitempty"`
	Revision   string     `json:"revision,omitempty"`
	ChangedAt  *time.Time `json:"changed_at,omitempty"`
}

type listEntryResponse struct {
	Kind        string    `json:"kind"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Permissions []string  `json:"permissions"`
	Manager     string    `json:"manager,omitempty"`
}

type newSlugResponse struct {
	Slug string `json:"slug"`
}

type connectionRequest struct {
	Kind        string          `json:"kind"`
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Data        json.RawMessage `json:"data"`
	Secrets     json.RawMessage `json:"secrets"`
}

type roleBindingResponse struct {
	User       *roleBindingUser  `json:"user"`
	Group      *roleBindingGroup `json:"group"`
	Connection string            `json:"connection"`
	Role       string            `json:"role"`
	Manager    string            `json:"manager,omitempty"`
}

type roleBindingUser struct {
	Username  string     `json:"username"`
	Kind      string     `json:"kind"`
	FirstName string     `json:"first_name"`
	LastName  string     `json:"last_name"`
	LastLogin *time.Time `json:"last_login"`
	IsActive  bool       `json:"is_active"`
}

type roleBindingGroup struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type roleMutationRequest struct {
	Subject subject `json:"subject"`
	Role    string  `json:"role"`
}

type subject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type connectionTestRequest struct {
	Context string          `json:"context"`
	Data    json.RawMessage `json:"data"`
	Secrets json.RawMessage `json:"secrets"`
}
