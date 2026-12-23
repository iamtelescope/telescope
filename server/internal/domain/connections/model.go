package connections

import (
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
)

type Connection struct {
	ID          int64
	UID         string
	Kind        string
	Slug        string
	Name        string
	Description string
	Data        Data

	Secrets     PresenceMap
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Permissions []string
	ManagedBy   string
	Etag        string
}

type ListAccess string

const (
	ListAccessRead ListAccess = "read"
	ListAccessUse  ListAccess = "use"
)

type RoleBindingQuery = rolebinding.Query

type ListQuery struct {
	Search  string
	Filter  string
	OrderBy string
	Access  ListAccess
	Kind    string
	Sort    listing.Sort
	Page    listing.Page
}

type Input struct {
	Kind        string
	Slug        string
	Name        string
	Description string
	Data        Data
	Secrets     SecretInput
	Unchecked   []string
	Etag        string
	ManagedBy   *string
}

type RoleBinding struct {
	User       *RoleBindingUser
	Group      *RoleBindingGroup
	Connection string
	Role       string
	Subject    Subject
	CreatedAt  time.Time
	UID        string
	ManagedBy  string
}

type RoleBindingUser struct {
	ID        int64
	Username  string
	Kind      string
	FirstName string
	LastName  string
	LastLogin *time.Time
	IsActive  bool
}

type RoleBindingGroup struct {
	ID   int64
	Slug string
	Name string
}

type Subject = rolebinding.Subject

type RoleMutationInput struct {
	Subject Subject
	Role    string
	rolebinding.Options
}
