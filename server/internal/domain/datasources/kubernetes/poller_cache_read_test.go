package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

// Through testutil so this package lands in the same per-binary database as
// everything else it shares the suite with, instead of building its own DSN
// and quietly writing into whatever TEST_DB_NAME points at.
func cacheTestStore(t *testing.T) store.Store {
	t.Helper()
	return testutil.OpenTestStore(t)
}

func seedCachedSource(t *testing.T, s store.Store, contextState string) int64 {
	t.Helper()
	ctx := context.Background()
	pool := s.(*pgstore.Store).Pool()

	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO sources (kind, slug, name, description, time_column, date_column,
			uniq_column, severity_column, columns, default_chosen_columns,
			support_raw_query, context_columns, conn_id, data)
		VALUES ('kubernetes', $1, $1, '', 't', '', '', '', '{}'::jsonb,
			'[]'::jsonb, FALSE, '{}'::jsonb, NULL, '{}'::jsonb)
		RETURNING id`, testutil.UniqueSlug(t, "k8s-cache")).Scan(&id)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM sources WHERE id = $1`, id)
		_, _ = pool.Exec(context.Background(), `DELETE FROM background_lease WHERE scope = $1`, leaseScope(id))
	})

	require.NoError(t, s.ReplaceK8sContextNamespaces(ctx, id, "ctx-a", []string{"default"}))
	require.NoError(t, s.UpsertK8sPods(ctx, id, "ctx-a", []store.K8sPod{{
		Namespace:   "default",
		Name:        "api-7d9f8b6c4-x2klm",
		Phase:       "Running",
		Node:        "node-1",
		Labels:      json.RawMessage(`{"app":"api"}`),
		Annotations: json.RawMessage(`{}`),
		Containers:  namedContainers("app", "istio-proxy"),
		RowHash:     []byte("h1"),
	}}))
	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: id, Context: "ctx-a", State: contextState,
		Generation: cacheGeneration(t),
	}))
	return id
}

func cacheGeneration(t *testing.T) string {
	t.Helper()
	return scopeGeneration(mustKubeConfig(t).hash, "", "", "", "", "", "")
}

func newCacheHelper(t *testing.T, s store.Store, sourceID int64, scope ...string) *kubeHelper {
	t.Helper()
	if len(scope) == 0 {
		scope = []string{"ctx-a:*:*:*"}
	}
	h, err := newKubeHelper(mustKubeConfig(t), helperParams{
		maxConcurrent: 4,
		selectedScope: scope,
		sourceID:      sourceID,
		metadataCache: s,
	})
	require.NoError(t, err)
	return h
}

func TestMatch_ColdContextIsNotReady(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateSyncing)

	h := newCacheHelper(t, s, id)

	err := h.metadataReadyErr(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "not ready")
	require.Contains(t, err.Error(), "ctx-a")
	require.Empty(t, h.errs, "no live listing should have been attempted")
}

func TestMatch_ReadyContextHasNoPendingError(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	h := newCacheHelper(t, s, id)
	require.NoError(t, h.metadataReadyErr(context.Background()))
}

func TestMatchPodContainers_ResolvesStreamsFromCache(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	rows, summary, err := newCacheHelper(t, s, id).matchPodContainers(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, 1, summary.Pods)
	require.Equal(t, 2, summary.Containers)
	require.Len(t, rows, 2)
	require.Equal(t, "api-7d9f8b6c4-x2klm", rows[0].Pod)
	require.Equal(t, []string{"app", "istio-proxy"}, []string{rows[0].Container, rows[1].Container})
}

func TestMatchPodContainers_ContainerScopeKeepsPod(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	h := newCacheHelper(t, s, id, "ctx-a:*:*:app")
	_, summary, err := h.matchPodContainers(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, 1, summary.Pods, "selecting one container must not drop its pod")
	require.Equal(t, 1, summary.Containers, "but it must drop the sidecar's stream")
}

