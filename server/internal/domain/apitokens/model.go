package apitokens

import "time"

const (
	ModeFull   = "full"
	ModeScoped = "scoped"
)

type Token struct {
	ID         int64
	UID        string
	UserID     int64
	Slug       string
	Name       string
	Prefix     string
	Mode       string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
	Scopes     []Scope
	Secret     string
}

type ObjectRef struct {
	Slug string
	Name string
}

type Scope struct {
	Kind        string
	Object      *ObjectRef
	Permissions []string
}

type ScopeInput struct {
	Kind        string
	Object      string
	Permissions []string
}

type CreateInput struct {
	Slug      string
	Name      string
	Mode      string
	ExpiresAt *time.Time
	Scopes    []ScopeInput
}
