package savedviews

import (
	"time"
)

type SavedView struct {
	ID          int64
	UID         string
	Slug        string
	Name        string
	Description string
	SourceID    int64
	Owner       *UserRef
	Scope       string
	Shared      bool
	Data        Data
	CreatedAt   time.Time
	UpdatedAt   time.Time
	UpdatedBy   *UserRef
	Version     int
	ManagedBy   string

	Permissions []string
	Kind        string
	Etag        string
}

type Data struct {
	Columns        *string
	Query          string
	RawQuery       string
	From           TimePoint
	To             TimePoint
	TimeZone       string
	Limit          int
	GraphGroupBy   *string
	ShowGraph      *bool
	ContextColumns map[string]string
}

type TimePoint struct {
	Relative string
	Absolute *time.Time
}

func At(t time.Time) TimePoint {
	t = t.UTC()
	return TimePoint{Absolute: &t}
}

type UserRef struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string
}

type CreateInput struct {
	Etag        string
	Slug        string
	Scope       string
	Name        string
	Description string
	Shared      bool
	Data        Data
	ManagedBy   *string
}

type UpdateInput = CreateInput
