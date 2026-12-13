package datasources

import (
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClient struct {
	id     int
	closed atomic.Bool
}

func (f *fakeClient) Close() error {
	f.closed.Store(true)
	return nil
}

func opener(opened *atomic.Int32) func() (*fakeClient, error) {
	return func() (*fakeClient, error) {
		return &fakeClient{id: int(opened.Add(1))}, nil
	}
}

func shortIdle() time.Duration { return 40 * time.Millisecond }

func gaugeValue(t *testing.T, g prometheus.Gauge) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, g.Write(&m))
	return m.GetGauge().GetValue()
}

func TestClientCache_OneClientForAKey(t *testing.T) {
	var cache ClientCache[*fakeClient]
	var opened atomic.Int32

	var wg sync.WaitGroup
	clients := make([]*fakeClient, 50)
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client, release, err := cache.Acquire("a", opener(&opened))
			assert.NoError(t, err)
			clients[i] = client
			release()
		}()
	}
	wg.Wait()

	assert.EqualValues(t, 1, opened.Load(), "parallel callers of one key open one client")
	for _, client := range clients {
		assert.Same(t, clients[0], client)
	}

	other, release, err := cache.Acquire("b", opener(&opened))
	require.NoError(t, err)
	release()
	assert.NotSame(t, clients[0], other, "another key is another client")
}

func TestClientCache_AFailedOpenIsNotKept(t *testing.T) {
	var cache ClientCache[*fakeClient]
	var opened atomic.Int32
	boom := errors.New("boom")

	_, release, err := cache.Acquire("a", func() (*fakeClient, error) { return nil, boom })
	require.ErrorIs(t, err, boom)
	assert.Nil(t, release)
	assert.Zero(t, cache.Len())

	client, release, err := cache.Acquire("a", opener(&opened))
	require.NoError(t, err, "the next caller opens again")
	release()
	assert.Equal(t, 1, client.id)
}

func TestClientCache_StatusOfOneKey(t *testing.T) {
	cache := ClientCache[*fakeClient]{
		Stats: func(*fakeClient) ConnStats { return ConnStats{InUse: 3, Idle: 1} },
	}
	var opened atomic.Int32

	assert.Equal(t, PoolStatus{}, cache.Status("a"), "a key that no query used has no pool")

	refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 8123}, Err: syscall.ECONNREFUSED}
	require.Contains(t, refused.Error(), "10.0.0.5")
	_, _, err := cache.Acquire("a", func() (*fakeClient, error) { return nil, refused })
	require.Error(t, err)
	failed := cache.Status("a")
	assert.False(t, failed.Open)
	require.NotNil(t, failed.LastErrorAt)
	assert.NotEmpty(t, failed.LastError)
	assert.NotContains(t, failed.LastError, "10.0.0.5", "the error is kept without the address")

	_, release, err := cache.Acquire("a", opener(&opened))
	require.NoError(t, err)
	running := cache.Status("a")
	assert.True(t, running.Open)
	assert.Equal(t, 1, running.Queries, "one caller holds the client")
	assert.Equal(t, 3, running.InUse)
	assert.Equal(t, 1, running.Idle)
	require.NotNil(t, running.LastUsedAt)
	assert.Equal(t, failed.LastError, running.LastError, "the last error stays, with its time")

	release()
	assert.Zero(t, cache.Status("a").Queries)
	assert.Equal(t, PoolStatus{}, cache.Status("b"), "another key is another pool")
}

func TestClientCache_ClosesAnIdleClientWithNoNewCall(t *testing.T) {
	cache := ClientCache[*fakeClient]{Idle: shortIdle}
	var opened atomic.Int32

	idle, release, err := cache.Acquire("idle", opener(&opened))
	require.NoError(t, err)
	release()
	release()

	held, releaseHeld, err := cache.Acquire("held", opener(&opened))
	require.NoError(t, err)

	require.Eventually(t, idle.closed.Load, 2*time.Second, 5*time.Millisecond,
		"a client nobody used for the idle time is closed, with no other call to the cache")
	assert.False(t, held.closed.Load(), "a client in use is kept, however long")
	assert.Equal(t, 1, cache.Len())

	again, release, err := cache.Acquire("idle", opener(&opened))
	require.NoError(t, err)
	release()
	assert.NotSame(t, idle, again, "and its key opens a new one")

	releaseHeld()
	require.Eventually(t, func() bool { return cache.Len() == 0 }, 2*time.Second, 5*time.Millisecond)
	assert.True(t, held.closed.Load())
	assert.True(t, again.closed.Load())

	last, release, err := cache.Acquire("idle", opener(&opened))
	require.NoError(t, err, "an empty cache starts to watch again on the next call")
	release()
	require.Eventually(t, last.closed.Load, 2*time.Second, 5*time.Millisecond)
}

func TestClientCache_CountsClientsAndConnections(t *testing.T) {
	cache := ClientCache[*fakeClient]{
		Kind:  "test-kind",
		Idle:  shortIdle,
		Stats: func(*fakeClient) ConnStats { return ConnStats{InUse: 3, Idle: 2} },
	}
	var opened atomic.Int32
	_, releaseA, err := cache.Acquire("a", opener(&opened))
	require.NoError(t, err)
	_, releaseB, err := cache.Acquire("b", opener(&opened))
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return gaugeValue(t, cachedClients.WithLabelValues("test-kind")) == 2 &&
			gaugeValue(t, cachedConnections.WithLabelValues("test-kind", "in_use")) == 6 &&
			gaugeValue(t, cachedConnections.WithLabelValues("test-kind", "idle")) == 4
	}, 2*time.Second, 5*time.Millisecond)

	releaseA()
	releaseB()
	require.Eventually(t, func() bool {
		return gaugeValue(t, cachedClients.WithLabelValues("test-kind")) == 0 &&
			gaugeValue(t, cachedConnections.WithLabelValues("test-kind", "idle")) == 0
	}, 2*time.Second, 5*time.Millisecond, "the numbers go back to zero when the last client is closed")
}

func TestPoolSettings_WithDefaults(t *testing.T) {
	assert.Equal(t, PoolSettings{MaxOpenConns: 100, MaxIdleConns: 2, IdleTimeout: time.Minute}, PoolSettings{}.WithDefaults())
	assert.Equal(t, PoolSettings{MaxOpenConns: 1, MaxIdleConns: 1, IdleTimeout: time.Hour},
		PoolSettings{MaxOpenConns: 1, MaxIdleConns: 8, IdleTimeout: time.Hour}.WithDefaults(),
		"no more idle connections than open ones")
}
