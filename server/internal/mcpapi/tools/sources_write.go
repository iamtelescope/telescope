package tools

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var sourceWriteErrors = append([]mcpapi.ErrorRule{
	{Match: mcpapi.Is(sourcesdomain.ErrUnsupportedKind), Message: "The kind must be " + kindsText + "."},
}, sourceErrors...)

var sourceFieldNames = map[string]string{"data": "config", "default_chosen_columns": "default_columns"}

type sourceConfigIn struct {
	Database               *string `json:"database,omitempty" jsonschema:"clickhouse and starrocks: the database"`
	Table                  *string `json:"table,omitempty" jsonschema:"clickhouse and starrocks: the table"`
	Catalog                *string `json:"catalog,omitempty" jsonschema:"starrocks: the catalog"`
	Settings               *string `json:"settings,omitempty" jsonschema:"clickhouse and starrocks: query settings, as name=value pairs"`
	OrderBy                *string `json:"order_by,omitempty" jsonschema:"clickhouse and starrocks: the ORDER BY expression of the queries that read the rows, for a table whose sorting key is not the time column alone. It must give the rows from the newest to the oldest; this is not checked. Empty for the default, the time column, newest first"`
	GraphWindowSeconds     *int    `json:"graph_window_seconds,omitempty" jsonschema:"clickhouse and starrocks: the longest time range the graph of the explorer reads in one query; 0 for the default, one hour"`
	GraphParallelQueries   *int    `json:"graph_parallel_queries,omitempty" jsonschema:"clickhouse and starrocks: how many queries of one graph run at the same time, 1 to 16; 0 for the default, 2"`
	Namespace              *string `json:"namespace,omitempty" jsonschema:"kubernetes: a FlyQL filter over namespaces"`
	NamespaceLabelSelector *string `json:"namespace_label_selector,omitempty" jsonschema:"kubernetes: a label selector for namespaces"`
	NamespaceFieldSelector *string `json:"namespace_field_selector,omitempty" jsonschema:"kubernetes: a field selector for namespaces"`
	PodLabelSelector       *string `json:"pod_label_selector,omitempty" jsonschema:"kubernetes: a label selector for pods"`
	PodFieldSelector       *string `json:"pod_field_selector,omitempty" jsonschema:"kubernetes: a field selector for pods"`
	RowFilter              *string `json:"row_filter,omitempty" jsonschema:"a condition that every row of the source must match, added to each query. clickhouse and starrocks: a SQL condition, put into the WHERE as it is and checked against the table when the source is saved. docker and kubernetes: FlyQL. Empty for none"`
	MaxStreams             *int    `json:"max_streams,omitempty" jsonschema:"kubernetes: how many log streams one query may open"`
}

var sourceConfigFieldsByKind = map[string][]string{
	"clickhouse": {"database", "table", "settings", "order_by", "row_filter", "graph_window_seconds", "graph_parallel_queries"},
	"starrocks":  {"catalog", "database", "table", "settings", "order_by", "row_filter", "graph_window_seconds", "graph_parallel_queries"},
	"docker":     {"row_filter"},
	"kubernetes": {
		"namespace", "namespace_label_selector", "namespace_field_selector", "pod_label_selector", "pod_field_selector", "max_streams", "row_filter",
	},
}

