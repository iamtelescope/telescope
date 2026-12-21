package store

import "time"

const (
	APITokenModeFull   = "full"
	APITokenModeScoped = "scoped"
)

const (
	APITokenOriginKey   = "key"
	APITokenOriginOAuth = "oauth"
)

const (
	ScopeKindGlobal         = "global"
	ScopeKindSource         = "source"
	ScopeKindConnection     = "connection"
	ScopeKindServiceAccount = "service_account"
)

type APIToken struct {
	ID         int64      `db:"id"`
	UID        string     `db:"uid"`
	UserID     int64      `db:"user_id"`
	Token      string     `db:"token"`
	CreatedAt  time.Time  `db:"created_at"`
	Slug       string     `db:"slug"`
	Name       string     `db:"name"`
	Prefix     string     `db:"prefix"`
	Mode       string     `db:"mode"`
	ExpiresAt  *time.Time `db:"expires_at"`
	LastUsedAt *time.Time `db:"last_used_at"`

	Origin           string     `db:"origin"`
	ClientID         *string    `db:"client_id"`
	Resource         *string    `db:"resource"`
	AccessExpiresAt  *time.Time `db:"access_expires_at"`
	RefreshExpiresAt *time.Time `db:"refresh_expires_at"`
	RefreshedAt      *time.Time `db:"refreshed_at"`
	GrantSet         *string    `db:"grant_set"`
	MaxExpiresAt     *time.Time `db:"max_expires_at"`
}

type APITokenScope struct {
	Kind               string   `db:"kind" json:"kind"`
	SourceID           *int64   `db:"source_id" json:"source_id"`
	ConnectionID       *int64   `db:"connection_id" json:"connection_id"`
	ServiceAccountID   *int64   `db:"service_account_id" json:"service_account_id"`
	Permissions        []string `db:"permissions" json:"permissions"`
	SourceSlug         *string  `db:"source_slug" json:"-"`
	SourceName         *string  `db:"source_name" json:"-"`
	ConnectionSlug     *string  `db:"connection_slug" json:"-"`
	ConnectionName     *string  `db:"connection_name" json:"-"`
	ServiceAccountName *string  `db:"service_account_name" json:"-"`
}

type CreateAPITokenParams struct {
	UserID    int64
	Slug      string
	Name      string
	TokenHash string
	Prefix    string
	Mode      string
	ExpiresAt *time.Time
	Scopes    []APITokenScope
}

type APITokenAuth struct {
	Token  APIToken
	User   User
	Scopes []APITokenScope
}

type APITokenSort string

const (
	APITokenSortName    APITokenSort = "name"
	APITokenSortSlug    APITokenSort = "slug"
	APITokenSortCreated APITokenSort = "created"
)

type APITokenListParams struct {
	UserID      int64
	Origin      string
	Search      string
	Where       string
	Sort        APITokenSort
	OrderColumn string
	Desc        bool
	Window      Window
}
