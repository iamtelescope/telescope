package sources

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

type sourceAudit struct {
	Kind                 string         `json:"kind"`
	Type                 string         `json:"type"`
	Name                 string         `json:"name"`
	Description          string         `json:"description"`
	Connection           string         `json:"connection"`
	TimeColumn           string         `json:"time_column"`
	DateColumn           string         `json:"date_column"`
	UniqColumn           string         `json:"uniq_column"`
	SeverityColumn       string         `json:"severity_column"`
	SeverityRules        *SeverityRules `json:"severity_rules"`
	Columns              []columnAudit  `json:"columns" audit:"key=name"`
	DefaultChosenColumns []string       `json:"default_chosen_columns"`
	SupportRawQuery      bool           `json:"support_raw_query"`
	ExecuteQueryOnOpen   bool           `json:"execute_query_on_open"`
	QueryMode            string         `json:"query_mode"`
	Data                 Data           `json:"data"`
	Scope                []ScopeField   `json:"scope" audit:"key=column"`
	Manager              *string        `json:"manager,omitempty"`
}

type columnAudit struct {
	Name         string   `json:"name"`
	DisplayName  string   `json:"display_name"`
	Type         string   `json:"type"`
	Autocomplete bool     `json:"autocomplete"`
	Suggest      bool     `json:"suggest"`
	JSONString   bool     `json:"json_string"`
	GroupBy      bool     `json:"group_by"`
	Facet        bool     `json:"facet"`
	Values       []string `json:"values"`
	Description  string   `json:"description,omitempty"`
}

func projectColumns(cols []Column) []columnAudit {
	out := make([]columnAudit, len(cols))
	for i, c := range cols {
		out[i] = columnAudit{
			Name: c.Name, DisplayName: c.DisplayName, Type: c.Type, Autocomplete: c.Autocomplete,
			Suggest: c.Suggest, JSONString: c.JSONString, GroupBy: c.GroupBy, Facet: c.Facet, Values: c.Values,
			Description: c.Description,
		}
	}
	return out
}

type connectionGetter interface {
	GetConnection(ctx context.Context, id int64) (store.Connection, error)
}

func projectSource(ctx context.Context, tx connectionGetter, row store.Source) (sourceAudit, error) {
	src, err := sourceFromStore(row, nil)
	if err != nil {
		return sourceAudit{}, err
	}
	conn := ""
	if row.ConnectionID != nil {
		c, err := tx.GetConnection(ctx, *row.ConnectionID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return sourceAudit{}, err
		}
		conn = c.Slug
	}
	return sourceAudit{
		Kind:                 src.Kind,
		Type:                 src.Type,
		Name:                 src.Name,
		Description:          src.Description,
		Connection:           conn,
		TimeColumn:           src.TimeColumn,
		DateColumn:           src.DateColumn,
		UniqColumn:           src.UniqColumn,
		SeverityColumn:       src.SeverityColumn,
		SeverityRules:        src.SeverityRules,
		Columns:              projectColumns(src.Columns),
		DefaultChosenColumns: src.DefaultChosenColumns,
		SupportRawQuery:      src.SupportRawQuery,
		ExecuteQueryOnOpen:   src.ExecuteQueryOnOpen,
		QueryMode:            src.QueryMode,
		Data:                 src.Data,
		Scope:                src.Scope,
		Manager:              managed.Audit(src.ManagedBy),
	}, nil
}

func sourceTarget(row store.Source) audit.Target {
	return audit.TargetOf(audit.TargetSource, row.ID, row.Slug)
}
