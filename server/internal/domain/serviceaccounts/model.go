package serviceaccounts

import (
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
)

type ServiceAccount struct {
	ID              int64
	UID             string
	Slug            string
	Description     string
	IsActive        bool
	CreatedAt       time.Time
	CreatedBy       string
	TokenCount      int
	TokenLastUsedAt *time.Time
	OwnerUsers      int
	OwnerGroups     int
	OwnerAccounts   int
	HasActiveOwner  *bool
	ManagedBy       string
	Permissions     []string
	Etag            string
}

type ListQuery struct {
	Mine    bool
	Search  string
	Filter  string
	OrderBy string
	Sort    listing.Sort
	Page    listing.Page
}

type CreateInput struct {
	Slug        string
	Description string
	ManagedBy   *string
}

type UpdateInput struct {
	Etag        string
	Description *string
	IsActive    *bool
	ManagedBy   *string
}

type RoleBindingQuery = rolebinding.Query

type RoleBinding struct {
	Role      string
	UserID    *int64
	Username  string
	FirstName string
	LastName  string
	IsActive  bool
	GroupID   *int64
	GroupSlug string
	GroupName string
	Subject   Subject
	CreatedAt time.Time
	UID       string
	ManagedBy string
}

type Subject = rolebinding.Subject

type RoleMutationInput struct {
	Subject Subject
	Role    string
	rolebinding.Options
}

type GrantQuery struct {
	Search string
	Sort   listing.Sort
	Page   listing.Page
}

type Grant struct {
	Kind      string
	Slug      string
	Name      string
	Role      string
	ManagedBy string
}

type OrphanQuery struct {
	Username  string
	GroupSlug string
}

type AccountChange struct {
	Disable bool
	Owners  []Subject
}

type Orphans struct {
	Names  []string
	Hidden int
}