func TestCollectRows_RefusesAboveMaxStreams(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	SetMetadataCache(s)
	t.Cleanup(func() { SetMetadataCache(nil) })

	connData, err := json.Marshal(map[string]any{"kubeconfig": cacheKubeconfig})
	require.NoError(t, err)

	call := func(ctx context.Context, maxStreams int) error {
		srcData, err := json.Marshal(map[string]any{"max_streams": maxStreams})
		require.NoError(t, err)
		k := &kubernetesDS{}
		_, _, _, fieldErrs, err := k.collectRows(
			ctx,
			datasources.SourceContext{ID: id, Kind: "kubernetes", Data: srcData},
			connData,
			datasources.ReadInput{
				Range:          datasources.TimeRange{From: time.Now().Add(-5 * time.Minute), To: time.Now()},
				Columns:        "time, body",
				Limit:          10,
				ContextColumns: map[string]any{"scope": []any{"ctx-a:*:*:*"}},
			},
		)
		require.Nil(t, fieldErrs)
		return err
	}

	err = call(context.Background(), 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "2 streams")
	require.Contains(t, err.Error(), "limit of 1")

	deadline, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := call(deadline, 2); err != nil {
		require.NotContains(t, err.Error(), "limit of")
	}
}

func TestMetadataStatus_ReportsPendingAndFailedContexts(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: id, Context: "ctx-b", State: store.K8sContextStateError,
		Error: "connection refused", Generation: cacheGeneration(t),
	}))

	h, err := newKubeHelper(mustKubeConfig(t), helperParams{
		maxConcurrent: 4,
		selectedScope: []string{"ctx-a:*:*:*", "ctx-b:*:*:*", "ctx-c:*:*:*"},
		sourceID:      id,
		metadataCache: s,
	})
	require.NoError(t, err)

	st := h.metadataStatus(ctx)
	require.True(t, st.Collected)
	require.False(t, st.Ready, "a context with no state yet keeps the source unready")
	require.Equal(t, 3, st.TotalContexts)
	require.Equal(t, 1, st.ReadyContexts)
	require.Equal(t, []string{"ctx-c"}, st.Pending)
	require.Equal(t, 1, st.FailedTotal)
	require.Equal(t, "connection refused", st.Failed[0].Error)
}

func TestMetadataStatus_NoSourceReportsReady(t *testing.T) {
	h, err := newKubeHelper(mustKubeConfig(t), helperParams{
		maxConcurrent: 4,
		selectedScope: []string{"ctx-a:*:*:*"},
	})
	require.NoError(t, err)

	st := h.metadataStatus(context.Background())
	require.False(t, st.Collected)
	require.True(t, st.Ready)
}

const cacheKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: c1
  cluster:
    server: https://1.2.3.4
contexts:
- name: ctx-a
  context:
    cluster: c1
    user: u1
- name: ctx-b
  context:
    cluster: c1
    user: u1
- name: ctx-c
  context:
    cluster: c1
    user: u1
users:
- name: u1
  user: {}
