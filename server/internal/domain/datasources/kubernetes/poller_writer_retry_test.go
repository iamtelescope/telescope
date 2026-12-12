package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
)

// Only the two methods the writers call are real; anything else would be a
// bug in the test rather than something to stub.
type flakyPodStore struct {
	store.Store

	mu          sync.Mutex
	failUpserts int
	upsertCalls int
	gotPods     []store.K8sPod
	gotDeletes  []store.K8sPodKey
}

func (f *flakyPodStore) WithLease(_ context.Context, _ store.LeaseFence, fn func(store.Store) error) error {
	return fn(f)
}

func (f *flakyPodStore) UpsertK8sPods(_ context.Context, _ int64, _ string, pods []store.K8sPod) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upsertCalls++
	if f.failUpserts > 0 {
		f.failUpserts--
		return errors.New("database unavailable")
	}
	f.gotPods = append(f.gotPods, pods...)
	return nil
}

func (f *flakyPodStore) DeleteK8sPods(_ context.Context, _ int64, _ string, keys []store.K8sPodKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotDeletes = append(f.gotDeletes, keys...)
	return nil
}

// Staging through the writer's own map rather than a corev1.Pod keeps the
// test on the retry behaviour instead of the event decoder.
func stagePodDirectly(w *podWriter, namespace, name string, deleted bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	key := store.K8sPodKey{Namespace: namespace, Name: name}
	if deleted {
		w.pending[key] = nil
		return
	}
	w.pending[key] = &store.K8sPod{
		Namespace:   namespace,
		Name:        name,
		Phase:       "Running",
		Labels:      json.RawMessage(`{}`),
		Annotations: json.RawMessage(`{}`),
		RowHash:     []byte(name),
	}
}

// The batch is taken out of `pending` before the write, so a failed write used
// to lose it outright: the reflector had already delivered the event, the next
// flush found an empty map, and the pod stayed wrong until an unrelated
// relist. The source reported itself healthy the whole time.
func TestPodWriter_FailedBatchIsRetried(t *testing.T) {
	st := &flakyPodStore{failUpserts: 1}
	w := newPodWriter(context.Background(), st, store.LeaseFence{}, 1, "ctx-a", func() {})

	stagePodDirectly(w, "default", "api-1", false)

	require.Error(t, w.flush(), "the first flush must surface the database failure")

	w.mu.Lock()
	pendingAfterFailure := len(w.pending)
	w.mu.Unlock()
	assert.Equal(t, 1, pendingAfterFailure,
		"a batch that failed to commit must stay queued instead of being dropped")

	require.NoError(t, w.flush(), "the retry must go through once the store recovers")
	assert.Equal(t, 2, st.upsertCalls)
	require.Len(t, st.gotPods, 1)
	assert.Equal(t, "api-1", st.gotPods[0].Name)

	w.mu.Lock()
	pendingAfterSuccess := len(w.pending)
	w.mu.Unlock()
	assert.Zero(t, pendingAfterSuccess, "a committed batch must not be retried again")
}

// An event that arrives while the write is in flight describes a later state
// than the one being returned, so it has to survive the requeue.
func TestPodWriter_RequeueKeepsNewerEvent(t *testing.T) {
	st := &flakyPodStore{}
	w := newPodWriter(context.Background(), st, store.LeaseFence{}, 1, "ctx-a", func() {})

	key := store.K8sPodKey{Namespace: "default", Name: "api-1"}
	stagePodDirectly(w, "default", "api-1", true)

	old := map[store.K8sPodKey]*store.K8sPod{
		key: {Namespace: "default", Name: "api-1", Phase: "Running"},
	}
	w.requeue(old)

	w.mu.Lock()
	got := w.pending[key]
	w.mu.Unlock()
	assert.Nil(t, got,
		"the delete staged during the write must not be overwritten by the upsert being returned")
}

type flakyNamespaceStore struct {
	store.Store

	failUpserts int
	upserted    []string
	deleted     []string
}

func (f *flakyNamespaceStore) WithLease(_ context.Context, _ store.LeaseFence, fn func(store.Store) error) error {
	return fn(f)
}

func (f *flakyNamespaceStore) UpsertK8sNamespaces(_ context.Context, _ int64, _ string, names []string) error {
	if f.failUpserts > 0 {
		f.failUpserts--
		return errors.New("database unavailable")
	}
	f.upserted = append(f.upserted, names...)
	return nil
}

func (f *flakyNamespaceStore) DeleteK8sNamespaces(_ context.Context, _ int64, _ string, names []string) error {
	f.deleted = append(f.deleted, names...)
	return nil
}

func TestNamespaceWriter_FailedBatchIsRetried(t *testing.T) {
	st := &flakyNamespaceStore{failUpserts: 1}
	w := newNamespaceWriter(context.Background(), st, store.LeaseFence{}, 1, "ctx-a", nil)

	w.mu.Lock()
	w.pending["default"] = true
	w.mu.Unlock()

	require.Error(t, w.flush())

	w.mu.Lock()
	pending := len(w.pending)
	w.mu.Unlock()
	assert.Equal(t, 1, pending, "a failed namespace batch must stay queued")

	require.NoError(t, w.flush())
	assert.Equal(t, []string{"default"}, st.upserted)
}
