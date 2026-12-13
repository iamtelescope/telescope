package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

var (
	metadataCacheMu sync.RWMutex
	metadataCache   store.Store
)

func SetMetadataCache(s store.Store) {
	metadataCacheMu.Lock()
	defer metadataCacheMu.Unlock()
	metadataCache = s
}

func getMetadataCache() store.Store {
	metadataCacheMu.RLock()
	defer metadataCacheMu.RUnlock()
	return metadataCache
}

func (h *kubeHelper) cacheUsable() bool {
	return h.cacheStore() != nil && h.params.sourceID != 0
}

func (h *kubeHelper) cacheStore() store.Store {
	if h.params.metadataCache != nil {
		return h.params.metadataCache
	}
	return getMetadataCache()
}

// Rows collected under a configuration that no longer applies stay in the
// cache until the collector notices and purges them, and a stopped collector
// never notices. Narrowing a source's scope has to take effect on the read
// side too, so a context counts as collected only while its rows were written
// under the scope being asked about. Everything else reads as not collected
// yet, which is the answer that withholds the rows.
func (h *kubeHelper) syncedContexts(ctx context.Context) map[string]struct{} {
	st := h.cacheStore()
	if st == nil {
		return nil
	}
	states, err := st.ListK8sContextStates(ctx, h.params.sourceID)
	if err != nil {
		h.storeError("cache_context_state", err.Error())
		return nil
	}
	out := map[string]struct{}{}
	for _, s := range states {
		if s.Generation != h.generation {
			continue
		}
		if s.State == store.K8sContextStateReady || s.State == store.K8sContextStateDegraded {
			out[s.Context] = struct{}{}
		}
	}
	return out
}

func (h *kubeHelper) syncedContextsCached(ctx context.Context) map[string]struct{} {
	h.syncedOnce.Do(func() {
		h.syncedSet = h.syncedContexts(ctx)
	})
	return h.syncedSet
}

func (h *kubeHelper) readyContexts(ctx context.Context, ctxSet map[string]struct{}) map[string]struct{} {
	synced := h.syncedContextsCached(ctx)
	out := map[string]struct{}{}
	for name := range ctxSet {
		if _, ok := synced[name]; ok {
			out[name] = struct{}{}
		}
	}
	return out
}

