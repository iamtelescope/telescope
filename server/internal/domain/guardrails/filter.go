package guardrails

import "github.com/iamtelescope/telescope/internal/domain/filtering"

var (
	resourceKinds = filtering.Enum("RESOURCE_KIND_", "global", "source", "connection", "service_account")
	subjectKinds  = filtering.Enum("SUBJECT_KIND_", "user", "group", "service_account")
	counterKinds  = filtering.Enum("GUARDRAIL_COUNTER_", "concurrent", "concurrent_per_user", "rate", "rate_per_user", "streams", "streams_per_user")
)

var OverrideFilter = filtering.NewSet(
	filtering.Field{Name: "resource.kind", Column: "x.level", Type: "text", Values: resourceKinds},
	filtering.Field{Name: "resource.name", Column: "x.slug", Type: "text"},
	filtering.Field{Name: "subject.kind", Column: "x.subject_kind", Type: "text", Values: subjectKinds},
	filtering.Field{Name: "subject.name", Column: "x.subject", Type: "text"},
	filtering.Field{Name: "max_concurrent_per_user", Column: "x.max_concurrent_per_user", Type: "integer"},
	filtering.Field{Name: "rate_per_user.requests", Column: "x.rate_per_user_requests", Type: "integer"},
	filtering.Field{Name: "bypass_shared", Column: "x.bypass_shared", Type: "boolean"},
	filtering.Field{Name: "mcp_logs_max_rows", Column: "x.mcp_logs_max_rows", Type: "integer"},
	filtering.Field{Name: "mcp_logs_max_bytes", Column: "x.mcp_logs_max_bytes", Type: "integer"},
	filtering.Field{Name: "max_streams_per_user", Column: "x.max_streams_per_user", Type: "integer"},
	filtering.Field{Name: "max_stream_bytes_per_minute", Column: "x.max_stream_bytes_per_minute", Type: "integer"},
	filtering.Field{Name: "max_stream_targets", Column: "x.max_stream_targets", Type: "integer"},
	filtering.Field{Name: "create_time", Column: "x.created_at", Type: "timestamptz"},
	filtering.Field{Name: "update_time", Column: "x.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "x.managed_by", Type: "text"},
)

var OverrideNotFilterable = []string{"etag", "timeout", "max_time_range"}

var UsageFilter = filtering.NewSet(
	filtering.Field{Name: "resource.kind", Column: "n.level", Type: "text", Values: resourceKinds},
	filtering.Field{Name: "resource.name", Column: "n.slug", Type: "text"},
	filtering.Field{Name: "counter", Column: "n.counter", Type: "text", Values: counterKinds},
	filtering.Field{Name: "subject.kind", Column: "n.subject_kind", Type: "text", Values: subjectKinds, Nullable: true},
	filtering.Field{Name: "subject.name", Column: "n.subject", Type: "text", Nullable: true},
	filtering.Field{Name: "used", Column: "n.used", Type: "integer"},
	filtering.Field{Name: "limit", Column: "n.lim", Type: "integer"},
	filtering.Field{Name: "oldest_start_time", Column: "n.oldest_at", Type: "timestamptz"},
	filtering.Field{Name: "reset_time", Column: "n.reset_at", Type: "timestamptz"},
	filtering.Field{Name: "has_override", Column: "n.has_override", Type: "boolean"},
)

var UsageNotFilterable = []string{"token_slugs", "period"}

var LimitsFilter = filtering.NewSet(
	filtering.Field{Name: "resource.kind", Column: "l.level", Type: "text", Values: resourceKinds},
	filtering.Field{Name: "resource.name", Column: "l.slug", Type: "text"},
	filtering.Field{Name: "max_concurrent", Column: "l.max_concurrent", Type: "integer", Nullable: true},
	filtering.Field{Name: "max_concurrent_per_user", Column: "l.max_concurrent_per_user", Type: "integer", Nullable: true},
	filtering.Field{Name: "rate.requests", Column: "l.rate_requests", Type: "integer", Nullable: true},
	filtering.Field{Name: "rate_per_user.requests", Column: "l.rate_per_user_requests", Type: "integer", Nullable: true},
	filtering.Field{Name: "mcp_logs_max_rows", Column: "l.mcp_logs_max_rows", Type: "integer", Nullable: true},
	filtering.Field{Name: "mcp_logs_max_bytes", Column: "l.mcp_logs_max_bytes", Type: "integer", Nullable: true},
	filtering.Field{Name: "max_streams", Column: "l.max_streams", Type: "integer", Nullable: true},
	filtering.Field{Name: "max_streams_per_user", Column: "l.max_streams_per_user", Type: "integer", Nullable: true},
	filtering.Field{Name: "max_stream_bytes_per_minute", Column: "l.max_stream_bytes_per_minute", Type: "integer", Nullable: true},
	filtering.Field{Name: "max_stream_targets", Column: "l.max_stream_targets", Type: "integer", Nullable: true},
	filtering.Field{Name: "update_time", Column: "l.updated_at", Type: "timestamptz"},
	filtering.Field{Name: "manager", Column: "l.managed_by", Type: "text"},
)

var LimitsNotFilterable = []string{"etag", "timeout", "max_time_range"}
