package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/store"
)

type countingPodStore struct {
	flakyPodStore
	failCounters int
	added        []store.K8sCollectorCounters
}

func (f *countingPodStore) WithLease(_ context.Context, _ store.LeaseFence, fn func(store.Store) error) error {
	return fn(f)
}

func (f *countingPodStore) AddK8sContextCounters(_ context.Context, _ int64, _ string, c store.K8sCollectorCounters) error {
	if f.failCounters > 0 {
		f.failCounters--
		return errors.New("database unavailable")
	}
	f.added = append(f.added, c)
	return nil
}

func TestPodWriter_CountersAreWrittenOnce(t *testing.T) {
	st := &countingPodStore{}
	w := newPodWriter(context.Background(), st, store.LeaseFence{}, 1, "ctx-a", func() {})
	w.stats = &pollStats{}

	require.NoError(t, w.flush())
	assert.Empty(t, st.added, "nothing happened, so nothing is written")

	w.stats.watchFailed()
	w.stats.watchFailed()
	w.stats.writeFailed()
	require.NoError(t, w.flush(), "failures are written even when no pod changed")
	require.NoError(t, w.flush())
	assert.Equal(t, []store.K8sCollectorCounters{{WatchFailures: 2, WriteFailures: 1}}, st.added)

	require.NoError(t, w.Add(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "api-1"}}))
	require.NoError(t, w.flush())
	require.Len(t, st.added, 2)
	require.NotNil(t, st.added[1].LastEventAt)
	assert.WithinDuration(t, time.Now(), *st.added[1].LastEventAt, time.Minute)
}

func TestPodWriter_CountersSurviveAFailedFlush(t *testing.T) {
	st := &countingPodStore{failCounters: 1}
	w := newPodWriter(context.Background(), st, store.LeaseFence{}, 1, "ctx-a", func() {})
	w.stats = &pollStats{}
	w.stats.watchFailed()

	require.Error(t, w.flush())
	w.stats.writeFailed()
	require.NoError(t, w.flush())
	assert.Equal(t, []store.K8sCollectorCounters{{WatchFailures: 1, WriteFailures: 1}}, st.added)
}

func collectionFixture(t *testing.T) (store.Store, *kubernetesDS, datasources.SourceContext, json.RawMessage) {
	t.Helper()
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	prev := getMetadataCache()
	SetMetadataCache(s)
	t.Cleanup(func() { SetMetadataCache(prev) })
	connData, err := json.Marshal(map[string]any{"kubeconfig": cacheKubeconfig})
	require.NoError(t, err)
	return s, New().(*kubernetesDS), datasources.SourceContext{ID: id, Data: json.RawMessage(`{}`)}, connData
}

func TestCollectionStatus_EveryAllowedContextHasARow(t *testing.T) {
	s, ds, src, connData := collectionFixture(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)

	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: src.ID, Context: "ctx-b", State: store.K8sContextStateError,
		Error: "connection refused", Generation: cacheGeneration(t),
	}))
	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: src.ID, Context: "ctx-c", State: store.K8sContextStateReady, Generation: "an older configuration",
	}))
	require.NoError(t, s.AddK8sContextCounters(ctx, src.ID, "ctx-a", store.K8sCollectorCounters{WatchFailures: 2, LastEventAt: &at}))
	earlier := at.Add(-time.Hour)
	require.NoError(t, s.AddK8sContextCounters(ctx, src.ID, "ctx-a", store.K8sCollectorCounters{WatchFailures: 1, WriteFailures: 4, LastEventAt: &earlier}))

	got, err := ds.CollectionStatus(ctx, src, connData)
	require.NoError(t, err)
	assert.Equal(t, collectorAbsent, got.Collector)
	assert.Nil(t, got.Lease)
	require.Len(t, got.Contexts, 3)

	a := got.Contexts[0]
	assert.Equal(t, "ctx-a", a.Context)
	assert.Equal(t, []int{1, 1, 2}, []int{a.Namespaces, a.Pods, a.Containers})
	assert.Equal(t, []int64{3, 4}, []int64{a.WatchFailures, a.WriteFailures}, "the counters add up")
	require.NotNil(t, a.LastEventAt)
	assert.True(t, a.LastEventAt.Equal(at), "an older event does not move the time back")

	assert.Equal(t, store.K8sContextStateError, got.Contexts[1].State)
	assert.Equal(t, "connection refused", got.Contexts[1].Error)
	assert.Equal(t, datasources.CollectionContext{Context: "ctx-c", State: datasources.ContextPending}, got.Contexts[2],
		"what was collected under another configuration is not shown as collected")
}

