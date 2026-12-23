package store

import "time"

type Role struct {
	ID          int64     `db:"id"`
	Kind        string    `db:"kind"`
	Slug        string    `db:"slug"`
	Name        string    `db:"name"`
	Description string    `db:"description"`
	Permissions []string  `db:"permissions"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
	ManagedBy   string    `db:"managed_by"`
	Etag        string    `db:"etag"`
}

type CreateRoleParams struct {
	Kind        string
	Slug        string
	Name        string
	Description string
	Permissions []string
	ManagedBy   string
}

type UpdateRoleParams struct {
	ID          int64
	Name        string
	Description string
	Permissions []string
	ManagedBy   string
}

type RoleHolder struct {
	ObjectID   *int64  `db:"object_id"`
	ObjectSlug string  `db:"object_slug"`
	UserID     *int64  `db:"user_id"`
	UserKind   *string `db:"user_kind"`
	Username   *string `db:"username"`
	GroupID    *int64  `db:"group_id"`
	GroupSlug  *string `db:"group_slug"`
}
