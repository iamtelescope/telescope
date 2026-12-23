package savedviews

import "encoding/json"

type savedViewResponse struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	User        *userRef `json:"user"`
	Scope       string   `json:"scope"`
	Shared      bool     `json:"shared"`
	Data        viewData `json:"data"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	UpdatedBy   *userRef `json:"updated_by"`
	Version     int      `json:"version"`
	Permissions []string `json:"permissions"`
	Kind        string   `json:"kind"`
	Manager     string   `json:"manager,omitempty"`
}

type userRef struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type saveViewRequest struct {
	Scope       string   `json:"scope"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Shared      bool     `json:"shared"`
	Data        viewData `json:"data"`
}

type viewData struct {
	Columns        *string           `json:"columns,omitempty"`
	Query          string            `json:"query,omitempty"`
	RawQuery       string            `json:"raw_query,omitempty"`
	From           json.RawMessage   `json:"from,omitempty"`
	To             json.RawMessage   `json:"to,omitempty"`
	TimeZone       string            `json:"timeZone,omitempty"`
	Limit          int               `json:"limit,omitempty"`
	GraphGroupBy   *string           `json:"graph_group_by,omitempty"`
	ShowGraph      *bool             `json:"show_graph,omitempty"`
	ContextColumns map[string]string `json:"context_columns,omitempty"`
}
