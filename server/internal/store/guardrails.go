package store

import "time"

const (
	DefaultQueryTimeoutMS             int64 = 60000
	DefaultSourceMaxConcurrentPerUser int   = 15
	DefaultSourceMaxStreamsPerUser    int   = 3
	DefaultSourceMaxStreamTargets     int   = 50
	StreamOperation                         = "tail"
)

type Guardrails struct {
	ConnectionID         *int64    `db:"connection_id"`
	SourceID             *int64    `db:"source_id"`
	MaxConcurrent        *int      `db:"max_concurrent"`
	MaxConcurrentPerUser *int      `db:"max_concurrent_per_user"`
	RateRequests         *int      `db:"rate_requests"`
	RatePeriodMS         *int64    `db:"rate_period_ms"`
	RatePerUserRequests  *int      `db:"rate_per_user_requests"`
	RatePerUserPeriodMS  *int64    `db:"rate_per_user_period_ms"`
	TimeoutMS            int64     `db:"timeout_ms"`
	MaxTimeRangeMS       *int64    `db:"max_time_range_ms"`
	MCPLogsMaxRows       *int      `db:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int      `db:"mcp_logs_max_bytes"`
	MaxStreams           *int      `db:"max_streams"`
	MaxStreamsPerUser    *int      `db:"max_streams_per_user"`
	MaxStreamBytesPerMin *int      `db:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int      `db:"max_stream_targets"`
	UpdatedAt            time.Time `db:"updated_at"`
	ManagedBy            string    `db:"managed_by"`
	Etag                 string    `db:"etag"`
	BypassShared         bool      `db:"bypass_shared"`
	HasOverride          bool      `db:"has_override"`
}

type GuardrailsOwner struct {
	ConnectionID int64
	SourceID     int64
}

type GuardrailCounter string

const (
	GuardrailCounterConcurrent        GuardrailCounter = "concurrent"
	GuardrailCounterConcurrentPerUser GuardrailCounter = "concurrent_per_user"
	GuardrailCounterRate              GuardrailCounter = "rate"
	GuardrailCounterRatePerUser       GuardrailCounter = "rate_per_user"
	GuardrailCounterMaxTimeRange      GuardrailCounter = "max_time_range"
	GuardrailCounterStreams           GuardrailCounter = "streams"
	GuardrailCounterStreamsPerUser    GuardrailCounter = "streams_per_user"
)

type GuardrailLevel string

const (
	GuardrailLevelConnection GuardrailLevel = "connection"
	GuardrailLevelSource     GuardrailLevel = "source"
)

type AcquireQueryParams struct {
	ConnectionID int64
	SourceID     int64
	SubjectID    int64
	TokenSlug    *string
	Operation    string
	Window       time.Duration
}

type AcquireStreamParams struct {
	ConnectionID int64
	SourceID     int64
	SubjectID    int64
	TokenSlug    *string
	Window       time.Duration
	TTL          time.Duration
}

type StreamLease struct {
	ID         int64
	Connection Guardrails
	Source     Guardrails
}

type QueryLease struct {
	ID           int64
	Timeout      time.Duration
	TimeoutLevel GuardrailLevel
}

type GuardrailRejection struct {
	Level      GuardrailLevel
	Counter    GuardrailCounter
	Limit      int
	Period     time.Duration
	RetryAfter time.Duration
}

type GuardrailCounts struct {
	ConnectionAll  int
	ConnectionUser int
	SourceAll      int
	SourceUser     int
}

type GuardrailRateTats struct {
	ConnectionAll  *time.Time
	ConnectionUser *time.Time
	SourceAll      *time.Time
	SourceUser     *time.Time
}

type GuardrailQuotaRow struct {
	Now        time.Time
	Connection Guardrails
	Source     Guardrails
	Counts     GuardrailCounts
	Streams    GuardrailCounts
	Tats       GuardrailRateTats
}

type GuardrailUsageListParams struct {
	Level       GuardrailLevel
	Slug        string
	Subject     string
	Search      string
	Where       string
	OrderColumn string
	Desc        bool
	Window      Window
}

type GuardrailUsageRow struct {
	Level       GuardrailLevel   `db:"level"`
	Slug        string           `db:"slug"`
	Counter     GuardrailCounter `db:"counter"`
	Subject     *string          `db:"subject"`
	SubjectKind *string          `db:"subject_kind"`
	TokenSlugs  []string         `db:"token_slugs"`
	Used        int              `db:"used"`
	Limit       int              `db:"lim"`
	PeriodMS    *int64           `db:"period_ms"`
	OldestAt    *time.Time       `db:"oldest_at"`
	ResetAt     *time.Time       `db:"reset_at"`
	HasOverride bool             `db:"has_override"`
}

type GuardrailsListParams struct {
	Level       GuardrailLevel
	Search      string
	Where       string
	OrderColumn string
	Desc        bool
	Window      Window
}

type GuardrailsRow struct {
	Level GuardrailLevel `db:"level"`
	Slug  string         `db:"slug"`
	Name  string         `db:"name"`
	Guardrails
}

type GuardrailOverride struct {
	ConnectionID         *int64    `db:"connection_id"`
	SourceID             *int64    `db:"source_id"`
	SubjectID            int64     `db:"subject_id"`
	MaxConcurrentPerUser *int      `db:"max_concurrent_per_user"`
	RatePerUserRequests  *int      `db:"rate_per_user_requests"`
	RatePerUserPeriodMS  *int64    `db:"rate_per_user_period_ms"`
	TimeoutMS            *int64    `db:"timeout_ms"`
	MaxTimeRangeMS       *int64    `db:"max_time_range_ms"`
	MCPLogsMaxRows       *int      `db:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int      `db:"mcp_logs_max_bytes"`
	MaxStreamsPerUser    *int      `db:"max_streams_per_user"`
	MaxStreamBytesPerMin *int      `db:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int      `db:"max_stream_targets"`
	BypassShared         bool      `db:"bypass_shared"`
	CreatedAt            time.Time `db:"created_at"`
	UpdatedAt            time.Time `db:"updated_at"`
	ManagedBy            string    `db:"managed_by"`
	Etag                 string    `db:"etag"`
}

type GuardrailOverrideRow struct {
	GuardrailOverride
	Level       GuardrailLevel `db:"level"`
	Slug        string         `db:"slug"`
	Name        string         `db:"name"`
	Subject     string         `db:"subject"`
	SubjectKind string         `db:"subject_kind"`
}

type GuardrailOverrideListParams struct {
	Owner                GuardrailsOwner
	SubjectID            int64
	ConnectionVisibility Visibility
	SourceVisibility     Visibility
	Search               string
	Where                string
	OrderColumn          string
	Desc                 bool
	Window               Window
}
