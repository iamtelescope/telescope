package sources

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var connectionKinds = filtering.Enum("CONNECTION_KIND_", "clickhouse", "starrocks", "docker", "kubernetes")

var sourceTypes = filtering.Enum("SOURCE_TYPE_", TypeLogs, TypeGeneric)

var Filter = filtering.NewSet(
	filtering.Field{Name: "slug", Column: "s.slug", Type: "text"},
	filtering.Field{Name: "uid", Column: "s.uid::text", Type: "text"},
	filtering.Field{Name: "name", Column: "s.name", Type: "text"},
	filtering.Field{Name: "description", Column: "s.description", Type: "text"},
	filtering.Field{Name: "kind", Column: "s.kind", Type: "text", Values: connectionKinds},
	filtering.Field{Name: "type", Column: "s.type", Type: "text", Values: sourceTypes},
	filtering.Field{Name: "connection", Column: "s.connection", Type: "text"},
	filtering.Field{Name: "execute_query_on_open", Column: "s.execute_query_on_open", Type: "boolean"},
	filtering.Field{Name: "support_raw_query", Column: "s.support_raw_query", Type: "boolean"},
	filtering.Field{Name: "create_time", Column: "s.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "s.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "s.managed_by", Type: "text"},
)

var NotFilterable = []string{"etag", "columns", "clickhouse", "starrocks", "docker", "kubernetes", "permissions"}
