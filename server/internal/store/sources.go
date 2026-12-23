package store

import (
	"encoding/json"
	"time"
)

type Source struct {
	ID                   int64           `db:"id"`
	UID                  string          `db:"uid"`
	Kind                 string          `db:"kind"`
	Type                 string          `db:"type"`
	Slug                 string          `db:"slug"`
	Name                 string          `db:"name"`
	Description          string          `db:"description"`
	TimeColumn           string          `db:"time_column"`
	DateColumn           string          `db:"date_column"`
	UniqColumn           string          `db:"uniq_column"`
	SeverityColumn       string          `db:"severity_column"`
	SeverityRules        json.RawMessage `db:"severity_rules"`
	Columns              json.RawMessage `db:"columns"`
	Transformers         json.RawMessage `db:"transformers"`
	Renderers            json.RawMessage `db:"renderers"`
	DefaultChosenColumns json.RawMessage `db:"default_chosen_columns"`
	SupportRawQuery      bool            `db:"support_raw_query"`
	ExecuteQueryOnOpen   bool            `db:"execute_query_on_open"`
	ContextColumns       json.RawMessage `db:"context_columns"`
	ConnectionID         *int64          `db:"conn_id"`
	Data                 json.RawMessage `db:"data"`
	QueryMode            string          `db:"query_mode"`
	ManagedBy            string          `db:"managed_by"`
	CreatedAt            time.Time       `db:"created_at"`
	UpdatedAt            time.Time       `db:"updated_at"`
	Etag                 string          `db:"etag"`
}

type SourceSort string

const (
	SourceSortName        SourceSort = "name"
	SourceSortSlug        SourceSort = "slug"
	SourceSortKind        SourceSort = "kind"
	SourceSortType        SourceSort = "type"
	SourceSortConnection  SourceSort = "connection"
	SourceSortDescription SourceSort = "description"
	SourceSortCreatedAt   SourceSort = "created_at"
	SourceSortUpdatedAt   SourceSort = "updated_at"
)

type SourceListParams struct {
	Visibility           Visibility
	ConnectionVisibility Visibility
	Search               string
	Type                 string
	Where                string
	Sort                 SourceSort
	OrderColumn          string
	Desc                 bool
	Window               Window
}

type SourceListRow struct {
	Source
	ConnectionSlug *string `db:"connection_slug"`
	ConnectionName *string `db:"connection_name"`
}

type CreateSourceParams struct {
	Kind                 string
	Type                 string
	Slug                 string
	Name                 string
	Description          string
	TimeColumn           string
	DateColumn           string
	UniqColumn           string
	SeverityColumn       string
	SeverityRules        json.RawMessage
	Columns              json.RawMessage
	Transformers         json.RawMessage
	Renderers            json.RawMessage
	DefaultChosenColumns json.RawMessage
	SupportRawQuery      bool
	ExecuteQueryOnOpen   bool
	ContextColumns       json.RawMessage
	ConnectionID         *int64
	Data                 json.RawMessage
	QueryMode            string
	ManagedBy            string
}

type UpdateSourceParams struct {
	ID                   int64
	Slug                 string
	Name                 string
	Description          string
	TimeColumn           string
	DateColumn           string
	SeverityColumn       string
	SeverityRules        json.RawMessage
	Columns              json.RawMessage
	DefaultChosenColumns json.RawMessage
	ExecuteQueryOnOpen   bool
	ContextColumns       json.RawMessage
	ConnectionID         *int64
	Data                 json.RawMessage
	ManagedBy            string
}

type SourceRoleBinding struct {
	ID       int64  `db:"id"`
	UserID   *int64 `db:"user_id"`
	GroupID  *int64 `db:"group_id"`
	SourceID int64  `db:"source_id"`
	Role     string `db:"role"`
}
