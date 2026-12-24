package store

import "time"

type Group struct {
	ID        int64     `db:"id"`
	UID       string    `db:"uid"`
	Slug      string    `db:"slug"`
	Name      string    `db:"name"`
	ManagedBy string    `db:"managed_by"`
	Etag      string    `db:"etag"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

type GroupRef struct {
	ID    int64  `db:"id"`
	Slug  string `db:"slug"`
	Name  string `db:"name"`
	Roles []string
}

type UserWithGroups struct {
	User
	Groups       []GroupRef
	Roles        []string
	RoleManagers map[string]string
}

type GroupMember struct {
	ID            int64      `db:"id"`
	Username      string     `db:"username"`
	Kind          string     `db:"kind"`
	FirstName     string     `db:"first_name"`
	LastName      string     `db:"last_name"`
	IsActive      bool       `db:"is_active"`
	LastLoginAt   *time.Time `db:"last_login_at"`
	JoinedAt      time.Time  `db:"joined_at"`
	UID           string     `db:"uid"`
	Provider      string     `db:"provider"`
	ProviderLogin string     `db:"provider_login"`
}

type GroupWithDetails struct {
	Group
	UserCount    int
	Roles        []string
	RoleManagers map[string]string
}

type GroupMemberListParams struct {
	GroupID     int64
	Search      string
	Where       string
	Sort        UserSort
	OrderColumn string
	Desc        bool
	Window      Window
}

type GroupSummary struct {
	ID        int64     `db:"id"`
	UID       string    `db:"uid"`
	Slug      string    `db:"slug"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	ManagedBy string    `db:"managed_by"`
	Etag      string    `db:"etag"`
	UserCount int       `db:"user_count"`
}

type GroupSort string

const (
	GroupSortName      GroupSort = "name"
	GroupSortSlug      GroupSort = "slug"
	GroupSortUserCount GroupSort = "user_count"
	GroupSortCreatedAt GroupSort = "created_at"
	GroupSortUpdatedAt GroupSort = "updated_at"
)

type GroupListParams struct {
	Search      string
	MemberKind  string
	MemberName  string
	Where       string
	Sort        GroupSort
	OrderColumn string
	Desc        bool
	Window      Window
}
