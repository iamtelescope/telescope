package kubernetes

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
)

func namedContainers(names ...string) []store.K8sContainer {
	out := make([]store.K8sContainer, len(names))
	for i, n := range names {
		out[i] = store.K8sContainer{Name: n}
	}
	return out
}

func podWithContainers(name, phase string, containers ...string) store.K8sPod {
	return store.K8sPod{
		Namespace:   "default",
		Name:        name,
		Phase:       phase,
		Node:        "node-1",
		Labels:      json.RawMessage(`{}`),
		Annotations: json.RawMessage(`{}`),
		RowHash:     []byte(name + "|" + phase),
		Containers:  namedContainers(containers...),
	}
}

func podPhase(t *testing.T, s store.Store, sourceID int64, name string) string {
	t.Helper()
	var phase string
	err := s.(*pgstore.Store).Pool().QueryRow(context.Background(),
		`SELECT phase FROM k8s_pod WHERE source_id = $1 AND context = 'ctx-a' AND name = $2`,
		sourceID, name).Scan(&phase)
	require.NoError(t, err)
	return phase
}

func podContainers(t *testing.T, s store.Store, sourceID int64, name string) []string {
	t.Helper()
	rows, err := s.(*pgstore.Store).Pool().Query(context.Background(),
		`SELECT name FROM k8s_container
		 WHERE source_id = $1 AND context = 'ctx-a' AND pod = $2 ORDER BY name`,
		sourceID, name)
	require.NoError(t, err)
	defer rows.Close()

	var out []string
	for rows.Next() {
		var n string
		require.NoError(t, rows.Scan(&n))
		out = append(out, n)
	}
	return out
}

// Writing a pod means writing its containers, and the upsert skips pods whose
// row_hash has not moved. Without one transaction around both, a container
// insert that fails after the pod row committed is unrepairable: re-sending
// the same pod no longer selects it, so the container rebuild never runs again
// and the retry reports success over a pod that has lost its containers.
//
// The failure is injected with a trigger because the real statement uses
// ON CONFLICT DO NOTHING and will not fail on its own; what matters is that
// some error occurs after the parent row and the container delete.
func TestUpsertK8sPods_ContainerFailureRollsBackThePod(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	sourceID := seedCachedSource(t, s, "ready")
	pool := s.(*pgstore.Store).Pool()

	const pod = "atomicity-probe"
	require.NoError(t, s.UpsertK8sPods(ctx, sourceID, "ctx-a",
		[]store.K8sPod{podWithContainers(pod, "Running", "app")}))
	require.Equal(t, []string{"app"}, podContainers(t, s, sourceID, pod))

	_, err := pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION k8s_container_boom() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'injected container failure'; END $$ LANGUAGE plpgsql`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		CREATE TRIGGER k8s_container_boom_trg BEFORE INSERT ON k8s_container
		FOR EACH ROW EXECUTE FUNCTION k8s_container_boom()`)
	require.NoError(t, err)
	dropTrigger := func() {
		_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS k8s_container_boom_trg ON k8s_container`)
		_, _ = pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS k8s_container_boom()`)
	}
	t.Cleanup(dropTrigger)

	updated := podWithContainers(pod, "Succeeded", "sidecar")
	require.Error(t, s.UpsertK8sPods(ctx, sourceID, "ctx-a", []store.K8sPod{updated}),
		"the injected container failure must surface")

	assert.Equal(t, "Running", podPhase(t, s, sourceID, pod),
		"the pod row must roll back with its containers, or its row_hash would mark it as already written")
	assert.Equal(t, []string{"app"}, podContainers(t, s, sourceID, pod),
		"readers must see the whole old state, never a pod stripped of its containers")

	dropTrigger()

	require.NoError(t, s.UpsertK8sPods(ctx, sourceID, "ctx-a", []store.K8sPod{updated}),
		"retrying the identical pod must go through once the fault clears")
	assert.Equal(t, "Succeeded", podPhase(t, s, sourceID, pod))
	assert.Equal(t, []string{"sidecar"}, podContainers(t, s, sourceID, pod),
		"the retry must rebuild the containers; this is what the row_hash skip used to prevent")
}

// The snapshot path owns its own transaction and calls the same batch helper
// on a tx-bound store, where starting another transaction is unsupported.
func TestReplaceK8sContextPods_StillWorksInsideItsOwnTransaction(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	sourceID := seedCachedSource(t, s, "ready")

	require.NoError(t, s.ReplaceK8sContextPods(ctx, sourceID, "ctx-a", []store.K8sPod{
		podWithContainers("snapshot-a", "Running", "app"),
		podWithContainers("snapshot-b", "Running", "app", "sidecar"),
	}))

	assert.Equal(t, []string{"app"}, podContainers(t, s, sourceID, "snapshot-a"))
	assert.Equal(t, []string{"app", "sidecar"}, podContainers(t, s, sourceID, "snapshot-b"))
}
