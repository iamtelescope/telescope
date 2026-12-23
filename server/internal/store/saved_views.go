package store

import (
	"encoding/json"
	"time"
)

type SavedView struct {
	ID          int64           `db:"id"`
	UID         string          `db:"uid"`
	Slug        string          `db:"slug"`
	Name        string          `db:"name"`
	Description string          `db:"description"`
	SourceID    int64           `db:"source_id"`
	UserID      *int64          `db:"user_id"`
	Scope       string          `db:"scope"`
	Shared      bool            `db:"shared"`
	Data        json.RawMessage `db:"data"`
	CreatedAt   time.Time       `db:"created_at"`
	UpdatedAt   time.Time       `db:"updated_at"`
	UpdatedByID *int64          `db:"updated_by_id"`
	Version     int             `db:"version"`
	ManagedBy   string          `db:"managed_by"`
	Etag        string          `db:"etag"`
}

type SavedViewListParams struct {
	SourceID    int64
	UserID      int64
	Search      string
	Where       string
	OrderColumn string
	Desc        bool
	Window      Window
}

type CreateSavedViewParams struct {
	Slug        string
	Name        string
	Description string
	SourceID    int64
	UserID      *int64
	Scope       string
	Shared      bool
	Data        json.RawMessage
	UpdatedByID *int64
	ManagedBy   string
}

type UpdateSavedViewParams struct {
	ID          int64
	Name        string
	Description string
	Scope       string
	Shared      bool
	Data        json.RawMessage
	UpdatedByID *int64
	ManagedBy   string
}
