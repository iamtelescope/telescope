package sources

import (
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
)

type Source struct {
	ID                   int64
	UID                  string
	Kind                 string
	Type                 string
	Slug                 string
	Name                 string
	Description          string
	TimeColumn           string
	DateColumn           string
	UniqColumn           string
	SeverityColumn       string
	SeverityRules        *SeverityRules
	Columns              []Column
	DefaultChosenColumns []string
	SupportRawQuery      bool
	ExecuteQueryOnOpen   bool
	ConnectionID         *int64
	Data                 Data
	QueryMode            string
	Scope                []ScopeField
	Connection           *ConnectionRef
	CreatedAt            time.Time
	UpdatedAt            time.Time

	Permissions []string
	Warnings    []string
	ManagedBy   string
	Etag        string
}

type ConnectionRef struct {
	Slug string
	Name string
}

type ListAccess string

const (
	ListAccessRead ListAccess = "read"
	ListAccessUse  ListAccess = "use"
)

type RoleBindingQuery = rolebinding.Query

type ListQuery struct {
	Search  string
	Filter  string
	OrderBy string
	Access  ListAccess
	Type    string
	Sort    listing.Sort
	Page    listing.Page
}

type Input struct {
	Etag                 string
	ManagedBy            *string
	Kind                 string
	Type                 string
	Slug                 string
	Name                 string
	Description          string
	TimeColumn           string
	DateColumn           string
	SeverityColumn       *string
	SeverityRules        *SeverityRules
	DefaultChosenColumns []string
	ExecuteQueryOnOpen   *bool
	Columns              []Column
	ColumnDescriptions   map[string]string
	Connection           string
	Data                 Data
	Scope                []ScopeField
}

type RoleBinding struct {
	User      *RoleBindingUser
	Group     *RoleBindingGroup
	Source    string
	Role      string
	Subject   Subject
	CreatedAt time.Time
	UID       string
	ManagedBy string
}

type RoleBindingUser struct {
	ID        int64
	Username  string
	Kind      string
	FirstName string
	LastName  string
}

type RoleBindingGroup struct {
	ID   int64
	Slug string
	Name string
}

type Subject = rolebinding.Subject

type RoleMutationInput struct {
	Subject Subject
	Role    string
	rolebinding.Options
}
