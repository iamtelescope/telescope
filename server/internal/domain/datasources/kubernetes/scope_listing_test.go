package kubernetes

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

func TestListScope_LevelsFilterAndPages(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	prev := getMetadataCache()
	SetMetadataCache(s)
	t.Cleanup(func() { SetMetadataCache(prev) })

	deployment, name := "Deployment", "billing"
	require.NoError(t, s.ReplaceK8sContextNamespaces(ctx, id, "ctx-a", []string{"default", "payments"}))
	require.NoError(t, s.UpsertK8sPods(ctx, id, "ctx-a", []store.K8sPod{
		{Namespace: "payments", Name: "billing-1", Phase: "Running", Labels: json.RawMessage(`{"app":"billing"}`), Annotations: json.RawMessage(`{}`),
			WorkloadKind: &deployment, WorkloadName: &name, Containers: namedContainers("app", "proxy"), RowHash: []byte("b1")},
		{Namespace: "payments", Name: "billing-2", Phase: "Running", Labels: json.RawMessage(`{"app":"billing"}`), Annotations: json.RawMessage(`{}`),
			WorkloadKind: &deployment, WorkloadName: &name, Containers: namedContainers("app", "proxy"), RowHash: []byte("b2")},
	}))

	connData, err := json.Marshal(map[string]any{"kubeconfig": cacheKubeconfig})
	require.NoError(t, err)
	ds := New().(*kubernetesDS)
	src := datasources.SourceContext{ID: id, Data: json.RawMessage(`{}`)}
	list := func(q datasources.ScopeListQuery) datasources.ScopeList {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 10
		}
		got, fe, err := ds.ListScope(ctx, src, connData, q)
		require.NoError(t, err)
		require.Empty(t, fe)
		return got
	}

	got := list(datasources.ScopeListQuery{Level: datasources.ScopeLevelContext})
	require.Equal(t, []datasources.ScopeEntry{{Path: "ctx-a:*:*:*", Context: "ctx-a", Pods: 3, Containers: 6}}, got.Entries)
	require.Equal(t, []string{"ctx-b", "ctx-c"}, got.MissingContexts, "a cluster that is not collected does not hide the others")

	got = list(datasources.ScopeListQuery{Level: datasources.ScopeLevelNamespace, Limit: 1, Offset: 1})
	require.Equal(t, 2, got.Total)
	require.Equal(t, []datasources.ScopeEntry{{Path: "ctx-a:payments:*:*", Context: "ctx-a", Namespace: "payments", Pods: 2, Containers: 4}}, got.Entries)

	got = list(datasources.ScopeListQuery{Level: datasources.ScopeLevelWorkload})
	require.Len(t, got.Entries, 2)
	require.Empty(t, got.Entries[0].Path, "no path chooses only the pods without a workload")
	require.Equal(t, datasources.ScopeEntry{
		Path: "ctx-a:payments:billing:*", Context: "ctx-a", Namespace: "payments", WorkloadKind: deployment, Workload: name,
		Pods: 2, Containers: 4, ContainerNames: []string{"app", "proxy"},
	}, got.Entries[1])
	require.Empty(t, ds.CheckContextColumns(map[string]any{"scope": got.Entries[1].Path}))

	got = list(datasources.ScopeListQuery{Level: datasources.ScopeLevelWorkload, Filter: "labels.app = 'billing' and container = 'app'"})
	require.Len(t, got.Entries, 1)
	require.Equal(t, 2, got.Entries[0].Containers)

	_, fe, err := ds.ListScope(ctx, src, connData, datasources.ScopeListQuery{Level: datasources.ScopeLevelWorkload, Filter: "nope = 1", Limit: 10})
	require.NoError(t, err)
	require.Contains(t, fe, "filter")
	_, fe, err = ds.ListScope(ctx, src, connData, datasources.ScopeListQuery{Level: "pod", Limit: 10})
	require.NoError(t, err)
	require.Contains(t, fe, "level")
}

func TestListScope_NothingCollectedIsAnError(t *testing.T) {
	s := cacheTestStore(t)
	id := seedCachedSource(t, s, store.K8sContextStateSyncing)
	prev := getMetadataCache()
	SetMetadataCache(s)
	t.Cleanup(func() { SetMetadataCache(prev) })
	connData, err := json.Marshal(map[string]any{"kubeconfig": cacheKubeconfig})
	require.NoError(t, err)

	_, _, err = New().(*kubernetesDS).ListScope(context.Background(), datasources.SourceContext{ID: id, Data: json.RawMessage(`{}`)}, connData,
		datasources.ScopeListQuery{Level: datasources.ScopeLevelContext, Limit: 10})
	require.ErrorContains(t, err, "not ready")
}
