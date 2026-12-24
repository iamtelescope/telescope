package store

import "time"

const (
	UserKindUser           = "user"
	UserKindServiceAccount = "service_account"
)

type User struct {
	ID       int64  `db:"id"`
	UID      string `db:"uid"`
	Username string `db:"username"`
	Kind     string `db:"kind"`

	FirstName string `db:"first_name"`
	LastName  string `db:"last_name"`

	Provider       *string    `db:"provider"`
	ProviderUserID *string    `db:"provider_user_id"`
	ProviderLogin  string     `db:"provider_login"`
	PasswordHash   *string    `db:"password_hash"`
	IsActive       bool       `db:"is_active"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	LastLoginAt    *time.Time `db:"last_login_at"`
	AvatarURL      string     `db:"avatar_url"`

	InviteCodeHash  *string    `db:"invite_code_hash"`
	InviteExpiresAt *time.Time `db:"invite_expires_at"`

	ManagedBy string `db:"managed_by"`

	Etag string `db:"etag"`
}

func (u User) ProviderName() string {
	if u.Provider == nil {
		return ""
	}
	return *u.Provider
}

type CreateUserParams struct {
	Username       string
	FirstName      string
	LastName       string
	Provider       string
	ProviderUserID *string
	ProviderLogin  string
	PasswordHash   *string
	IsActive       bool
	AvatarURL      string

	InviteCodeHash  *string
	InviteExpiresAt *time.Time

	ManagedBy string
}

type UserSort string

const (
	UserSortUsername  UserSort = "username"
	UserSortFirstName UserSort = "first_name"
	UserSortLastName  UserSort = "last_name"
	UserSortIsActive  UserSort = "is_active"
	UserSortLastLogin UserSort = "last_login"
	UserSortJoinedAt  UserSort = "joined_at"
)

type UserRef struct {
	ID       int64
	Kind     string
	Provider string
}

type UserListParams struct {
	Kind             string
	Search           string
	SearchGroupNames bool
	ExcludeGroupID   int64
	Where            string
	OrderColumn      string
	Sort             UserSort
	Desc             bool
	Window           Window
}
