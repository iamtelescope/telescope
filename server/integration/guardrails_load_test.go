package integration

import (
	"context"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

func TestAcquireQuery_Load(t *testing.T) {
	if os.Getenv("TEST_LOAD") == "" {
		t.Skip("TEST_LOAD not set")
	}
	const (
		rps      = 300
		duration = 30 * time.Second
		users    = 100
		target   = 10 * time.Millisecond
	)
	f := newLimitsFixture(t)
	f.setLimits(t,
		func(l *store.Guardrails) {
			l.MaxConcurrent, l.MaxConcurrentPerUser = iptr(1000), iptr(100)
			l.RateRequests, l.RatePeriodMS = iptr(1000000), i64ptr(60000)
			l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(100000), i64ptr(60000)
		},
		func(l *store.Guardrails) {
			l.MaxConcurrent, l.MaxConcurrentPerUser = iptr(1000), iptr(100)
			l.RateRequests, l.RatePeriodMS = iptr(1000000), i64ptr(60000)
			l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(100000), i64ptr(60000)
		})

	var mu sync.Mutex
	var latencies []time.Duration
	var rejected, failed int
	var wg sync.WaitGroup

	ticker := time.NewTicker(time.Second / rps)
	defer ticker.Stop()
	stop := time.After(duration)
loop:
	for {
		select {
		case <-stop:
			break loop
		case <-ticker.C:
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx := context.Background()
				start := time.Now()
				lease, rej, err := f.s.AcquireQuery(ctx, store.AcquireQueryParams{
					ConnectionID: f.connID,
					SourceID:     f.sourceID,
					SubjectID:    int64(rand.IntN(users) + 1),
					Operation:    "logs",
				})
				took := time.Since(start)
				mu.Lock()
				latencies = append(latencies, took)
				switch {
				case err != nil:
					failed++
				case rej != nil:
					rejected++
				}
				mu.Unlock()
				if err != nil || rej != nil {
					return
				}
				time.Sleep(time.Duration(rand.IntN(1000)) * time.Millisecond)
				_ = f.s.ReleaseQuery(ctx, lease.ID)
			}()
		}
	}
	wg.Wait()

	slices.Sort(latencies)
	pct := func(p float64) time.Duration { return latencies[int(float64(len(latencies)-1)*p)] }
	t.Logf("acquires=%d rejected=%d failed=%d p50=%s p95=%s p99=%s max=%s",
		len(latencies), rejected, failed, pct(0.50), pct(0.95), pct(0.99), latencies[len(latencies)-1])
	if failed > 0 {
		t.Fatalf("%d acquires failed", failed)
	}
	if p99 := pct(0.99); p99 > target {
		t.Fatalf("p99 %s is over the %s target", p99, target)
	}
}
