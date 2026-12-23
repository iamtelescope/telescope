package sources

import (
	"encoding/json"

	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type sourceResponse struct {
	Type                 string                       `json:"type"`
	Scope                []sourcesdomain.ScopeField   `json:"scope"`
	Kind                 string                       `json:"kind"`
	Slug                 string                       `json:"slug"`
	Name                 string                       `json:"name"`
	Description          string                       `json:"description"`
	TimeColumn           string                       `json:"time_column"`
	DateColumn           string                       `json:"date_column"`
	UniqColumn           string                       `json:"uniq_column"`
	SeverityColumn       string                       `json:"severity_column"`
	SeverityRules        *sourcesdomain.SeverityRules `json:"severity_rules"`
	Columns              map[string]columnJSON        `json:"columns"`
	DefaultChosenColumns []string                     `json:"default_chosen_columns"`
	SupportRawQuery      bool                         `json:"support_raw_query"`
	ExecuteQueryOnOpen   bool                         `json:"execute_query_on_open"`
	Data                 sourcesdomain.Data           `json:"data"`
	QueryMode            string                       `json:"query_mode"`
	Connection           *connectionRefResponse       `json:"connection"`
	Permissions          []string                     `json:"permissions"`
	Manager              string                       `json:"manager,omitempty"`
}

type columnJSON struct {
	DisplayName  string          `json:"display_name"`
	Type         string          `json:"type"`
	Values       json.RawMessage `json:"values"`
	Autocomplete bool            `json:"autocomplete"`
	Suggest      bool            `json:"suggest"`
	JSONString   bool            `json:"jsonstring"`
	GroupBy      bool            `json:"group_by"`
	Facet        bool            `json:"facet"`
	Description  string          `json:"description"`
}

type connectionRefResponse struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type newSlugResponse struct {
	Slug string `json:"slug"`
}

type updatedResponse struct {
	Slug     string   `json:"slug"`
	Warnings []string `json:"warnings,omitempty"`
}

type sourceRequest struct {
	Type                 string                     `json:"type"`
	Scope                []sourcesdomain.ScopeField `json:"scope"`
	Kind                 string                     `json:"kind"`
	Slug                 string                     `json:"slug"`
	Name                 string                     `json:"name"`
	Description          string                     `json:"description"`
	TimeColumn           string                     `json:"time_column"`
	DateColumn           string                     `json:"date_column"`
	SeverityColumn       *string                    `json:"severity_column"`
	SeverityRules        json.RawMessage            `json:"severity_rules"`
	DefaultChosenColumns json.RawMessage            `json:"default_chosen_columns"`
	ExecuteQueryOnOpen   *bool                      `json:"execute_query_on_open"`
	Columns              json.RawMessage            `json:"columns"`
	Connection           string                     `json:"connection"`
	Data                 json.RawMessage            `json:"data"`
}

type roleBindingResponse struct {
	User    *roleBindingUser  `json:"user"`
	Group   *roleBindingGroup `json:"group"`
	Source  string            `json:"source"`
	Role    string            `json:"role"`
	Manager string            `json:"manager,omitempty"`
}

type roleBindingUser struct {
	Username  string `json:"username"`
	Kind      string `json:"kind"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type roleBindingGroup struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type roleMutationRequest struct {
	Subject subject `json:"subject"`
	Role    string  `json:"role"`
}

type subject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}
