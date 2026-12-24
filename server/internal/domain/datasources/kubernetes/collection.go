package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/store"
)

func (k *kubernetesDS) CollectionStatus(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) (datasources.CollectionStatus, error) {
	helper, err := k.buildHelper(src.ID, connData, src.Data, nil)
	if err != nil {
		return datasources.CollectionStatus{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	return helper.collectionStatus(ctx)
}

func (h *kubeHelper) collectionStatus(ctx context.Context) (datasources.CollectionStatus, error) {
	none := datasources.CollectionStatus{}
	st := h.cacheStore()
	if !h.cacheUsable() {
		return none, errNoMetadataCache
	}
	out := datasources.CollectionStatus{Collector: collectorAbsent, Contexts: []datasources.CollectionContext{}}
	lease, err := st.GetBackgroundLease(ctx, pollerWorkerName, leaseScope(h.params.sourceID))
	switch {
	case err == nil:
		out.Collector = collectorRunning
		if lease.ExpiresAt.Before(time.Now()) {
			out.Collector = collectorStale
		}
		out.Lease = &datasources.CollectorLease{Owner: lease.Owner, RenewedAt: lease.RenewedAt, ExpiresAt: lease.ExpiresAt}
	case !errors.Is(err, store.ErrNotFound):
		return none, err
	}

	states, err := h.currentStates(ctx)
	if err != nil {
		return none, err
	}
	rows, err := st.CountK8sContexts(ctx, h.params.sourceID)
	if err != nil {
		return none, err
	}
	counts := make(map[string]store.K8sContextCounts, len(rows))
	for _, r := range rows {
		counts[r.Context] = r
	}
	names := setKeys(h.allowedContextsSet())
	slices.Sort(names)
	for _, name := range names {
		s, seen := states[name]
		if !seen {
			out.Contexts = append(out.Contexts, datasources.CollectionContext{Context: name, State: datasources.ContextPending})
			continue
		}
		var c store.K8sContextCounts
		if isCollected(s) {
			c = counts[name]
		}
		out.Contexts = append(out.Contexts, datasources.CollectionContext{
			Context: name, State: s.State, SyncedAt: s.SyncedAt, Error: s.Error,
			Namespaces: c.Namespaces, Pods: c.Pods, Containers: c.Containers,
			WatchFailures: s.WatchFailures, WriteFailures: s.WriteFailures, LastEventAt: s.LastEventAt,
		})
	}
	return out, nil
}

func (h *kubeHelper) currentStates(ctx context.Context) (map[string]store.K8sContextState, error) {
	states, err := h.cacheStore().ListK8sContextStates(ctx, h.params.sourceID)
	if err != nil {
		return nil, err
	}
	allowed := h.allowedContextsSet()
	out := make(map[string]store.K8sContextState, len(states))
	for _, s := range states {
		if _, ok := allowed[s.Context]; ok && s.Generation == h.generation {
			out[s.Context] = s
		}
	}
	return out, nil
}

func isCollected(s store.K8sContextState) bool {
	return s.State == store.K8sContextStateReady || s.State == store.K8sContextStateDegraded
}

var collectedPodSorts = []store.K8sPodSort{
	store.K8sPodSortContext, store.K8sPodSortNamespace, store.K8sPodSortPod,
	store.K8sPodSortPhase, store.K8sPodSortNode, store.K8sPodSortWorkload,
}

func (k *kubernetesDS) CollectedPods(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, q datasources.CollectedPodsQuery) (listing.Result[datasources.CollectedPod], error) {
	none := listing.Result[datasources.CollectedPod]{}
	page, err := q.Page.Normalize()
	if err != nil {
		return none, err
	}
	search, err := listing.NormalizeSearch(q.Search)
	if err != nil {
		return none, err
	}
	sort, err := listing.SortKey(q.Sort, collectedPodSorts, store.K8sPodSortContext)
	if err != nil {
		return none, err
	}
	helper, err := k.buildHelper(src.ID, connData, src.Data, nil)
	if err != nil {
		return none, err
	}
	if !helper.cacheUsable() {
		return none, errNoMetadataCache
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	states, err := helper.currentStates(ctx)
	if err != nil {
		return none, err
	}
	contexts := make([]string, 0, len(states))
	for name, s := range states {
		if isCollected(s) {
			contexts = append(contexts, name)
		}
	}
	rows, total, err := helper.cacheStore().ListK8sPodsPage(ctx, store.K8sPodListParams{
		SourceID: src.ID, Contexts: contexts, Search: search,
		Sort: sort, Desc: q.Sort.Desc,
		Window: store.Window{Limit: page.Limit, Offset: page.Offset},
	})
	if err != nil {
		return none, err
	}
	out := listing.Result[datasources.CollectedPod]{Items: make([]datasources.CollectedPod, len(rows)), Total: total}
	for i, r := range rows {
		out.Items[i] = datasources.CollectedPod(r)
	}
	return out, nil
}
