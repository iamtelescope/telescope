package integration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func k8sPod(ns, name, phase string, containers ...string) store.K8sPod {
	p := store.K8sPod{
		Namespace:   ns,
		Name:        name,
		Phase:       phase,
		Node:        "node-1",
		Labels:      json.RawMessage(`{"app":"api"}`),
		Annotations: json.RawMessage(`{}`),
		Containers:  k8sContainers(containers...),
	}
	p.RowHash = []byte(ns + "/" + name + "/" + phase + "/" + join(containers))
	return p
}

func k8sContainers(names ...string) []store.K8sContainer {
	out := make([]store.K8sContainer, len(names))
	for i, n := range names {
		out[i] = store.K8sContainer{Name: n}
	}
	return out
}

func join(in []string) string {
	out := ""
	for _, s := range in {
		out += s + ","
	}
	return out
}

func seedNamespaces(t *testing.T, s store.Store, srcID int64, kctx string, names ...string) {
	t.Helper()
	if err := s.ReplaceK8sContextNamespaces(context.Background(), srcID, kctx, names); err != nil {
		t.Fatalf("ReplaceK8sContextNamespaces: %v", err)
	}
}

func TestK8sCache_UpsertSkipsUnchangedAndSyncsContainers(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default")

	pods := []store.K8sPod{
		k8sPod("default", "api-1", "Running", "app", "sidecar"),
		k8sPod("default", "api-2", "Running", "app"),
	}
	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", pods); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}

	got, _, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 streams (api-1 has two containers), got %d", len(got))
	}
	if got[0].Pod != "api-1" || got[0].Container != "app" || got[1].Container != "sidecar" {
		t.Fatalf("expected api-1 to yield app and sidecar, got %v", got)
	}

	stale := k8sPod("default", "api-1", "Running", "app", "sidecar")
	stale.Containers = k8sContainers("WRONG")
	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{stale}); err != nil {
		t.Fatalf("UpsertK8sPods (unchanged): %v", err)
	}
	got, _, err = s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("unchanged row_hash must skip the container rewrite, got %d streams", len(got))
	}

	changed := k8sPod("default", "api-1", "Succeeded", "app")
	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{changed}); err != nil {
		t.Fatalf("UpsertK8sPods (changed): %v", err)
	}
	got, _, err = s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if got[0].Phase != "Succeeded" {
		t.Fatalf("expected phase Succeeded, got %q", got[0].Phase)
	}
	if len(got) != 2 {
		t.Fatalf("expected the removed container to disappear, got %d streams", len(got))
	}
}

func TestK8sCache_ReplaceDropsVanishedPods(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default")

	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{
		k8sPod("default", "api-1", "Running", "app"),
		k8sPod("default", "api-2", "Running", "app"),
	}); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}

	if err := s.ReplaceK8sContextPods(ctx, srcID, "ctx-a", []store.K8sPod{
		k8sPod("default", "api-2", "Running", "app"),
		k8sPod("default", "api-3", "Running", "app"),
	}); err != nil {
		t.Fatalf("ReplaceK8sContextPods: %v", err)
	}

	got, _, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	names := make([]string, 0, len(got))
	for _, p := range got {
		names = append(names, p.Pod)
	}
	if len(names) != 2 || names[0] != "api-2" || names[1] != "api-3" {
		t.Fatalf("expected [api-2 api-3] after replace, got %v", names)
	}
}

func TestK8sCache_PodsHiddenWhenNamespaceNotTracked(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default")

	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{
		k8sPod("default", "api-1", "Running", "app"),
		k8sPod("kube-system", "coredns-1", "Running", "coredns"),
	}); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}

	got, _, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if len(got) != 1 || got[0].Pod != "api-1" {
		t.Fatalf("pods outside the tracked namespace set must not be listed, got %v", got)
	}

	seedNamespaces(t, s, srcID, "ctx-a", "default", "kube-system")
	got, _, err = s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected both pods once kube-system is tracked, got %d", len(got))
	}
}