`

func mustKubeConfig(t *testing.T) *kubeConfig {
	t.Helper()
	cfg, err := newKubeConfig([]byte(cacheKubeconfig))
	require.NoError(t, err)
	return cfg
}

func TestMatch_RowsFromAnotherScopeAreNotServed(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: id, Context: "ctx-a", State: store.K8sContextStateReady,
		Generation: "written-under-a-wider-scope",
	}))

	h := newCacheHelper(t, s, id)

	err := h.metadataReadyErr(ctx)
	require.Error(t, err, "rows collected under another scope must not read as ready")
	require.Contains(t, err.Error(), "ctx-a")

	require.Empty(t, h.getNamespaces(ctx)["ctx-a"],
		"a namespace the current scope may exclude must not be served from the old cache")

	rows, summary, err := h.matchPodContainers(ctx, 0)
	require.NoError(t, err)
	require.Empty(t, rows, "pods collected under another scope must not be selectable as streams")
	require.Equal(t, 0, summary.Containers)

	st := h.metadataStatus(ctx)
	require.False(t, st.Ready)
	require.Equal(t, []string{"ctx-a"}, st.Pending,
		"the operator must see the context as uncollected, not as ready")
}

func TestMatch_NarrowedSelectorsChangeTheGeneration(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	h, err := newKubeHelper(mustKubeConfig(t), helperParams{
		maxConcurrent:    4,
		selectedScope:    []string{"ctx-a:*:*:*"},
		podFieldSelector: "metadata.name=only-this-one",
		sourceID:         id,
		metadataCache:    s,
	})
	require.NoError(t, err)

	require.Error(t, h.metadataReadyErr(ctx),
		"a pod selector the collector has not applied yet must invalidate the cache")

	rows, _, err := h.matchPodContainers(ctx, 0)
	require.NoError(t, err)
	require.Empty(t, rows)
}

// The kubeconfig points at an address nothing answers on, so every stream this
// scope resolves to fails to read. That used to be indistinguishable from a
// time window with no logs in it: no rows, no message, no error.
func TestCollectRows_FailedReadsAreNotAnEmptyResult(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	SetMetadataCache(s)
	t.Cleanup(func() { SetMetadataCache(nil) })

	connData, err := json.Marshal(map[string]any{"kubeconfig": cacheKubeconfig})
	require.NoError(t, err)
	srcData, err := json.Marshal(map[string]any{"max_streams": 10})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	k := &kubernetesDS{}
	rows, _, msg, fieldErrs, err := k.collectRows(
		ctx,
		datasources.SourceContext{ID: id, Kind: "kubernetes", Data: srcData},
		connData,
		datasources.ReadInput{
			Range:          datasources.TimeRange{From: time.Now().Add(-5 * time.Minute), To: time.Now()},
			Columns:        "time, body",
			Limit:          10,
			ContextColumns: map[string]any{"scope": []any{"ctx-a:*:*:*"}},
		},
	)
	require.Nil(t, fieldErrs)
	require.Error(t, err, "a query whose every stream failed must not report success")
	require.Contains(t, err.Error(), "streams")
	require.Empty(t, rows)
	require.Empty(t, msg)
}

// The fallback to a terminated container's previous instance used to swallow
// whatever it got back, so a timeout reading those logs was indistinguishable
// from the container having none -- while the ordinary "there is no previous
// instance" answer has to stay silent, or every terminated pod that never
// restarted would be reported as unreadable.
func TestNoPreviousContainer_TellsTheExpectedAnswerFromAFailure(t *testing.T) {
	pods := schema.GroupResource{Resource: "pods"}

	expected := []error{
		apierrors.NewBadRequest(`previous terminated container "app" in pod "api-1" not found`),
		apierrors.NewNotFound(pods, "api-1"),
	}
	for _, err := range expected {
		require.True(t, noPreviousContainer(err),
			"%v is the API saying there is nothing to read, not a failure", err)
	}

	failures := []error{
		context.DeadlineExceeded,
		context.Canceled,
		apierrors.NewInternalError(errors.New("kubelet unreachable")),
		apierrors.NewForbidden(pods, "api-1", errors.New("pods/log is forbidden")),
		apierrors.NewTimeoutError("request timed out", 1),
		errors.New("dial tcp 10.0.0.1:443: connect: connection refused"),
	}
	for _, err := range failures {
		require.False(t, noPreviousContainer(err),
			"%v is a read that failed and must be reported", err)
	}
}

func TestMetadataKeys_LabelsComeFromTheCachedPods(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	prev := getMetadataCache()
	SetMetadataCache(s)
	t.Cleanup(func() { SetMetadataCache(prev) })

	ds := New().(*kubernetesDS)
	require.True(t, ds.KeysFromMetadata("labels"))
	require.True(t, ds.KeysFromMetadata("annotations"))
	require.False(t, ds.KeysFromMetadata("body"))

	connData, err := json.Marshal(map[string]any{"kubeconfig": cacheKubeconfig})
	require.NoError(t, err)
	src := datasources.SourceContext{ID: id, Data: json.RawMessage(`{}`)}
	keys, truncated, err := ds.MetadataKeys(context.Background(), src, connData, "labels", map[string]any{"scope": "ctx-a:*:*:*"})
	require.NoError(t, err)
	require.False(t, truncated)
	require.Equal(t, []string{"app"}, keys)

	keys, _, err = ds.MetadataKeys(context.Background(), src, connData, "annotations", map[string]any{"scope": "ctx-a:*:*:*"})
	require.NoError(t, err)
	require.Empty(t, keys)
}
