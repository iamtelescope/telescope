package rbac

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var UserFilter = filtering.NewSet(
	filtering.Field{Name: "username", Column: "u.username", Type: "text"},
	filtering.Field{Name: "uid", Column: "u.uid::text", Type: "text"},
	filtering.Field{Name: "first_name", Column: "u.first_name", Type: "text"},
	filtering.Field{Name: "last_name", Column: "u.last_name", Type: "text"},
	filtering.Field{Name: "active", Column: "u.is_active", Type: "boolean"},
	filtering.Field{Name: "provider", Column: "u.provider", Type: "text", Nullable: true},
	filtering.Field{Name: "invite.expire_time", Column: "u.invite_expires_at", Type: "timestamptz"},
	filtering.Field{Name: "invite.expired", Column: "(u.invite_expires_at < now())", Type: "boolean", Nullable: true},
	filtering.Field{Name: "last_login_time", Column: "u.last_login_at", Type: "timestamptz"},
	filtering.Field{Name: "create_time", Column: "u.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "u.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "u.managed_by", Type: "text"},
)

var GroupFilter = filtering.NewSet(
	filtering.Field{Name: "slug", Column: "g.slug", Type: "text"},
	filtering.Field{Name: "uid", Column: "g.uid::text", Type: "text"},
	filtering.Field{Name: "name", Column: "g.name", Type: "text"},
	filtering.Field{Name: "member_count", Column: "(SELECT count(*) FROM user_groups mc WHERE mc.group_id = g.id)", Type: "bigint"},
	filtering.Field{Name: "create_time", Column: "g.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "g.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "g.managed_by", Type: "text"},
)

var GroupMemberFilter = filtering.NewSet(
	filtering.Field{Name: "subject.kind", Column: "u.kind", Type: "text", Values: filtering.Enum("SUBJECT_KIND_", "user", "group", "service_account")},
	filtering.Field{Name: "subject.name", Column: "u.username", Type: "text"},
	filtering.Field{Name: "create_time", Column: "ug.created_at", Type: "timestamptz"},
	filtering.Field{Name: "uid", Column: "ug.uid::text", Type: "text"},
)

var resourceKindNames = filtering.Same("RESOURCE_KIND_GLOBAL", "RESOURCE_KIND_SOURCE", "RESOURCE_KIND_CONNECTION", "RESOURCE_KIND_SERVICE_ACCOUNT")

var RoleFilter = filtering.NewSet(
	filtering.Field{Name: "kind", Type: "text", Values: resourceKindNames},
	filtering.Field{Name: "slug", Type: "text"},
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "description", Type: "text"},
	filtering.Field{Name: "permissions", Type: "text[]"},
	filtering.Field{Name: "builtin", Type: "boolean"},
	filtering.Field{Name: "binding_count", Type: "integer"},
	filtering.Field{Name: "create_time", Type: "timestamptz", Nullable: true},
	filtering.Field{Name: "update_time", Type: "timestamptz", Nullable: true},
	filtering.Field{Name: "manager", Type: "text", Nullable: true},
)

var PermissionFilter = filtering.NewSet(
	filtering.Field{Name: "kind", Type: "text", Values: resourceKindNames},
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "description", Type: "text"},
	filtering.Field{Name: "operations", Type: "text[]"},
)

var TokenPermissionFilter = filtering.NewSet(
	filtering.Field{Name: "kind", Type: "text", Values: resourceKindNames},
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "description", Type: "text"},
)

var GrantableRoleFilter = filtering.NewSet(
	filtering.Field{Name: "role", Type: "text"},
	filtering.Field{Name: "name", Type: "text"},
	filtering.Field{Name: "missing_permissions", Type: "text[]"},
	filtering.Field{Name: "grantable", Type: "boolean"},
)

var SubjectUserFilter = filtering.NewSet(
	filtering.Field{Name: "subject.name", Column: "u.username", Type: "text"},
	filtering.Field{Name: "display_name", Column: "trim(u.first_name || ' ' || u.last_name)", Type: "text"},
)

var SubjectGroupFilter = filtering.NewSet(
	filtering.Field{Name: "subject.name", Column: "g.slug", Type: "text"},
	filtering.Field{Name: "display_name", Column: "g.name", Type: "text"},
)

var SubjectNotFilterable = []string{"subject.kind"}

var GroupNotFilterable = []string{"etag", "oidc_managed"}

var RoleNotFilterable = []string{"etag"}

var UserNotFilterable = []string{"etag"}
