package apitokens

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var Filter = filtering.NewSet(
	filtering.Field{Name: "slug", Type: "text"},
	filtering.Field{Name: "uid", Column: "uid::text", Type: "text"},
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "mode", Type: "text", Values: filtering.Enum("TOKEN_MODE_", ModeFull, ModeScoped)},
	filtering.Field{Name: "prefix", Type: "text"},
	filtering.Field{Name: "expire_time", Column: "expires_at", Type: "timestamptz"},
	filtering.Field{Name: "last_use_time", Column: "last_used_at", Type: "timestamptz"},
	filtering.Field{Name: "create_time", Column: "created_at", Type: "timestamptz"},
)

var NotFilterable = []string{"scopes", "secret"}
