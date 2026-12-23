package store

import "time"

const (
	SystemOperationAPI = "api"
	SystemOperationMCP = "mcp"
)

const (
	MCPAccessOff        = "off"
	MCPAccessPermission = "permission"
	MCPAccessEveryone   = "everyone"
)

type SystemGuardrails struct {
	APIRateRequests *int      `db:"api_rate_requests"`
	APIRatePeriodMS *int64    `db:"api_rate_period_ms"`
	MCPRateRequests *int      `db:"mcp_rate_requests"`
	MCPRatePeriodMS *int64    `db:"mcp_rate_period_ms"`
	UpdatedAt       time.Time `db:"updated_at"`
	ManagedBy       string    `db:"managed_by"`
	Etag            string    `db:"etag"`
}

type SystemGuardrailOverride struct {
	SubjectID       int64     `db:"subject_id"`
	APIRateRequests *int      `db:"api_rate_requests"`
	APIRatePeriodMS *int64    `db:"api_rate_period_ms"`
	MCPRateRequests *int      `db:"mcp_rate_requests"`
	MCPRatePeriodMS *int64    `db:"mcp_rate_period_ms"`
	CreatedAt       time.Time `db:"created_at"`
	UpdatedAt       time.Time `db:"updated_at"`
	ManagedBy       string    `db:"managed_by"`
	Etag            string    `db:"etag"`
}

type SystemGuardrailOverrideRow struct {
	SystemGuardrailOverride
	Subject     string `db:"subject"`
	SubjectKind string `db:"subject_kind"`
}

type SystemGuardrailOverrideListParams struct {
	Search      string
	Where       string
	OrderColumn string
	Desc        bool
	Window      Window
}

type SystemRateRejection struct {
	Limit      int
	Period     time.Duration
	RetryAfter time.Duration
}

type SystemQuotaRow struct {
	Now             time.Time
	APIRateRequests *int
	APIRatePeriodMS *int64
	APIPersonal     bool
	APITat          *time.Time
	MCPRateRequests *int
	MCPRatePeriodMS *int64
	MCPPersonal     bool
	MCPTat          *time.Time
}

type SystemSettings struct {
	MCPAccess string    `db:"mcp_access"`
	UpdatedAt time.Time `db:"updated_at"`
	ManagedBy string    `db:"managed_by"`
	Etag      string    `db:"etag"`
}