func (c sourceConfigIn) given() []string {
	set := map[string]bool{
		"database": c.Database != nil, "table": c.Table != nil, "catalog": c.Catalog != nil, "settings": c.Settings != nil,
		"namespace": c.Namespace != nil, "namespace_label_selector": c.NamespaceLabelSelector != nil,
		"namespace_field_selector": c.NamespaceFieldSelector != nil, "pod_label_selector": c.PodLabelSelector != nil,
		"pod_field_selector": c.PodFieldSelector != nil, "max_streams": c.MaxStreams != nil,
		"row_filter": c.RowFilter != nil, "order_by": c.OrderBy != nil, "graph_window_seconds": c.GraphWindowSeconds != nil, "graph_parallel_queries": c.GraphParallelQueries != nil,
	}
	var out []string
	for name, on := range set {
		if on {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (c sourceConfigIn) data(kind string) (sourcesdomain.Data, []string, error) {
	allowed, ok := sourceConfigFieldsByKind[kind]
	if !ok {
		return nil, nil, mcpapi.Refuse("The kind must be %s.", kindsText)
	}
	given := c.given()
	for _, name := range given {
		if !slices.Contains(allowed, name) {
			return nil, nil, mcpapi.Refuse("The setting %s is not for a %s source. Its settings are: %s.", name, kind, strings.Join(allowed, ", "))
		}
	}
	text := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	number := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	switch kind {
	case "clickhouse":
		return &sourcesdomain.ClickhouseData{
			Database: text(c.Database), Table: text(c.Table), Settings: text(c.Settings), OrderBy: text(c.OrderBy), RowFilter: text(c.RowFilter),
			GraphWindowSeconds: number(c.GraphWindowSeconds), GraphParallelQueries: number(c.GraphParallelQueries),
		}, given, nil
	case "starrocks":
		return &sourcesdomain.StarrocksData{
			Catalog: text(c.Catalog), Database: text(c.Database), Table: text(c.Table), Settings: text(c.Settings), OrderBy: text(c.OrderBy), RowFilter: text(c.RowFilter),
			GraphWindowSeconds: number(c.GraphWindowSeconds), GraphParallelQueries: number(c.GraphParallelQueries),
		}, given, nil
	case "docker":
		return &sourcesdomain.DockerData{RowFilter: text(c.RowFilter)}, given, nil
	}
	out := &sourcesdomain.KubernetesData{
		Namespace: text(c.Namespace), NamespaceLabelSelector: text(c.NamespaceLabelSelector),
		NamespaceFieldSelector: text(c.NamespaceFieldSelector), PodLabelSelector: text(c.PodLabelSelector),
		PodFieldSelector: text(c.PodFieldSelector), MaxStreams: number(c.MaxStreams), RowFilter: text(c.RowFilter),
	}
	return out, given, nil
}

func columnsIn(in []columnOut) []sourcesdomain.Column {
	if in == nil {
		return nil
	}
	out := make([]sourcesdomain.Column, 0, len(in))
	for _, c := range in {
		out = append(out, sourcesdomain.Column{
			Name: c.Name, DisplayName: c.DisplayName, Type: c.Type, Description: c.Description, Values: c.Values,
			JSONString: c.JSONString, GroupBy: c.GroupBy, Facet: c.Facet, Autocomplete: c.Autocomplete, Suggest: c.Suggest,
		})
	}
	return out
}

type createSourceIn struct {
	Kind           string                       `json:"kind" jsonschema:"clickhouse, starrocks, docker or kubernetes; the same as the kind of the connection"`
	Type           string                       `json:"type,omitempty" jsonschema:"logs (default), or generic: a clickhouse or starrocks table that only holds values for the scope of other sources; it needs no time column"`
	Connection     string                       `json:"connection" jsonschema:"the slug of the connection the source reads through"`
	Name           string                       `json:"name" jsonschema:"the name people see"`
	Slug           string                       `json:"slug,omitempty" jsonschema:"the identifier; made from the name when it is not given"`
	Description    string                       `json:"description,omitempty"`
	Config         sourceConfigIn               `json:"config,omitempty" jsonschema:"the settings of the kind: where the logs are"`
	Columns        []columnOut                  `json:"columns,omitempty" jsonschema:"clickhouse and starrocks: the columns of the table, as get_connection_table returns them. docker and kubernetes have fixed columns: leave it out."`
	TimeColumn     string                       `json:"time_column,omitempty" jsonschema:"clickhouse and starrocks: the column that holds the time of a log line"`
	DateColumn     string                       `json:"date_column,omitempty" jsonschema:"clickhouse and starrocks: a date column to narrow queries with, if the table has one"`
	SeverityColumn string                       `json:"severity_column,omitempty" jsonschema:"the column that holds the severity, if there is one"`
	DefaultColumns []string                     `json:"default_columns,omitempty" jsonschema:"the columns a query shows when it names none"`
	Scope          []scopeFieldIO               `json:"scope,omitempty" jsonschema:"clickhouse and starrocks: the columns that choose what part of the table is read"`
	SeverityRules  *sourcesdomain.SeverityRules `json:"severity_rules,omitempty" jsonschema:"docker and kubernetes: how to find the severity in a log line"`
	managerIn
}

type updateSourceIn struct {
	Slug               string                       `json:"slug" jsonschema:"the slug of the source to change"`
	Name               *string                      `json:"name,omitempty"`
	Description        *string                      `json:"description,omitempty"`
	Connection         *string                      `json:"connection,omitempty" jsonschema:"the slug of another connection of the same kind"`
	Config             *sourceConfigIn              `json:"config,omitempty" jsonschema:"only the settings to change; the others stay"`
	Columns            []columnOut                  `json:"columns,omitempty" jsonschema:"the whole new list of columns; it replaces the stored one"`
	ColumnDescriptions map[string]string            `json:"column_descriptions,omitempty" jsonschema:"descriptions to set, by column name; the other columns stay as they are"`
	TimeColumn         *string                      `json:"time_column,omitempty"`
	DateColumn         *string                      `json:"date_column,omitempty"`
	SeverityColumn     *string                      `json:"severity_column,omitempty"`
	DefaultColumns     []string                     `json:"default_columns,omitempty" jsonschema:"the whole new list"`
	Scope              []scopeFieldIO               `json:"scope,omitempty" jsonschema:"clickhouse and starrocks: the whole new list of scope fields; an empty list removes them"`
	SeverityRules      *sourcesdomain.SeverityRules `json:"severity_rules,omitempty" jsonschema:"the whole new set of rules"`
	managerChangeIn
}

type sourceSlugIn struct {
	Slug string `json:"slug" jsonschema:"the slug of the source"`
}

func (d Deps) sourceWriteTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "create_source",
			Title: "Create a source",
			Description: "Creates a log source on a connection. For ClickHouse and StarRocks give the database, the table, " +
				"the columns (get_connection_table returns them), the time column and the default columns. For Docker and " +
				"Kubernetes the columns are fixed. The answer is the new source. You also need the permission use on the " +
				"connection: without it the call is refused with \"connection not found or you have no permission to read it\", " +
				"the same as for a slug that does not exist. Take the slug from list_connections; when the connection is not " +
				"in that list, ask the user to grant you a role on it.",
			Needs:   needs(rbac.RoleKindGlobal, rbac.PermGlobalCreateSource),
			Visible: holds(rbac.RoleKindGlobal, rbac.PermGlobalCreateSource),
			Errors:  sourceWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in createSourceIn) (string, error) {
			data, _, err := in.Config.data(in.Kind)
			if err != nil {
				return "", err
			}
			severity := in.SeverityColumn
			s, fieldErrs, err := d.Sources.Create(ctx, caller, sourcesdomain.Input{
				Kind: in.Kind, Type: in.Type, Scope: scopeIn(in.Scope), Slug: in.Slug, Name: in.Name, Description: in.Description, Connection: in.Connection,
				TimeColumn: in.TimeColumn, DateColumn: in.DateColumn, SeverityColumn: &severity, SeverityRules: in.SeverityRules,
				DefaultChosenColumns: in.DefaultColumns, Columns: columnsIn(in.Columns), Data: data, ManagedBy: in.Manager,
			})
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, sourceFieldNames)
			}
			return asJSON(sourceDetail(s))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "update_source",
			Title: "Change a source",
			Description: "Changes a source; what is not given stays. Use column_descriptions to describe columns without " +
				"sending the whole list. The kind and the type cannot change. The answer is the source after the change.",
			Idempotent: true,
			Needs:      needs(rbac.RoleKindSource, rbac.PermSourceEdit),
			Visible:    holds(rbac.RoleKindSource, rbac.PermSourceEdit),
			Errors:     sourceWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in updateSourceIn) (string, error) {
			current, err := d.Sources.Get(ctx, caller, in.Slug)
			if err != nil {
				return "", err
			}
			change := sourcesdomain.Input{ManagedBy: in.Manager}
			var paths []string
			set := func(path string, on bool) {
				if on {
					paths = append(paths, path)
				}
			}
			if in.Name != nil {
				change.Name = *in.Name
			}
			if in.Description != nil {
				change.Description = *in.Description
			}
			if in.Connection != nil {
				change.Connection = *in.Connection
			}
			if in.TimeColumn != nil {
				change.TimeColumn = *in.TimeColumn
			}
			if in.DateColumn != nil {
				change.DateColumn = *in.DateColumn
			}
			change.SeverityColumn, change.SeverityRules = in.SeverityColumn, in.SeverityRules
			change.Columns, change.ColumnDescriptions = columnsIn(in.Columns), in.ColumnDescriptions
			change.DefaultChosenColumns, change.Scope = in.DefaultColumns, scopeIn(in.Scope)
			set("name", in.Name != nil)
			set("description", in.Description != nil)
			set("connection", in.Connection != nil)
			set("time_column", in.TimeColumn != nil)
			set("date_column", in.DateColumn != nil)
			set("severity_column", in.SeverityColumn != nil)
			set("severity_rules", in.SeverityRules != nil)
			set("columns", in.Columns != nil)
			set("column_descriptions", in.ColumnDescriptions != nil)
			set("default_chosen_columns", in.DefaultColumns != nil)
			set("scope", in.Scope != nil)
			if in.Config != nil {
				data, given, err := in.Config.data(current.Kind)
				if err != nil {
					return "", err
				}
				if len(given) > 0 {
					change.Data = data
				}
				for _, name := range given {
					paths = append(paths, "data."+name)
				}
			}
			if len(paths) == 0 && in.Manager == nil {
				return "", mcpapi.Refuse(nothingToChange)
			}
			s, fieldErrs, err := d.Sources.Update(ctx, caller, in.Slug, change, patch.Of(paths...))
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, sourceFieldNames)
			}
			return asJSON(sourceDetail(s))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "delete_source",
			Title:       "Delete a source",
			Description: "Deletes a source with its saved views, role bindings and guardrails. It cannot be undone. The logs themselves stay where they are.",
			Destructive: true,
			Needs:       needs(rbac.RoleKindSource, rbac.PermSourceDelete),
			Visible:     holds(rbac.RoleKindSource, rbac.PermSourceDelete),
			Errors:      sourceWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in managedSourceSlugIn) (string, error) {
			if err := d.Sources.Delete(ctx, caller, in.Slug, ""); err != nil {
				return "", err
			}
			return asJSON(deletedOut{Deleted: in.Slug})
		}),
	}
}

type managedSourceSlugIn struct {
	sourceSlugIn
	mcpapi.ManagerArg
}