func (h *kubeHelper) pendingContexts(ctx context.Context, ctxSet map[string]struct{}) []string {
	if !h.cacheUsable() {
		return nil
	}
	synced := h.syncedContextsCached(ctx)
	var out []string
	for name := range ctxSet {
		if _, ok := synced[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func setKeys(in map[string]struct{}) []string {
	out := make([]string, 0, len(in))
	for k := range in {
		out = append(out, k)
	}
	return out
}

func (h *kubeHelper) namespacesFromCache(ctx context.Context, contexts map[string]struct{}) map[string][]string {
	if len(contexts) == 0 {
		return map[string][]string{}
	}
	st := h.cacheStore()
	rows, err := st.ListK8sNamespaces(ctx, h.params.sourceID, setKeys(contexts))
	if err != nil {
		h.storeError("cache_get_namespaces", err.Error())
		return nil
	}
	out := map[string][]string{}
	for name := range contexts {
		out[name] = []string{}
	}
	for _, r := range rows {
		out[r.Context] = append(out[r.Context], r.Name)
	}
	return out
}

func decodeStringMap(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func errMetadataNotReady(pending []string) error {
	if len(pending) == 1 {
		return fmt.Errorf("Kubernetes metadata for context %q is still being collected; this source is not ready yet", pending[0])
	}
	return fmt.Errorf("Kubernetes metadata for %d contexts is still being collected (%s); this source is not ready yet",
		len(pending), strings.Join(pending, ", "))
}

func (h *kubeHelper) metadataReadyErr(ctx context.Context) error {
	if pending := h.pendingContexts(ctx, h.scopedContexts()); len(pending) > 0 {
		return errMetadataNotReady(pending)
	}
	return nil
}

var errNoMetadataCache = errors.New("Kubernetes metadata cache is not available for this source")

const metadataStatusListCap = 20

type contextIssue struct {
	Context string `json:"context"`
	Error   string `json:"error"`
}

const (
	collectorRunning = "running"
	collectorStale   = "stale"
	collectorAbsent  = "absent"

	// The lease could not be read, so nothing is known about the collector.
	// Reporting it as running was the reassuring answer during exactly the
	// incident this status exists to describe.
	collectorUnknown = "unknown"
)

type metadataStatus struct {
	Ready           bool           `json:"ready"`
	Collected       bool           `json:"collected"`
	TotalContexts   int            `json:"total_contexts"`
	ReadyContexts   int            `json:"ready_contexts"`
	Pending         []string       `json:"pending"`
	PendingTotal    int            `json:"pending_total"`
	Failed          []contextIssue `json:"failed"`
	FailedTotal     int            `json:"failed_total"`
	Collector       string         `json:"collector"`
	CollectorSeenAt *time.Time     `json:"collector_seen_at,omitempty"`
}

func (h *kubeHelper) collectorState(ctx context.Context, st store.Store) (string, *time.Time) {
	lease, err := st.GetBackgroundLease(ctx, pollerWorkerName, leaseScope(h.params.sourceID))
	if errors.Is(err, store.ErrNotFound) {
		return collectorAbsent, nil
	}
	if err != nil {
		h.storeError("collector_lease", err.Error())
		return collectorUnknown, nil
	}
	seen := lease.RenewedAt
	if lease.ExpiresAt.Before(time.Now()) {
		return collectorStale, &seen
	}
	return collectorRunning, &seen
}

func (h *kubeHelper) metadataStatus(ctx context.Context) metadataStatus {
	ctxSet := h.scopedContexts()
	out := metadataStatus{
		Collected:     h.cacheUsable(),
		TotalContexts: len(ctxSet),
		Pending:       []string{},
		Failed:        []contextIssue{},
	}
	if !out.Collected {
		// Two different situations used to share this answer. A query not tied
		// to a saved source has nothing to collect, so ready is right for it.
		// A saved source in a process with no metadata store is a wiring
		// problem, and answering "ready" there told the operator the one thing
		// that could not be true.
		if h.params.sourceID != 0 && h.cacheStore() == nil {
			out.Collector = collectorUnknown
			return out
		}
		out.Ready = true
		out.ReadyContexts = len(ctxSet)
		return out
	}

	st := h.cacheStore()
	out.Collector, out.CollectorSeenAt = h.collectorState(ctx, st)

	states, err := st.ListK8sContextStates(ctx, h.params.sourceID)
	if err != nil {
		h.storeError("cache_context_state", err.Error())
		return out
	}
	byContext := make(map[string]store.K8sContextState, len(states))
	for _, s := range states {
		if s.Generation != h.generation {
			continue
		}
		byContext[s.Context] = s
	}

	pending := make([]string, 0, len(ctxSet))
	for name := range ctxSet {
		s, seen := byContext[name]
		switch {
		case seen && (s.State == store.K8sContextStateReady || s.State == store.K8sContextStateDegraded):
			out.ReadyContexts++
		case seen && s.State == store.K8sContextStateError:
			out.FailedTotal++
			if len(out.Failed) < metadataStatusListCap {
				out.Failed = append(out.Failed, contextIssue{Context: name, Error: s.Error})
			}
		default:
			pending = append(pending, name)
		}
	}
	sort.Strings(pending)
	sort.Slice(out.Failed, func(i, j int) bool { return out.Failed[i].Context < out.Failed[j].Context })

	out.PendingTotal = len(pending)
	if len(pending) > metadataStatusListCap {
		pending = pending[:metadataStatusListCap]
	}
	out.Pending = pending
	out.Ready = out.PendingTotal == 0
	return out
}

func (h *kubeHelper) matchPodContainers(ctx context.Context, limit int) ([]store.K8sPodContainer, store.K8sMatchSummary, error) {
	return h.matchPodContainersPage(ctx, 0, limit)
}

func (h *kubeHelper) matchPodContainersPage(ctx context.Context, offset, limit int) ([]store.K8sPodContainer, store.K8sMatchSummary, error) {
	st := h.cacheStore()
	if st == nil || h.params.sourceID == 0 {
		return nil, store.K8sMatchSummary{}, errNoMetadataCache
	}

	params, ok := h.matchParams(ctx)
	if !ok {
		return nil, store.K8sMatchSummary{}, nil
	}
	params.Limit = limit
	params.Offset = offset
	return st.MatchK8sPodContainers(ctx, params)
}

func groupByContext(rows []store.K8sPodContainer) map[string][]store.K8sPodContainer {
	out := map[string][]store.K8sPodContainer{}
	for _, r := range rows {
		out[r.Context] = append(out[r.Context], r)
	}
	return out
}

const jsonKeyLimit = 500

func (h *kubeHelper) jsonKeys(ctx context.Context, column string) ([]string, error) {
	identifier, ok := map[string]string{
		"labels":      "p.labels",
		"annotations": "p.annotations",
	}[column]
	if !ok {
		return nil, nil
	}
	st := h.cacheStore()
	if st == nil || h.params.sourceID == 0 {
		return nil, errNoMetadataCache
	}
	params, ok := h.matchParams(ctx)
	if !ok {
		return nil, nil
	}
	return st.DistinctK8sJSONKeys(ctx, params, identifier, "", jsonKeyLimit)
}

// An empty context list is "every context of this source" to the query, so a
// caller that finds nothing collected must not reach the store at all.
func (h *kubeHelper) matchParams(ctx context.Context) (store.K8sMatchParams, bool) {
	contexts := setKeys(h.readyContexts(ctx, h.allowedContextsSet()))
	if len(contexts) == 0 {
		return store.K8sMatchParams{}, false
	}
	return store.K8sMatchParams{
		SourceID:   h.params.sourceID,
		Contexts:   contexts,
		ScopePaths: h.scopePaths,
		FilterSQL:  h.containerFilterSQL,
	}, true
}

func (h *kubeHelper) scopeRows(ctx context.Context) (scopeTree, error) {
	st := h.cacheStore()
	if st == nil || h.params.sourceID == 0 {
		return scopeTree{}, errNoMetadataCache
	}

	params, ok := h.matchParams(ctx)
	if !ok {
		return scopeTree{}, nil
	}
	params.ScopePaths = nil

	rows, err := st.K8sScopeRows(ctx, params)
	if err != nil {
		return scopeTree{}, err
	}

	out := scopeTree{Rows: make([]scopeRow, 0, len(rows))}
	for _, r := range rows {
		out.Rows = append(out.Rows, scopeRow{
			Context:        r.Context,
			Namespace:      r.Namespace,
			WorkloadKind:   derefOrEmpty(r.WorkloadKind),
			WorkloadName:   derefOrEmpty(r.WorkloadName),
			Pods:           r.Pods,
			Containers:     r.Containers,
			ContainerNames: r.ContainerNames,
		})
	}
	out.Truncated = len(rows) == store.K8sScopeRowLimit
	return out, nil
}

const scopeAny = "*"

func parseScopePaths(tokens []string) []store.K8sScopePath {
	out := make([]store.K8sScopePath, 0, len(tokens))
	for _, token := range tokens {
		parts := strings.Split(token, ":")
		if len(parts) < 4 {
			continue
		}
		tail := len(parts)
		out = append(out, store.K8sScopePath{
			Context:   strings.Join(parts[:tail-3], ":"),
			Namespace: parts[tail-3],
			Workload:  parts[tail-2],
			Container: parts[tail-1],
		})
	}
	return out
}
