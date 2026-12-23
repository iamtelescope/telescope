package serviceaccounts

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var Filter = filtering.NewSet(
	filtering.Field{Name: "slug", Column: "u.username", Type: "text"},
	filtering.Field{Name: "uid", Column: "u.uid::text", Type: "text"},
	filtering.Field{Name: "description", Column: "u.description", Type: "text", Nullable: true},
	filtering.Field{Name: "active", Column: "u.is_active", Type: "boolean"},
	filtering.Field{Name: "creator", Column: "cb.username", Type: "text", Nullable: true},
	filtering.Field{Name: "token_count", Column: "(SELECT count(*) FROM api_tokens t WHERE t.user_id = u.id)", Type: "bigint"},
	filtering.Field{Name: "last_use_time", Column: "(SELECT max(t.last_used_at) FROM api_tokens t WHERE t.user_id = u.id)", Type: "timestamptz"},
	filtering.Field{Name: "create_time", Column: "u.created_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "u.managed_by", Type: "text"},
)

var NotFilterable = []string{"etag", "permissions"}
