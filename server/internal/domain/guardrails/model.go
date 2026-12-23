package guardrails

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/store"
)

var (
	ErrNotFound = errors.New("guardrails: not found")

	ErrInsufficientPermissions = errors.New("guardrails: insufficient permissions")

	ErrInvalidResource = errors.New("guardrails: resource must be a connection or a source")

	ErrStreamLeaseLost = errors.New("guardrails: the stream lease is gone")
)

type FieldErrors = map[string]string

type ResourceKind string

const (
	ResourceConnection ResourceKind = "connection"
	ResourceSource     ResourceKind = "source"
	ResourceSystem     ResourceKind = "system"
)

type Resource struct {
	Kind ResourceKind
	Name string
}

type Counter string

const (
	CounterConcurrent        Counter = "concurrent"
	CounterConcurrentPerUser Counter = "concurrent_per_user"
	CounterRate              Counter = "rate"
	CounterRatePerUser       Counter = "rate_per_user"
	CounterAPIRatePerUser    Counter = "api_rate_per_user"
	CounterMCPRatePerUser    Counter = "mcp_rate_per_user"
	CounterStreams           Counter = "streams"
	CounterStreamsPerUser    Counter = "streams_per_user"
)

func (c Counter) isRate() bool {
	switch c {
	case CounterRate, CounterRatePerUser, CounterAPIRatePerUser, CounterMCPRatePerUser:
		return true
	default:
		return false
	}
}

type Operation string

const (
	OperationLogs         Operation = "logs"
	OperationHistogram    Operation = "histogram"
	OperationAutocomplete Operation = "autocomplete"
	OperationJSONKeys     Operation = "json_keys"
	OperationScope        Operation = "scope"
	OperationFacets       Operation = "facets"
	OperationTail         Operation = store.StreamOperation
)

type Rate struct {
	Requests int
	Period   time.Duration
}

type Limits struct {
	MaxConcurrent        *int
	MaxConcurrentPerUser *int
	Rate                 *Rate
	RatePerUser          *Rate
	Timeout              time.Duration
	MaxTimeRange         *time.Duration
	MCPLogsMaxRows       *int
	MCPLogsMaxBytes      *int
	MaxStreams           *int
	MaxStreamsPerUser    *int
	MaxStreamBytesPerMin *int
	MaxStreamTargets     *int
	UpdateTime           time.Time
	ManagedBy            *string
	Etag                 string
}

const (
	OverrideExists       = "This user or service account already has an override here."
	SystemOverrideExists = "This user or service account already has a system override."
)

func DefaultLimits(kind ResourceKind) Limits {
	out := Limits{Timeout: time.Duration(store.DefaultQueryTimeoutMS) * time.Millisecond}
	if kind == ResourceSource {
		perUser, streams, targets := store.DefaultSourceMaxConcurrentPerUser, store.DefaultSourceMaxStreamsPerUser, store.DefaultSourceMaxStreamTargets
		out.MaxConcurrentPerUser = &perUser
		out.MaxStreamsPerUser = &streams
		out.MaxStreamTargets = &targets
	}
	return out
}

const (
	FieldMaxConcurrent        = "max_concurrent"
	FieldMaxConcurrentPerUser = "max_concurrent_per_user"
	FieldRate                 = "rate"
	FieldRatePerUser          = "rate_per_user"
	FieldTimeout              = "timeout"
	FieldMaxTimeRange         = "max_time_range"
	FieldMCPLogsMaxRows       = "mcp_logs_max_rows"
	FieldMCPLogsMaxBytes      = "mcp_logs_max_bytes"
	FieldMaxStreams           = "max_streams"
	FieldMaxStreamsPerUser    = "max_streams_per_user"
	FieldMaxStreamBytesPerMin = "max_stream_bytes_per_minute"
	FieldMaxStreamTargets     = "max_stream_targets"
)

var Fields = []string{
	FieldMaxConcurrent,
	FieldMaxConcurrentPerUser,
	FieldRate,
	FieldRatePerUser,
	FieldTimeout,
	FieldMaxTimeRange,
	FieldMCPLogsMaxRows,
	FieldMCPLogsMaxBytes,
	FieldMaxStreams,
	FieldMaxStreamsPerUser,
	FieldMaxStreamBytesPerMin,
	FieldMaxStreamTargets,
}

const (
	MaxConcurrentCeiling = 10000
	MaxRateRequests      = 1000000
	MinRatePeriod        = time.Second
	MaxRatePeriod        = 24 * time.Hour
	MinTimeout           = time.Second
	MaxTimeout           = 300 * time.Second
	MinTimeRange         = time.Minute
	MaxTimeRange         = 365 * 24 * time.Hour
	MinMCPLogsBytes      = 1024
	MinStreamBytesPerMin = 1024
	MaxStreamBytesPerMin = 1 << 30
	StreamLeaseTTL       = 90 * time.Second
	StreamRenewInterval  = 30 * time.Second
)

type MCPLogConfig struct {
	DefaultRows  int
	MaxRows      int
	DefaultBytes int
	MaxBytes     int
}

var DefaultMCPLogConfig = MCPLogConfig{DefaultRows: 50, MaxRows: 500, DefaultBytes: 32 * 1024, MaxBytes: 128 * 1024}

