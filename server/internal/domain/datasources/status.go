package datasources

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

const InspectTimeout = 3 * time.Second

type PoolStatus struct {
	Open        bool       `json:"open"`
	InUse       int        `json:"in_use"`
	Idle        int        `json:"idle"`
	MaxOpen     int        `json:"max_open"`
	Queries     int        `json:"queries"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	LastError   string     `json:"last_error"`
	LastErrorAt *time.Time `json:"last_error_at"`
}

type PoolReporter interface {
	PoolStatus(connData json.RawMessage) (PoolStatus, error)
}

type StatusItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
	Warn  bool   `json:"warn,omitempty"`
}

type StatusSeries struct {
	Name string     `json:"name"`
	Data []*float64 `json:"data"`
}

type StatusChart struct {
	Key        string         `json:"key"`
	Title      string         `json:"title"`
	Timestamps []int64        `json:"timestamps"`
	Series     []StatusSeries `json:"series"`
	Stacked    bool           `json:"stacked,omitempty"`
}

type StatusBlock struct {
	Key    string        `json:"key"`
	Title  string        `json:"title"`
	Items  []StatusItem  `json:"items"`
	Charts []StatusChart `json:"charts,omitempty"`
	Error  string        `json:"error,omitempty"`
}

type ConnectionLoad struct {
	RunningQueries int `json:"running_queries"`
	MaxConcurrent  int `json:"max_concurrent"`
}

type InspectTarget struct {
	Source *SourceContext
}

type Inspector interface {
	Inspect(ctx context.Context, connData json.RawMessage, target InspectTarget) ([]StatusBlock, error)
}

type Status struct {
	Kind           string          `json:"kind"`
	Replica        string          `json:"replica"`
	Pool           *PoolStatus     `json:"pool"`
	RunningQueries int             `json:"running_queries"`
	MaxConcurrent  *int            `json:"max_concurrent"`
	Connection     *ConnectionLoad `json:"connection,omitempty"`
	Blocks         []StatusBlock   `json:"blocks"`
}

var replicaName = sync.OnceValue(func() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
})

func CollectStatus(ctx context.Context, kind string, connData json.RawMessage, target InspectTarget) (Status, error) {
	out := Status{Kind: kind, Replica: replicaName(), Blocks: []StatusBlock{}}
	ds, err := Get(kind)
	if err != nil {
		return Status{}, err
	}
	if r, ok := ds.(PoolReporter); ok {
		pool, err := r.PoolStatus(connData)
		if err != nil {
			return Status{}, err
		}
		out.Pool = &pool
	}
	if i, ok := ds.(Inspector); ok {
		blocks, err := i.Inspect(ctx, connData, target)
		if err != nil {
			return Status{}, err
		}
		out.Blocks = blocks
	}
	return out, nil
}

const (
	CollectorRunning = "running"
	CollectorStale   = "stale"
	CollectorAbsent  = "absent"
	CollectorUnknown = "unknown"
)

type ContextIssue struct {
	Context string `json:"context"`
	Error   string `json:"error"`
}

const ContextPending = "pending"

type CollectionStatus struct {
	Collector string              `json:"collector"`
	Lease     *CollectorLease     `json:"lease"`
	Contexts  []CollectionContext `json:"contexts"`
}

type CollectorLease struct {
	Owner     string    `json:"owner"`
	RenewedAt time.Time `json:"renewed_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type CollectionContext struct {
	Context       string     `json:"context"`
	State         string     `json:"state"`
	SyncedAt      *time.Time `json:"synced_at"`
	Error         string     `json:"error,omitempty"`
	Namespaces    int        `json:"namespaces"`
	Pods          int        `json:"pods"`
	Containers    int        `json:"containers"`
	WatchFailures int64      `json:"watch_failures"`
	WriteFailures int64      `json:"write_failures"`
	LastEventAt   *time.Time `json:"last_event_at"`
}

type CollectedPodsQuery struct {
	Search string
	Sort   listing.Sort
	Page   listing.Page
}

type CollectedPod struct {
	Context      string `json:"context"`
	Namespace    string `json:"namespace"`
	Pod          string `json:"pod"`
	Phase        string `json:"phase"`
	Node         string `json:"node"`
	WorkloadKind string `json:"workload_kind"`
	Workload     string `json:"workload"`
}

type MetadataStatus struct {
	Ready           bool           `json:"ready"`
	Collected       bool           `json:"collected"`
	TotalContexts   int            `json:"total_contexts"`
	ReadyContexts   int            `json:"ready_contexts"`
	Pending         []string       `json:"pending"`
	PendingTotal    int            `json:"pending_total"`
	Failed          []ContextIssue `json:"failed"`
	FailedTotal     int            `json:"failed_total"`
	Collector       string         `json:"collector"`
	CollectorSeenAt *time.Time     `json:"collector_seen_at,omitempty"`
}