func TestCollectionStatus_NamesTheLeaseHolder(t *testing.T) {
	s, ds, src, connData := collectionFixture(t)
	ctx := context.Background()
	_, ok, err := s.AcquireBackgroundLease(ctx, pollerWorkerName, leaseScope(src.ID), "instance-1", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	got, err := ds.CollectionStatus(ctx, src, connData)
	require.NoError(t, err)
	assert.Equal(t, collectorRunning, got.Collector)
	require.NotNil(t, got.Lease)
	assert.Equal(t, "instance-1", got.Lease.Owner)
	assert.True(t, got.Lease.ExpiresAt.After(got.Lease.RenewedAt))
}

func TestCollectionStatus_CountersSurviveAStateChange(t *testing.T) {
	s, ds, src, connData := collectionFixture(t)
	ctx := context.Background()
	require.NoError(t, s.AddK8sContextCounters(ctx, src.ID, "ctx-a", store.K8sCollectorCounters{WatchFailures: 5}))
	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: src.ID, Context: "ctx-a", State: store.K8sContextStateError, Error: "gone", Generation: cacheGeneration(t),
	}))
	got, err := ds.CollectionStatus(ctx, src, connData)
	require.NoError(t, err)
	assert.EqualValues(t, 5, got.Contexts[0].WatchFailures)
}

func TestCollectedPods_SearchSortAndPages(t *testing.T) {
	s, ds, src, connData := collectionFixture(t)
	ctx := context.Background()
	kind, name := "Deployment", "billing"
	require.NoError(t, s.ReplaceK8sContextNamespaces(ctx, src.ID, "ctx-a", []string{"default", "payments"}))
	require.NoError(t, s.UpsertK8sPods(ctx, src.ID, "ctx-a", []store.K8sPod{
		{Namespace: "payments", Name: "billing-1", Phase: "Pending", Node: "node-2", Labels: json.RawMessage(`{}`), Annotations: json.RawMessage(`{}`),
			WorkloadKind: &kind, WorkloadName: &name, RowHash: []byte("b1")},
		{Namespace: "not-collected", Name: "hidden", Phase: "Running", Labels: json.RawMessage(`{}`), Annotations: json.RawMessage(`{}`), RowHash: []byte("h")},
	}))
	require.NoError(t, s.ReplaceK8sContextNamespaces(ctx, src.ID, "ctx-c", []string{"default"}))
	require.NoError(t, s.UpsertK8sPods(ctx, src.ID, "ctx-c", []store.K8sPod{
		{Namespace: "default", Name: "stale", Phase: "Running", Labels: json.RawMessage(`{}`), Annotations: json.RawMessage(`{}`), RowHash: []byte("s")},
	}))
	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: src.ID, Context: "ctx-c", State: store.K8sContextStateReady, Generation: "an older configuration",
	}))

	pods := func(q datasources.CollectedPodsQuery) ([]string, int) {
		t.Helper()
		got, err := ds.CollectedPods(ctx, src, connData, q)
		require.NoError(t, err)
		names := make([]string, len(got.Items))
		for i, p := range got.Items {
			names[i] = p.Pod
		}
		return names, got.Total
	}

	names, total := pods(datasources.CollectedPodsQuery{})
	assert.Equal(t, []string{"api-7d9f8b6c4-x2klm", "billing-1"}, names)
	assert.Equal(t, 2, total)

	names, total = pods(datasources.CollectedPodsQuery{Sort: listing.Sort{Key: "pod", Desc: true}, Page: listing.Page{Limit: 1}})
	assert.Equal(t, []string{"billing-1"}, names)
	assert.Equal(t, 2, total)

	for _, search := range []string{"billing", "PENDING", "node-2", "payments"} {
		names, _ = pods(datasources.CollectedPodsQuery{Search: search})
		assert.Equal(t, []string{"billing-1"}, names, search)
	}

	got, err := ds.CollectedPods(ctx, src, connData, datasources.CollectedPodsQuery{Search: "billing"})
	require.NoError(t, err)
	assert.Equal(t, datasources.CollectedPod{Context: "ctx-a", Namespace: "payments", Pod: "billing-1", Phase: "Pending",
		Node: "node-2", WorkloadKind: kind, Workload: name}, got.Items[0])

	_, err = ds.CollectedPods(ctx, src, connData, datasources.CollectedPodsQuery{Sort: listing.Sort{Key: "labels"}})
	var invalid *listing.InvalidError
	require.ErrorAs(t, err, &invalid)
}

func TestCollectedPods_AreHiddenWhileAContextIsNotCollected(t *testing.T) {
	s, ds, src, connData := collectionFixture(t)
	ctx := context.Background()
	for state, shown := range map[string]bool{
		store.K8sContextStateReady: true, store.K8sContextStateDegraded: true,
		store.K8sContextStateSyncing: false, store.K8sContextStateError: false,
	} {
		require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
			SourceID: src.ID, Context: "ctx-a", State: state, Generation: cacheGeneration(t),
		}))
		want := map[bool][]int{true: {1, 1, 2}, false: {0, 0, 0}}[shown]
		got, err := ds.CollectedPods(ctx, src, connData, datasources.CollectedPodsQuery{})
		require.NoError(t, err)
		assert.Equal(t, want[1], got.Total, state)
		status, err := ds.CollectionStatus(ctx, src, connData)
		require.NoError(t, err)
		a := status.Contexts[0]
		assert.Equal(t, state, a.State)
		assert.Equal(t, want, []int{a.Namespaces, a.Pods, a.Containers}, "%s: a pod that may be outside the filter is not counted", state)
	}
}