func TestK8sCache_DeletePodCascadesContainers(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default")

	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{
		k8sPod("default", "api-1", "Running", "app", "sidecar"),
	}); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}
	if err := s.DeleteK8sPods(ctx, srcID, "ctx-a", []store.K8sPodKey{
		{Namespace: "default", Name: "api-1"},
	}); err != nil {
		t.Fatalf("DeleteK8sPods: %v", err)
	}

	got, _, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no pods after delete, got %d", len(got))
	}

	var orphans int
	pool := s.(*pgstore.Store).Pool()
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM k8s_container WHERE source_id = $1`, srcID).Scan(&orphans); err != nil {
		t.Fatalf("count containers: %v", err)
	}
	if orphans != 0 {
		t.Fatalf("expected containers to cascade with the pod, %d left", orphans)
	}
}

func TestK8sCache_ContextStateRoundTrip(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)

	if err := s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: srcID, Context: "ctx-a", State: store.K8sContextStateSyncing,
	}); err != nil {
		t.Fatalf("UpsertK8sContextState: %v", err)
	}
	if err := s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: srcID, Context: "ctx-b", State: store.K8sContextStateError,
		Error: "connection refused",
	}); err != nil {
		t.Fatalf("UpsertK8sContextState: %v", err)
	}

	states, err := s.ListK8sContextStates(ctx, srcID)
	if err != nil {
		t.Fatalf("ListK8sContextStates: %v", err)
	}
	if len(states) != 2 {
		t.Fatalf("expected 2 context states, got %d", len(states))
	}
	if states[1].Error != "connection refused" {
		t.Fatalf("expected the error message to round-trip, got %q", states[1].Error)
	}
}

func seedMatchFixture(t *testing.T, s store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default", "kube-system")

	api := k8sPod("default", "api-1", "Running", "app", "istio-proxy")
	api.Labels = json.RawMessage(`{"app":"api","tier":"backend"}`)
	worker := k8sPod("default", "worker-1", "Running", "app")
	worker.Labels = json.RawMessage(`{"app":"worker"}`)
	dns := k8sPod("kube-system", "coredns-1", "Succeeded", "coredns")
	dns.Labels = json.RawMessage(`{"app":"coredns"}`)

	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{api, worker, dns}); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}
	return srcID
}

func TestK8sMatch_CountsContainersNotPods(t *testing.T) {
	s := requireStore(t)
	srcID := seedMatchFixture(t, s)

	rows, summary, err := s.MatchK8sPodContainers(context.Background(), store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	if summary.Pods != 3 {
		t.Fatalf("expected 3 pods, got %d", summary.Pods)
	}
	if summary.Containers != 4 {
		t.Fatalf("expected 4 containers, got %d", summary.Containers)
	}
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(rows))
	}
}

func TestK8sMatch_PagesWithoutGapsOrRepeats(t *testing.T) {
	s := requireStore(t)
	srcID := seedMatchFixture(t, s)
	ctx := context.Background()

	all, summary, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}

	var paged []store.K8sPodContainer
	for offset := 0; offset < summary.Containers; offset += 2 {
		page, pageSummary, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{
			SourceID: srcID,
			Limit:    2,
			Offset:   offset,
		})
		if err != nil {
			t.Fatalf("MatchK8sPodContainers(offset=%d): %v", offset, err)
		}
		if pageSummary.Containers != summary.Containers {
			t.Fatalf("offset %d: summary counted %d, want %d", offset, pageSummary.Containers, summary.Containers)
		}
		paged = append(paged, page...)
	}

	if len(paged) != len(all) {
		t.Fatalf("paging returned %d rows, want %d", len(paged), len(all))
	}
	stream := func(r store.K8sPodContainer) string {
		return r.Context + "/" + r.Namespace + "/" + r.Pod + "/" + r.Container
	}
	for i := range all {
		if stream(paged[i]) != stream(all[i]) {
			t.Fatalf("row %d differs: paged %s, unpaged %s", i, stream(paged[i]), stream(all[i]))
		}
	}
}

func TestK8sMatch_ContainerFilterNarrowsStreams(t *testing.T) {
	s := requireStore(t)
	srcID := seedMatchFixture(t, s)
	ctx := context.Background()

	for _, tc := range []struct {
		expr       string
		pods       int
		containers int
	}{
		{`container != "istio-proxy"`, 3, 3},
		{`container = "istio-proxy"`, 1, 1},
		{`labels.app = "api"`, 1, 2},
		{`status = "Running"`, 2, 3},
		{`labels.app = "api" and container = "app"`, 1, 1},
	} {
		where, err := kubernetes.BuildContainerFilterSQLForTest(tc.expr)
		if err != nil {
			t.Fatalf("compile %q: %v", tc.expr, err)
		}
		_, summary, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID, FilterSQL: where})
		if err != nil {
			t.Fatalf("match %q: %v", tc.expr, err)
		}
		if summary.Pods != tc.pods || summary.Containers != tc.containers {
			t.Errorf("%q: expected %d pods / %d containers, got %d / %d",
				tc.expr, tc.pods, tc.containers, summary.Pods, summary.Containers)
		}
	}
}

func TestK8sMatch_ContainerFilterRejectsUnknownField(t *testing.T) {
	if _, err := kubernetes.BuildContainerFilterSQLForTest(`spec.serviceAccount = "x"`); err == nil {
		t.Fatal("a field outside the allowlist must be rejected, not compiled into SQL")
	}
}

func TestK8sMatch_ContainerFilterAndsWithScope(t *testing.T) {
	s := requireStore(t)
	srcID := seedMatchFixture(t, s)
	ctx := context.Background()

	where, err := kubernetes.BuildContainerFilterSQLForTest(`container = "app"`)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	_, summary, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{
		SourceID:   srcID,
		FilterSQL:  where,
		ScopePaths: []store.K8sScopePath{{Context: "*", Namespace: "default", Workload: "*", Container: "*"}},
	})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if summary.Pods != 2 || summary.Containers != 2 {
		t.Fatalf("expected the namespace and the filter to both apply, got %d pods / %d containers",
			summary.Pods, summary.Containers)
	}
}

func TestK8sMatch_BarePodHasNoWorkload(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default")

	deployment, name := "Deployment", "api"
	owned := k8sPod("default", "api-1", "Running", "app")
	owned.WorkloadKind, owned.WorkloadName = &deployment, &name

	bare := k8sPod("default", "debug-shell", "Running", "sh")

	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{owned, bare}); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}

	rows, _, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID})
	if err != nil {
		t.Fatalf("MatchK8sPodContainers: %v", err)
	}
	for _, r := range rows {
		if r.Pod == "debug-shell" && r.WorkloadName != nil {
			t.Fatalf("a bare pod must round-trip as NULL, got %q", *r.WorkloadName)
		}
		if r.Pod == "api-1" && (r.WorkloadName == nil || *r.WorkloadName != "api") {
			t.Fatalf("expected api-1 to carry its workload, got %v", r.WorkloadName)
		}
	}
}

func TestK8sMatch_ScopeNarrowsByWorkloadAndContainer(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	seedNamespaces(t, s, srcID, "ctx-a", "default")

	kind := "Deployment"
	api, worker := "api", "worker"

	apiPod := k8sPod("default", "api-1", "Running", "app", "istio-proxy")
	apiPod.WorkloadKind, apiPod.WorkloadName = &kind, &api
	workerPod := k8sPod("default", "worker-1", "Running", "app")
	workerPod.WorkloadKind, workerPod.WorkloadName = &kind, &worker

	if err := s.UpsertK8sPods(ctx, srcID, "ctx-a", []store.K8sPod{apiPod, workerPod}); err != nil {
		t.Fatalf("UpsertK8sPods: %v", err)
	}

	path := func(c, n, w, ct string) []store.K8sScopePath {
		return []store.K8sScopePath{{Context: c, Namespace: n, Workload: w, Container: ct}}
	}
	for _, tc := range []struct {
		name       string
		paths      []store.K8sScopePath
		pods       int
		containers int
	}{
		{"unscoped", nil, 2, 3},
		{"by workload", path("*", "*", "api", "*"), 1, 2},
		{"by container", path("*", "*", "*", "app"), 2, 2},
		{"both", path("*", "*", "api", "app"), 1, 1},
	} {
		_, summary, err := s.MatchK8sPodContainers(ctx,
			store.K8sMatchParams{SourceID: srcID, ScopePaths: tc.paths})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if summary.Pods != tc.pods || summary.Containers != tc.containers {
			t.Errorf("%s: expected %d pods / %d containers, got %d / %d",
				tc.name, tc.pods, tc.containers, summary.Pods, summary.Containers)
		}
	}
}

func TestK8sMatch_ScopePathsDoNotLeakAcrossBranches(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)

	kind := "Deployment"
	for _, kctx := range []string{"ctx-a", "ctx-b"} {
		seedNamespaces(t, s, srcID, kctx, "default")
		name := "api"
		pod := k8sPod("default", "api-1", "Running", "app", "istio-proxy")
		pod.WorkloadKind, pod.WorkloadName = &kind, &name
		if err := s.UpsertK8sPods(ctx, srcID, kctx, []store.K8sPod{pod}); err != nil {
			t.Fatalf("UpsertK8sPods %s: %v", kctx, err)
		}
	}

	for _, tc := range []struct {
		name       string
		paths      []store.K8sScopePath
		pods       int
		containers int
	}{
		{"no paths matches everything", nil, 2, 4},
		{
			"one branch only",
			[]store.K8sScopePath{{Context: "ctx-a", Namespace: "*", Workload: "*", Container: "*"}},
			1, 2,
		},
		{
			"a container within one branch",
			[]store.K8sScopePath{{Context: "ctx-a", Namespace: "default", Workload: "api", Container: "app"}},
			1, 1,
		},
		{
			"two branches are a union",
			[]store.K8sScopePath{
				{Context: "ctx-a", Namespace: "default", Workload: "api", Container: "app"},
				{Context: "ctx-b", Namespace: "*", Workload: "*", Container: "*"},
			},
			2, 3,
		},
	} {
		_, summary, err := s.MatchK8sPodContainers(ctx, store.K8sMatchParams{SourceID: srcID, ScopePaths: tc.paths})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if summary.Pods != tc.pods || summary.Containers != tc.containers {
			t.Errorf("%s: expected %d pods / %d containers, got %d / %d",
				tc.name, tc.pods, tc.containers, summary.Pods, summary.Containers)
		}
	}
}
