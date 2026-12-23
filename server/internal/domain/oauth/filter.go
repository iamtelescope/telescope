package oauth

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var GrantFilter = filtering.NewSet(
	filtering.Field{Name: "slug", Type: "text"},
	filtering.Field{Name: "uid", Type: "text"},
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "client_id", Type: "text"},
	filtering.Field{Name: "client_kind", Type: "text", Values: filtering.Same(
		"OAUTH_CLIENT_KIND_CLI", "OAUTH_CLIENT_KIND_LOCAL_MCP", "OAUTH_CLIENT_KIND_MCP")},
	filtering.Field{Name: "set", Type: "text", Values: filtering.Same(
		"OAUTH_GRANT_SET_EXPLORE", "OAUTH_GRANT_SET_MANAGE", "OAUTH_GRANT_SET_FULL")},
	filtering.Field{Name: "raw_query", Type: "boolean"},
	filtering.Field{Name: "sources", Type: "text[]"},
	filtering.Field{Name: "expire_time", Type: "timestamptz"},
	filtering.Field{Name: "create_time", Type: "timestamptz"},
	filtering.Field{Name: "last_use_time", Type: "timestamptz"},
	filtering.Field{Name: "refresh_expire_time", Type: "timestamptz"},
)

var GrantNotFilterable = []string{"etag"}
