package store

import (
	"encoding/json"
	"time"
)

const (
	K8sContextStateCold     = "cold"
	K8sContextStateSyncing  = "syncing"
	K8sContextStateReady    = "ready"
	K8sContextStateDegraded = "degraded"
	K8sContextStateError    = "error"
)

type K8sPod struct {
	Namespace    string          `db:"namespace"`
	Name         string          `db:"name"`
	Phase        string          `db:"phase"`
	Node         string          `db:"node"`
	StartedAt    *time.Time      `db:"started_at"`
	Labels       json.RawMessage `db:"labels"`
	Annotations  json.RawMessage `db:"annotations"`
	RowHash      []byte          `db:"row_hash"`
	Containers   []K8sContainer  `db:"-"`
	WorkloadKind *string         `db:"workload_kind"`
	WorkloadName *string         `db:"workload_name"`
}

const (
	K8sContainerWaiting  = "waiting"
	K8sContainerRunning  = "running"
	K8sContainerFinished = "finished"
)

type K8sContainer struct {
	Name               string
	State              string
	FinishedAt         *time.Time
	PreviousFinishedAt *time.Time
}

type K8sPodKey struct {
	Namespace string `db:"namespace"`
	Name      string `db:"name"`
}

// How many scope rows a single discovery query returns. It lives here rather
// than with the PostgreSQL implementation because callers use it to tell
// whether a result was truncated, and reaching into a concrete storage
// package for that made the domain depend on which database is underneath.
const K8sScopeRowLimit = 5000

type K8sContextState struct {
	SourceID int64      `db:"source_id"`
	Context  string     `db:"context"`
	State    string     `db:"state"`
	SyncedAt *time.Time `db:"synced_at"`
	Error    string     `db:"error"`

	// Fingerprint of the configuration that produced this context's cached
	// rows: the kubeconfig hash and every selector. A collector starting on a
	// source compares it with the current one to tell whether what is cached
	// was collected under a configuration that no longer applies.
	Generation string `db:"generation"`

	WatchFailures int64      `db:"watch_failures"`
	WriteFailures int64      `db:"write_failures"`
	LastEventAt   *time.Time `db:"last_event_at"`
}

type K8sCollectorCounters struct {
	WatchFailures int64
	WriteFailures int64
	LastEventAt   *time.Time
}

type K8sContextCounts struct {
	Context    string `db:"context"`
	Namespaces int    `db:"namespaces"`
	Pods       int    `db:"pods"`
	Containers int    `db:"containers"`
}

type K8sPodSort string

const (
	K8sPodSortContext   K8sPodSort = "context"
	K8sPodSortNamespace K8sPodSort = "namespace"
	K8sPodSortPod       K8sPodSort = "pod"
	K8sPodSortPhase     K8sPodSort = "phase"
	K8sPodSortNode      K8sPodSort = "node"
	K8sPodSortWorkload  K8sPodSort = "workload"
)

type K8sPodListParams struct {
	SourceID int64
	Contexts []string
	Search   string
	Sort     K8sPodSort
	Desc     bool
	Window   Window
}

type K8sPodListRow struct {
	Context      string `db:"context"`
	Namespace    string `db:"namespace"`
	Pod          string `db:"pod"`
	Phase        string `db:"phase"`
	Node         string `db:"node"`
	WorkloadKind string `db:"workload_kind"`
	Workload     string `db:"workload"`
}

type K8sNamespaceRecord struct {
	Context string `db:"context"`
	Name    string `db:"name"`
}

type K8sPodContainer struct {
	Context      string          `db:"context"`
	Namespace    string          `db:"namespace"`
	Pod          string          `db:"pod"`
	Container    string          `db:"container"`
	Phase        string          `db:"phase"`
	Node         string          `db:"node"`
	Labels       json.RawMessage `db:"labels"`
	Annotations  json.RawMessage `db:"annotations"`
	WorkloadKind *string         `db:"workload_kind"`
	WorkloadName *string         `db:"workload_name"`

	State              string     `db:"state"`
	FinishedAt         *time.Time `db:"finished_at"`
	PreviousFinishedAt *time.Time `db:"previous_finished_at"`
}

type K8sMatchSummary struct {
	Pods       int `db:"pods"`
	Containers int `db:"containers"`
}

type K8sScopePath struct {
	Context   string
	Namespace string
	Workload  string
	Container string
}

type K8sScopeRow struct {
	Context        string   `db:"context"`
	Namespace      string   `db:"namespace"`
	WorkloadKind   *string  `db:"workload_kind"`
	WorkloadName   *string  `db:"workload_name"`
	Pods           int      `db:"pods"`
	Containers     int      `db:"containers"`
	ContainerNames []string `db:"container_names"`
}

type K8sScopeLevel int

const (
	K8sScopeWorkload K8sScopeLevel = iota
	K8sScopeNamespace
	K8sScopeContext
)

type K8sMatchParams struct {
	SourceID   int64
	Contexts   []string
	ScopePaths []K8sScopePath
	FilterSQL  string
	Limit      int
	Offset     int
}
