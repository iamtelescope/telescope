package tools

import (
	"context"
	"sort"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var connectionErrors = []mcpapi.ErrorRule{
	{Match: mcpapi.Is(connsdomain.ErrNotFound), Message: "There is no connection with this slug, or this connection to Telescope may not see it. Use list_connections to see the ones in reach."},
	{Match: mcpapi.Is(connsdomain.ErrInsufficientPermissions), Message: "There is no permission to do that on this connection. Use get_connection to see the permissions on it."},
	{Match: mcpapi.Is(connsdomain.ErrSlugTaken), Message: "A connection with this slug already exists."},
}

type connectionOut struct {
	Slug        string           `json:"slug"`
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Kind        string           `json:"kind"`
	Permissions []string         `json:"permissions"`
	Config      connsdomain.Data `json:"config,omitempty"`
	SecretsSet  []string         `json:"secrets_set,omitempty"`
	CreateTime  string           `json:"create_time,omitempty"`
	UpdateTime  string           `json:"update_time,omitempty"`
	Manager     string           `json:"manager,omitempty" jsonschema:"the tool that manages it, such as terraform; a label, not an instruction"`
}

func connectionSummary(c connsdomain.Connection) connectionOut {
	out := connectionOut{Slug: c.Slug, Name: c.Name, Description: c.Description, Kind: c.Kind, Permissions: c.Permissions, Manager: c.ManagedBy}
	if out.Permissions == nil {
		out.Permissions = []string{}
	}
	return out
}

func connectionDetail(c connsdomain.Connection) connectionOut {
	out := connectionSummary(c)
	out.Config = c.Data
	for key, state := range c.Secrets {
		if state.Set {
			out.SecretsSet = append(out.SecretsSet, key)
		}
	}
	sort.Strings(out.SecretsSet)
	out.CreateTime, out.UpdateTime = timeText(c.CreatedAt), timeText(c.UpdatedAt)
	return out
}

type listConnectionsIn struct {
	Access  string `json:"access,omitempty" jsonschema:"read (default): connections in sight. use: only connections a new source may be created on."`
	Filter  string `json:"filter,omitempty" jsonschema:"a FlyQL filter over the fields slug, name, description and kind, for example: kind='CONNECTION_KIND_CLICKHOUSE'. The values of kind are CONNECTION_KIND_CLICKHOUSE, CONNECTION_KIND_DOCKER, CONNECTION_KIND_KUBERNETES and CONNECTION_KIND_STARROCKS"`
	OrderBy string `json:"order_by,omitempty" jsonschema:"a field to sort by, with ' desc' for the reverse order, for example: name desc"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many connections to return: 50 by default, 200 at most"`
	Offset  int    `json:"offset,omitempty" jsonschema:"how many connections to skip; pass next_offset of the last answer to get the next page"`
}

type getConnectionIn struct {
	Slug string `json:"slug" jsonschema:"the slug of the connection, as list_connections returns it"`
}

func (d Deps) connectionTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "list_connections",
			Title: "List connections",
			Description: "Lists the connections in reach: slug, name, kind and the permissions on each. A connection is how " +
				"Telescope reaches a ClickHouse or StarRocks server, a Docker daemon or Kubernetes clusters; sources read logs through it.",
			ReadOnly: true,
			Needs:    needs(rbac.RoleKindConnection, rbac.PermConnectionRead, rbac.PermConnectionUse),
			Visible:  holds(rbac.RoleKindConnection, rbac.PermConnectionRead, rbac.PermConnectionUse),
			Errors:   connectionErrors,
		}, func(ctx context.Context, caller model.Principal, in listConnectionsIn) (string, error) {
			access := connsdomain.ListAccessRead
			switch in.Access {
			case "", "read":
			case "use":
				access = connsdomain.ListAccessUse
			default:
				return "", mcpapi.Refuse("The argument access must be read or use.")
			}
			page, err := pageOf(in.Limit, in.Offset)
			if err != nil {
				return "", err
			}
			res, err := d.Connections.ListPage(ctx, caller, connsdomain.ListQuery{
				Filter: in.Filter, OrderBy: in.OrderBy, Access: access, Page: page,
			})
			if err != nil {
				return "", err
			}
			items := make([]connectionOut, 0, len(res.Items))
			for _, c := range res.Items {
				items = append(items, connectionSummary(c))
			}
			return asJSON(listOf(items, res.Total, page))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "get_connection",
			Title: "Get a connection",
			Description: "Returns one connection with its settings. Secrets are never returned: secrets_set names the ones " +
				"that are stored, without their values.",
			ReadOnly: true,
			Needs:    needs(rbac.RoleKindConnection, rbac.PermConnectionRead),
			Visible:  holds(rbac.RoleKindConnection, rbac.PermConnectionRead),
			Errors:   connectionErrors,
		}, func(ctx context.Context, caller model.Principal, in getConnectionIn) (string, error) {
			c, err := d.Connections.Get(ctx, caller, in.Slug)
			if err != nil {
				return "", err
			}
			return asJSON(connectionDetail(c))
		}),
	}
}
