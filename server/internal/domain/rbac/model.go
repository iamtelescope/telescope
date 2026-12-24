package rbac

import (
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
)

type ListQuery struct {
	Search  string
	Filter  string
	OrderBy string
	Sort    listing.Sort
	Page    listing.Page
}

type SimpleUserQuery struct {
	ListQuery
	Kind string
}

type SubjectQuery struct {
	ListQuery
	Kind string
}

type SubjectSummary struct {
	Kind        string
	Name        string
	DisplayName string
}

type GroupListQuery struct {
	ListQuery
	Member *rolebinding.Subject
}

type UserListQuery struct {
	ListQuery
	ExcludeGroup string
}

type UserAccess struct {
	ID        int64
	UID       string
	Username  string
	FirstName string
	LastName  string
	LastLogin *time.Time
	Groups    []GroupRef
	IsActive  bool

	Provider      string
	ProviderLogin string

	Pending bool

	InviteExpiresAt *time.Time
	InviteExpired   bool

	Roles        []string
	RoleManagers map[string]string

	CreatedAt time.Time
	UpdatedAt time.Time

	ManagedBy string

	Etag string
}

type GroupRef struct {
	ID    int64
	Slug  string
	Name  string
	Roles []string
}

type Group struct {
	ID           int64
	UID          string
	Slug         string
	Name         string
	UserCount    int
	Roles        []string
	RoleManagers map[string]string
	ManagedBy    string
	Etag         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	OIDCManaged  bool
}

type GroupMember struct {
	ID            int64
	Username      string
	Kind          string
	JoinedAt      time.Time
	FirstName     string
	LastName      string
	IsActive      bool
	LastLogin     *time.Time
	UID           string
	Provider      string
	ProviderLogin string
}

type MemberSetInput struct {
	Members  []rolebinding.Subject
	Revision string
}

type MemberSetResult struct {
	Members  []GroupMember
	Added    []GroupMember
	Removed  []GroupMember
	Revision string
}

type SimpleUser struct {
	Username  string
	FirstName string
	LastName  string
}

type SimpleGroup struct {
	Slug string
	Name string
}

type CreateGroupInput struct {
	Slug      string
	Name      string
	ManagedBy *string
}

type UpdateGroupInput struct {
	Name      *string
	ManagedBy *string
	Etag      string
}

type Role struct {
	Slug         string
	Name         string
	Description  string
	Kind         string
	Builtin      bool
	Permissions  []string
	BindingCount int
	ManagedBy    string
	Etag         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Users        int
	Groups       int
}
