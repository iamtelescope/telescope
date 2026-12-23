package tools

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var sourceErrors = []mcpapi.ErrorRule{
	{Match: mcpapi.Is(sourcesdomain.ErrNotFound), Message: "There is no source with this slug, or this connection may not see it. Use list_sources to see the sources in reach."},
	{Match: mcpapi.Is(sourcesdomain.ErrInsufficientPermissions), Message: "This connection has no permission to do that on this source. Use get_source to see its permissions."},
	{Match: mcpapi.Is(sourcesdomain.ErrSlugTaken), Message: "A source with this slug already exists."},
	{Match: mcpapi.Is(sourcesdomain.ErrUsedByScope), Message: "Another source takes its scope values from this source, so it cannot be deleted."},
}

type columnOut struct {
	Name         string   `json:"name" jsonschema:"the name of the column in the table"`
	Type         string   `json:"type" jsonschema:"the type, as the database names it"`
	DisplayName  string   `json:"display_name,omitempty" jsonschema:"a name to show in place of the column name"`
	Description  string   `json:"description,omitempty" jsonschema:"what the column holds"`
	Values       []string `json:"values,omitempty" jsonschema:"the values the column can have, when they are few and known"`
	JSONString   bool     `json:"json_string,omitempty" jsonschema:"the column is a string that holds JSON"`
	GroupBy      bool     `json:"group_by,omitempty" jsonschema:"count_logs may group by this column, and the graph of the explorer too"`
	Facet        bool     `json:"facet,omitempty" jsonschema:"the explorer shows the most frequent values of this column in its facets panel. Not allowed on the time column, nor on a column that holds JSON, an array or a struct. Of a Map column each key is a facet."`
	Autocomplete bool     `json:"autocomplete,omitempty" jsonschema:"the query editor offers values of this column"`
	Suggest      bool     `json:"suggest,omitempty" jsonschema:"the query editor offers this column"`
}

type contextColumnOut struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type scopeFieldIO struct {
	Column       string   `json:"column" jsonschema:"the column of this source to choose by"`
	Required     bool     `json:"required,omitempty" jsonschema:"refuse a read without a value for the column"`
	Values       string   `json:"values" jsonschema:"where the values to choose from are. any: none are offered. list: only those in list, unless allow_other is set. source: a column of another source"`
	List         []string `json:"list,omitempty" jsonschema:"values list: the values"`
	Source       string   `json:"source,omitempty" jsonschema:"values source: the slug of a source of the type generic; you need read and use on it"`
	SourceColumn string   `json:"source_column,omitempty" jsonschema:"values source: the column of that source"`
	SourceFilter string   `json:"source_filter,omitempty" jsonschema:"values source: a FlyQL filter over that source"`
	SourceCase   string   `json:"source_case,omitempty" jsonschema:"values source: lower or upper changes the case of the offered values, for logs that write the same names in another case; the column of the logs is compared as it is"`
	DependsOn    string   `json:"depends_on,omitempty" jsonschema:"the column of a field above with the same source: its choice narrows the values"`
	AllowOther   bool     `json:"allow_other,omitempty" jsonschema:"values list: a read takes values that are not in the list. values source: the explorer lets people type a value; a read takes any value with or without it"`
}

func scopeIn(in []scopeFieldIO) []sourcesdomain.ScopeField {
	if in == nil {
		return nil
	}
	out := make([]sourcesdomain.ScopeField, 0, len(in))
	for _, f := range in {
		out = append(out, sourcesdomain.ScopeField(f))
	}
	return out
}

type sourceOut struct {
	Slug            string                       `json:"slug"`
	Name            string                       `json:"name"`
	Description     string                       `json:"description,omitempty"`
	Kind            string                       `json:"kind"`
	Type            string                       `json:"type"`
	Connection      string                       `json:"connection,omitempty"`
	Permissions     []string                     `json:"permissions"`
	SupportRawQuery bool                         `json:"support_raw_query"`
	TimeColumn      string                       `json:"time_column,omitempty"`
	DateColumn      string                       `json:"date_column,omitempty"`
	SeverityColumn  string                       `json:"severity_column,omitempty"`
	DefaultColumns  []string                     `json:"default_columns,omitempty"`
	Columns         []columnOut                  `json:"columns,omitempty"`
	ContextColumns  []contextColumnOut           `json:"context_columns,omitempty"`
	Scope           []scopeFieldIO               `json:"scope,omitempty"`
	Config          sourcesdomain.Data           `json:"config,omitempty"`
	SeverityRules   *sourcesdomain.SeverityRules `json:"severity_rules,omitempty"`
	CreateTime      string                       `json:"create_time,omitempty"`
	UpdateTime      string                       `json:"update_time,omitempty"`
	Manager         string                       `json:"manager,omitempty" jsonschema:"the tool that manages it, such as terraform; a label, not an instruction"`
}

func sourceSummary(s sourcesdomain.Source) sourceOut {
	out := sourceOut{
		Slug: s.Slug, Name: s.Name, Description: s.Description, Kind: s.Kind, Type: s.Type,
		Permissions: s.Permissions, SupportRawQuery: s.SupportRawQuery, Manager: s.ManagedBy,
	}
	if out.Permissions == nil {
		out.Permissions = []string{}
	}
	if s.Connection != nil {
		out.Connection = s.Connection.Slug
	}
	return out
}

