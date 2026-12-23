package savedviews

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var Filter = filtering.NewSet(
	filtering.Field{Name: "slug", Column: "v.slug", Type: "text"},
	filtering.Field{Name: "uid", Column: "v.uid::text", Type: "text"},
	filtering.Field{Name: "name", Column: "v.name", Type: "text"},
	filtering.Field{Name: "description", Column: "v.description", Type: "text"},
	filtering.Field{Name: "scope", Column: "v.scope", Type: "text", Values: filtering.Enum("SAVED_VIEW_SCOPE_", ScopePersonal, ScopeSource)},
	filtering.Field{Name: "shared", Column: "v.shared", Type: "boolean"},
	filtering.Field{Name: "columns", Column: "v.data->>'columns'", Type: "text"},
	filtering.Field{Name: "query", Column: "v.data->>'query'", Type: "text", Nullable: true},
	filtering.Field{Name: "raw_query", Column: "v.data->>'raw_query'", Type: "text", Nullable: true},
	filtering.Field{Name: "owner", Column: "(SELECT o.username FROM users o WHERE o.id = v.user_id)", Type: "text", Nullable: true},
	filtering.Field{Name: "updater", Column: "(SELECT o.username FROM users o WHERE o.id = v.updated_by_id)", Type: "text", Nullable: true},
	filtering.Field{Name: "create_time", Column: "v.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "v.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "v.managed_by", Type: "text"},
)

var NotFilterable = []string{"etag", "start", "end", "time_zone", "limit", "graph_group_column", "show_graph", "context_columns", "permissions"}
