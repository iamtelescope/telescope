package kubernetes

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/store"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestPollerLease_IsKeyedByWorkerAndSource(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	held, ok, err := background.NewLeases(s, quietLogger()).Acquire(ctx, pollerWorkerName, leaseScope(id))
	require.NoError(t, err)
	require.True(t, ok, "an unclaimed source must be claimable")
	t.Cleanup(func() { held.Release(context.Background()) })

	lease, err := s.GetBackgroundLease(ctx, "kubernetes-poller", leaseScope(id))
	require.NoError(t, err, "the lease must be readable under the worker's own name")
	require.Equal(t, "source:"+itoa(id), lease.Scope)
	require.True(t, lease.ExpiresAt.After(time.Now()), "a fresh lease must not read as expired")
}

func TestPollerLease_SecondPollerDoesNotTakeAHeldSource(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	held, ok, err := background.NewLeases(s, quietLogger()).Acquire(ctx, pollerWorkerName, leaseScope(id))
	require.NoError(t, err)
	require.True(t, ok)
	t.Cleanup(func() { held.Release(context.Background()) })

	_, ok, err = s.AcquireBackgroundLease(ctx, pollerWorkerName, leaseScope(id), "another-process", background.LeaseTTL)
	require.NoError(t, err)
	require.False(t, ok, "a source already being collected must not be claimed twice")
}

func TestPollerLease_ReleasedSourceIsClaimableAtOnce(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	held, ok, err := background.NewLeases(s, quietLogger()).Acquire(ctx, pollerWorkerName, leaseScope(id))
	require.NoError(t, err)
	require.True(t, ok)
	held.Release(ctx)

	_, ok, err = s.AcquireBackgroundLease(ctx, pollerWorkerName, leaseScope(id), "another-process", background.LeaseTTL)
	require.NoError(t, err)
	require.True(t, ok, "a released source must be claimable immediately")
}

func itoa(v int64) string {
	return leaseScope(v)[len("source:"):]
}

func TestCollectorState_ReadsTheLeaseNotTheConfig(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	h := newCacheHelper(t, s, id)

	state, seen := h.collectorState(ctx, s)
	require.Equal(t, collectorAbsent, state)
	require.Nil(t, seen, "an absent collector has never reported in")

	held, ok, err := background.NewLeases(s, quietLogger()).Acquire(ctx, pollerWorkerName, leaseScope(id))
	require.NoError(t, err)
	require.True(t, ok)

	state, seen = h.collectorState(ctx, s)
	require.Equal(t, collectorRunning, state)
	require.NotNil(t, seen)

	held.Release(ctx)

	_, ok, err = s.AcquireBackgroundLease(ctx, pollerWorkerName, leaseScope(id), "gone-process", -time.Second)
	require.NoError(t, err)
	require.True(t, ok)

	state, seen = h.collectorState(ctx, s)
	require.Equal(t, collectorStale, state)
	require.NotNil(t, seen, "a stale collector still reports when it was last alive")
}

// Matching on owner alone let a holder that had already expired -- paused,
// partitioned, or just slow -- put its own lease back as though the gap had
// not happened. During that gap any other process was entitled to take it, so
// a renewal that succeeds afterwards is a second writer being told it is
// still the only one.
func TestPollerLease_ExpiredOwnerCannotRenew(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	scope := leaseScope(id)

	_, ok, err := s.AcquireBackgroundLease(ctx, pollerWorkerName, scope, "owner-a", time.Millisecond)
	require.NoError(t, err)
	require.True(t, ok)
	t.Cleanup(func() {
		_ = s.ReleaseBackgroundLease(context.Background(), pollerWorkerName, scope, "owner-a")
		_ = s.ReleaseBackgroundLease(context.Background(), pollerWorkerName, scope, "owner-b")
	})

	time.Sleep(20 * time.Millisecond)

	renewed, err := s.RenewBackgroundLease(ctx, pollerWorkerName, scope, "owner-a", background.LeaseTTL)
	require.NoError(t, err)
	require.False(t, renewed, "an expired lease must not be renewable by its former owner")

	_, taken, err := s.AcquireBackgroundLease(ctx, pollerWorkerName, scope, "owner-b", background.LeaseTTL)
	require.NoError(t, err)
	require.True(t, taken, "the expired lease must still be available to take")

	renewed, err = s.RenewBackgroundLease(ctx, pollerWorkerName, scope, "owner-a", background.LeaseTTL)
	require.NoError(t, err)
	require.False(t, renewed, "the previous owner must not renew a lease someone else now holds")
}

func TestPollerLease_LiveOwnerCanRenew(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)
	scope := leaseScope(id)

	_, ok, err := s.AcquireBackgroundLease(ctx, pollerWorkerName, scope, "owner-a", background.LeaseTTL)
	require.NoError(t, err)
	require.True(t, ok)
	t.Cleanup(func() {
		_ = s.ReleaseBackgroundLease(context.Background(), pollerWorkerName, scope, "owner-a")
	})

	renewed, err := s.RenewBackgroundLease(ctx, pollerWorkerName, scope, "owner-a", background.LeaseTTL)
	require.NoError(t, err)
	require.True(t, renewed, "a live owner must still be able to renew")
}

// The manager used to decide "this source's configuration changed" by
// comparing against a key it held in memory, so a change made while the
// collector was down had nothing to compare against on the way back up and
// the old scope stayed queryable. Persisting the fingerprint is what lets a
// fresh manager tell.
func TestContextState_CarriesTheGeneration(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID:   id,
		Context:    "ctx-a",
		State:      store.K8sContextStateReady,
		Generation: "fingerprint-one",
	}))

	states, err := s.ListK8sContextStates(ctx, id)
	require.NoError(t, err)
	require.NotEmpty(t, states)

	var found bool
	for _, st := range states {
		if st.Context == "ctx-a" {
			found = true
			require.Equal(t, "fingerprint-one", st.Generation,
				"the generation must survive the round trip, or a restart cannot compare against it")
		}
	}
	require.True(t, found, "the seeded context must be present")

	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID:   id,
		Context:    "ctx-a",
		State:      store.K8sContextStateReady,
		Generation: "fingerprint-two",
	}))

	states, err = s.ListK8sContextStates(ctx, id)
	require.NoError(t, err)
	for _, st := range states {
		if st.Context == "ctx-a" {
			require.Equal(t, "fingerprint-two", st.Generation,
				"a reconfigured collector must overwrite the recorded generation")
		}
	}
}

// Rows already cached when this shipped carry the empty default, which cannot
// equal any real fingerprint -- so the first collector to run treats them as
// belonging to an earlier configuration and collects again.
func TestContextState_PreexistingRowsLookLikeAnotherGeneration(t *testing.T) {
	s := cacheTestStore(t)
	ctx := context.Background()
	id := seedCachedSource(t, s, store.K8sContextStateReady)

	require.NoError(t, s.UpsertK8sContextState(ctx, store.K8sContextState{
		SourceID: id, Context: "ctx-a", State: store.K8sContextStateReady,
	}))

	states, err := s.ListK8sContextStates(ctx, id)
	require.NoError(t, err)
	require.NotEmpty(t, states)
	require.Equal(t, "", states[0].Generation,
		"a row written without a generation must not match a real fingerprint")
	require.NotEqual(t, cacheGeneration(t), states[0].Generation)
}