type MCPLogLimits struct {
	DefaultRows  int
	MaxRows      int
	MaxRowsFrom  *Resource
	DefaultBytes int
	MaxBytes     int
	MaxBytesFrom *Resource
}

type SourceRef struct {
	ID             int64
	Slug           string
	ConnectionID   int64
	ConnectionSlug string
}

type Grant struct {
	Timeout     time.Duration
	TimeoutFrom Resource
	Release     func()
}

func (g Grant) WithTimeout(parent context.Context) (context.Context, context.CancelFunc) {
	if g.Timeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, g.Timeout)
}

func (g Grant) TimeoutErr(parent, ctx context.Context, err error) error {
	if g.Timeout <= 0 || parent.Err() != nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &TimeoutError{Resource: g.TimeoutFrom, Timeout: g.Timeout}
	}
	return nil
}

type StreamGrant struct {
	BytesPerMinute int
	BytesFrom      Resource
	MaxTargets     int
	TargetsFrom    Resource
	Renew          func(ctx context.Context) error
	Release        func()
}

type QuotaError struct {
	Resource   Resource
	Counter    Counter
	Limit      int
	Period     time.Duration
	RetryAfter time.Duration
}

func (e *QuotaError) Error() string {
	if e.Resource.Kind == ResourceSystem {
		what := "API"
		if e.Counter == CounterMCPRatePerUser {
			what = "MCP"
		}
		return fmt.Sprintf("%s rate limit reached: %d calls per %s per user. Retry in %s.",
			what, e.Limit, formatDuration(e.Period), formatDuration(max(e.RetryAfter.Round(time.Second), time.Second)))
	}
	var what string
	switch e.Counter {
	case CounterConcurrent:
		what = fmt.Sprintf("%d concurrent queries", e.Limit)
	case CounterConcurrentPerUser:
		what = fmt.Sprintf("%d concurrent queries per user", e.Limit)
	case CounterRate:
		what = fmt.Sprintf("%d queries per %s", e.Limit, formatDuration(e.Period))
	case CounterRatePerUser:
		what = fmt.Sprintf("%d queries per %s per user", e.Limit, formatDuration(e.Period))
	case CounterStreams:
		what = fmt.Sprintf("%d open streams", e.Limit)
	case CounterStreamsPerUser:
		what = fmt.Sprintf("%d open streams per user", e.Limit)
	default:
		what = fmt.Sprintf("%s = %d", e.Counter, e.Limit)
	}
	msg := fmt.Sprintf("Limit reached on %s %s: %s.", e.Resource.Kind, e.Resource.Name, what)
	if e.Counter.isRate() {
		return msg + fmt.Sprintf(" Retry in %s.", formatDuration(max(e.RetryAfter.Round(time.Second), time.Second)))
	}
	return msg + " Try again later."
}

func (e *QuotaError) Description() string {
	if e.Counter.isRate() {
		return fmt.Sprintf("%s = %d per %s", e.Counter, e.Limit, formatDuration(e.Period))
	}
	return fmt.Sprintf("%s = %d", e.Counter, e.Limit)
}

var ErrReversedWindow = errors.New("The start must be before the end.")

type WindowError struct {
	Resource Resource
	Max      time.Duration
}

func (e *WindowError) Error() string {
	return fmt.Sprintf("The time range is longer than the %s allowed on %s %s.", formatDuration(e.Max), e.Resource.Kind, e.Resource.Name)
}

type TimeoutError struct {
	Resource Resource
	Timeout  time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("The query ran out of time: the timeout is %s on %s %s.", formatDuration(e.Timeout), e.Resource.Kind, e.Resource.Name)
}

func (e *TimeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

func formatDuration(d time.Duration) string {
	s := d.String()
	for _, suffix := range []string{"m0s", "h0m"} {
		if len(s) > len(suffix) && s[len(s)-len(suffix):] == suffix {
			s = s[:len(s)-len(suffix)+1]
		}
	}
	return s
}

type UsageQuery struct {
	Kind    ResourceKind
	Name    string
	Subject string
	Search  string
	Filter  string
	OrderBy string
	Page    listing.Page
}

type LimitsQuery struct {
	Kind    ResourceKind
	Search  string
	Filter  string
	OrderBy string
	Page    listing.Page
}

type Configured struct {
	Resource Resource
	Name     string
	Limits   Limits
}

type Usage struct {
	Resource    Resource
	Counter     Counter
	Subject     string
	SubjectKind string
	TokenSlugs  []string
	Used        int
	Limit       int
	Period      time.Duration
	OldestStart *time.Time
	ResetTime   *time.Time
	HasOverride bool
}

type QuotaCounter struct {
	Resource Resource
	Counter  Counter
	Used     int
	Limit    int
	Period   time.Duration
	ResetIn  time.Duration
}

type Quota struct {
	Timeout          time.Duration
	TimeoutFrom      Resource
	MaxTimeRange     *time.Duration
	MaxTimeRangeFrom *Resource
	MCPLogs          MCPLogLimits
	StreamBytes      *EffectiveCount
	StreamTargets    *EffectiveCount
	Counters         []QuotaCounter
	Personal         []Resource
}
