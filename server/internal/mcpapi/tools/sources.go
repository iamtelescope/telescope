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

type sourceOut struct {
	Slug            string                       `json:"slug"`
	Name            string                       `json:"name"`
	Description     string                       `json:"description,omitempty"`
	Kind            string                       `json:"kind"`
	Connection      string                       `json:"connection,omitempty"`
	Permissions     []string                     `json:"permissions"`
	SupportRawQuery bool                         `json:"support_raw_query"`
	TimeColumn      string                       `json:"time_column,omitempty"`
	DateColumn      string                       `json:"date_column,omitempty"`
	SeverityColumn  string                       `json:"severity_column,omitempty"`
	DefaultColumns  []string                     `json:"default_columns,omitempty"`
	Columns         []columnOut                  `json:"columns,omitempty"`
	ContextColumns  []contextColumnOut           `json:"context_columns,omitempty"`
	Config          sourcesdomain.Data           `json:"config,omitempty"`
	SeverityRules   *sourcesdomain.SeverityRules `json:"severity_rules,omitempty"`
	CreateTime      string                       `json:"create_time,omitempty"`
	UpdateTime      string                       `json:"update_time,omitempty"`
}

func sourceSummary(s sourcesdomain.Source) sourceOut {
	out := sourceOut{
		Slug: s.Slug, Name: s.Name, Description: s.Description, Kind: s.Kind,
		Permissions: s.Permissions, SupportRawQuery: s.SupportRawQuery,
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
		out.ContextColumns = append(out.ContextColumns, contextColumnOut{Name: c.Name, Description: c.Description})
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
	Filter  string `json:"filter,omitempty" jsonschema:"a FlyQL filter over the fields slug, name, description, kind and connection, for example: kind='CONNECTION_KIND_CLICKHOUSE' and name~'nginx'. The values of kind are CONNECTION_KIND_CLICKHOUSE, CONNECTION_KIND_DOCKER, CONNECTION_KIND_KUBERNETES and CONNECTION_KIND_STARROCKS"`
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
				"has on each, and its connection when this connection may see connections. A source is where logs are read from. The answer has no columns: use get_source for them.",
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
