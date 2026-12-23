package connections

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var Filter = filtering.NewSet(
	filtering.Field{Name: "slug", Column: "c.slug", Type: "text"},
	filtering.Field{Name: "uid", Column: "c.uid::text", Type: "text"},
	filtering.Field{Name: "name", Column: "c.name", Type: "text"},
	filtering.Field{Name: "description", Column: "c.description", Type: "text"},
	filtering.Field{Name: "kind", Column: "c.kind", Type: "text", Values: filtering.Enum("CONNECTION_KIND_", "clickhouse", "starrocks", "docker", "kubernetes")},
	filtering.Field{Name: "create_time", Column: "c.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "c.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "c.managed_by", Type: "text"},
)

var NotFilterable = []string{"etag", "clickhouse", "starrocks", "docker", "kubernetes", "permissions", "secret_states"}
