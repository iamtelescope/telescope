package store

import (
	"encoding/json"
	"time"
)

type Connection struct {
	ID          int64           `db:"id"`
	UID         string          `db:"uid"`
	Kind        string          `db:"kind"`
	Slug        string          `db:"slug"`
	Name        string          `db:"name"`
	Description string          `db:"description"`
	Data        json.RawMessage `db:"data"`
	Secrets     []byte          `db:"secrets"`
	CreatedAt   time.Time       `db:"created_at"`
	UpdatedAt   time.Time       `db:"updated_at"`
	ManagedBy   string          `db:"managed_by"`
	Etag        string          `db:"etag"`
}

type ConnectionSort string

const (
	ConnectionSortName        ConnectionSort = "name"
	ConnectionSortSlug        ConnectionSort = "slug"
	ConnectionSortKind        ConnectionSort = "kind"
	ConnectionSortDescription ConnectionSort = "description"
	ConnectionSortCreatedAt   ConnectionSort = "created_at"
	ConnectionSortUpdatedAt   ConnectionSort = "updated_at"
)

type ConnectionListParams struct {
	Visibility  Visibility
	Search      string
	Kind        string
	Where       string
	Sort        ConnectionSort
	OrderColumn string
	Desc        bool
	Window      Window
}

type CreateConnectionParams struct {
	Kind        string
	Slug        string
	Name        string
	Description string
	Data        json.RawMessage
	ManagedBy   string
}

type UpdateConnectionParams struct {
	ID          int64
	Kind        string
	Name        string
	Description string
	Data        json.RawMessage
	Secrets     []byte
	ManagedBy   string
}

type ConnectionRoleBinding struct {
	ID           int64  `db:"id"`
	UserID       *int64 `db:"user_id"`
	GroupID      *int64 `db:"group_id"`
	ConnectionID int64  `db:"connection_id"`
	Role         string `db:"role"`
}