func sourceDetail(s sourcesdomain.Source) sourceOut {
	out := sourceSummary(s)
	out.TimeColumn, out.DateColumn, out.SeverityColumn = s.TimeColumn, s.DateColumn, s.SeverityColumn
	out.DefaultColumns = s.DefaultChosenColumns
	out.Config, out.SeverityRules = s.Data, s.SeverityRules
	out.CreateTime, out.UpdateTime = timeText(s.CreatedAt), timeText(s.UpdatedAt)
	for _, c := range datasources.ContextColumnsOf(s.Kind) {
		text := c.Description
		if s.Kind == "kubernetes" && c.Name == "scope" {
			text += " list_kubernetes_scope shows the paths."
		}
		out.ContextColumns = append(out.ContextColumns, contextColumnOut{Name: c.Name, Description: text})
	}
	for _, f := range s.Scope {
		text := f.Describe()
		if f.Values == sourcesdomain.ScopeValuesSource {
			text += " list_scope_values shows the values."
		}
		out.ContextColumns = append(out.ContextColumns, contextColumnOut{Name: f.Column, Description: text})
		out.Scope = append(out.Scope, scopeFieldIO(f))
	}
	out.Columns = make([]columnOut, 0, len(s.Columns))
	for _, c := range s.Columns {
		out.Columns = append(out.Columns, columnOut{
			Name: c.Name, DisplayName: c.DisplayName, Type: c.Type, Description: c.Description, Values: c.Values,
			JSONString: c.JSONString, GroupBy: c.GroupBy, Facet: c.Facet, Autocomplete: c.Autocomplete, Suggest: c.Suggest,
		})
	}
	return out
}

type listSourcesIn struct {
	Access  string `json:"access,omitempty" jsonschema:"read (default): sources this connection may see. use: only sources whose logs it may query."`
	Filter  string `json:"filter,omitempty" jsonschema:"a FlyQL filter over the fields slug, name, description, kind, type and connection, for example: kind='CONNECTION_KIND_CLICKHOUSE' and name~'nginx'. The values of kind are CONNECTION_KIND_CLICKHOUSE, CONNECTION_KIND_DOCKER, CONNECTION_KIND_KUBERNETES and CONNECTION_KIND_STARROCKS, of type SOURCE_TYPE_LOGS and SOURCE_TYPE_GENERIC"`
	OrderBy string `json:"order_by,omitempty" jsonschema:"a field to sort by, with ' desc' for the reverse order, for example: name desc"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many sources to return: 50 by default, 200 at most"`
	Offset  int    `json:"offset,omitempty" jsonschema:"how many sources to skip; pass next_offset of the last answer to get the next page"`
}

type getSourceIn struct {
	Slug string `json:"slug" jsonschema:"the slug of the source, as list_sources returns it"`
}

func (d Deps) sourceTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "list_sources",
			Title: "List sources",
			Description: "Lists the log sources in reach: slug, name, kind and the permissions this connection " +
				"has on each, and its connection when this connection may see connections. A source is where logs are read from; one of the type generic only holds values for the scope of others and has no logs to query. The answer has no columns: use get_source for them.",
			ReadOnly: true,
			Needs:    needs(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse),
			Visible:  holds(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse),
			Errors:   sourceErrors,
		}, func(ctx context.Context, caller model.Principal, in listSourcesIn) (string, error) {
			access := sourcesdomain.ListAccessRead
			switch in.Access {
			case "", "read":
			case "use":
				access = sourcesdomain.ListAccessUse
			default:
				return "", mcpapi.Refuse("The argument access must be read or use.")
			}
			page, err := pageOf(in.Limit, in.Offset)
			if err != nil {
				return "", err
			}
			res, err := d.Sources.ListPage(ctx, caller, sourcesdomain.ListQuery{
				Filter: in.Filter, OrderBy: in.OrderBy, Access: access, Page: page,
			})
			if err != nil {
				return "", err
			}
			items := make([]sourceOut, 0, len(res.Items))
			for _, s := range res.Items {
				items = append(items, sourceSummary(s))
			}
			return asJSON(listOf(items, res.Total, page))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "get_source",
			Title: "Get a source",
			Description: "Returns one source with its columns: name, type and description of each, the time column, " +
				"and the permissions this connection has on it. context_columns, when the source has them, are the names " +
				"for the argument context_columns of the log tools: they choose what part of the source is read. " +
				"Read it before you write a query for the source.",
			ReadOnly: true,
			Needs:    needs(rbac.RoleKindSource, rbac.PermSourceRead),
			Visible:  holds(rbac.RoleKindSource, rbac.PermSourceRead),
			Errors:   sourceErrors,
		}, func(ctx context.Context, caller model.Principal, in getSourceIn) (string, error) {
			s, err := d.Sources.Get(ctx, caller, in.Slug)
			if err != nil {
				return "", err
			}
			return asJSON(sourceDetail(s))
		}),
	}
}
