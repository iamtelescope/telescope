package background

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

const (
	LeaseTTL      = 90 * time.Second
	renewInterval = 30 * time.Second

	// A renewal that cannot finish well inside the interval is already a
	// symptom; letting the call hang instead keeps the holder believing it
	// owns a lease that has since been taken.
	renewTimeout = 10 * time.Second
)

type Held struct {
	kind  string
	scope string
	owner string

	store  store.Store
	logger *slog.Logger

	cancel context.CancelFunc
	done   chan struct{}

	lost     chan struct{}
	lostOnce sync.Once

	// Tick between renewals. A field so a test can drive the loop without
	// waiting out the production interval.
	interval time.Duration

	// When the ownership established by the last successful call runs out.
	// Renewal failures are the case that mattered: the loop used to log them
	// and carry on, so a holder that could not reach the database went on
	// working past its own expiry while another process was free to take the
	// lease, and it only found out if a later call succeeded and came back
	// negative -- which never happens during a partition.
	validThru time.Time
}

func (h *Held) Lost() <-chan struct{} { return h.lost }

func (h *Held) Fence() store.LeaseFence {
	return store.LeaseFence{Kind: h.kind, Scope: h.scope, Owner: h.owner}
}

func (h *Held) Release(ctx context.Context) {
	h.cancel()
	<-h.done
	if err := h.store.ReleaseBackgroundLease(ctx, h.kind, h.scope, h.owner); err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "background: lease release failed",
			slog.String("kind", h.kind), slog.String("scope", h.scope),
			slog.String("error", err.Error()))
	}
}

type Leases struct {
	store  store.Store
	owner  string
	logger *slog.Logger
}

func NewLeases(st store.Store, logger *slog.Logger) *Leases {
	return &Leases{store: st, owner: InstanceID, logger: logger}
}

func (l *Leases) Acquire(ctx context.Context, kind, scope string) (*Held, bool, error) {
	// Taken before the call, not after it. Postgres starts the TTL when it
	// executes the statement, so counting from the reply put the local deadline
	// a whole round trip past the database's own -- the holder believed it
	// still owned a lease that had already lapsed. Counting from here puts the
	// round trip into the margin instead of past it, and keeps the comparison
	// on one clock.
	sentAt := time.Now()
	if _, ok, err := l.store.AcquireBackgroundLease(ctx, kind, scope, l.owner, LeaseTTL); err != nil || !ok {
		return nil, false, err
	}

	renewCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	held := &Held{
		kind: kind, scope: scope, owner: l.owner,
		store: l.store, logger: l.logger,
		cancel:    cancel,
		done:      make(chan struct{}),
		lost:      make(chan struct{}),
		interval:  renewInterval,
		validThru: sentAt.Add(LeaseTTL),
	}

	go held.renewLoop(renewCtx)
	return held, true, nil
}

func (h *Held) renewLoop(ctx context.Context) {
	defer close(h.done)

	every := h.interval
	if every <= 0 {
		every = renewInterval
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()

	for {
		// Expiry is its own event. Reaching it only through the result of a
		// renewal call meant a call that hung took its whole timeout to be
		// noticed, and Lost() stayed open for all of it -- past the point where
		// another process was entitled to take the lease over.
		expiry := time.NewTimer(time.Until(h.validThru))

		select {
		case <-ctx.Done():
			expiry.Stop()
			return
		case <-expiry.C:
			h.logger.LogAttrs(ctx, slog.LevelWarn, "background: lease expired without renewal",
				slog.String("kind", h.kind), slog.String("scope", h.scope))
			h.giveUp()
			return
		case <-ticker.C:
			expiry.Stop()
		}

		// And the call itself cannot outlive the ownership it is trying to
		// extend: nothing watches the timer above while this one is in flight.
		deadline := time.Now().Add(renewTimeout)
		if h.validThru.Before(deadline) {
			deadline = h.validThru
		}
		sentAt := time.Now()
		renewCtx, cancelRenew := context.WithDeadline(ctx, deadline)
		ok, err := h.store.RenewBackgroundLease(renewCtx, h.kind, h.scope, h.owner, LeaseTTL)
		cancelRenew()

		if err != nil {
			// A blip inside the TTL is not a loss: there is still time to reach
			// the database again, and if there is not, the expiry above is what
			// says so -- in one place, at the right moment.
			h.logger.LogAttrs(ctx, slog.LevelWarn, "background: lease renewal failed",
				slog.String("kind", h.kind), slog.String("scope", h.scope),
				slog.String("error", err.Error()))
			continue
		}
		if !ok {
			h.logger.LogAttrs(ctx, slog.LevelWarn, "background: lease lost",
				slog.String("kind", h.kind), slog.String("scope", h.scope))
			h.giveUp()
			return
		}
		h.validThru = sentAt.Add(LeaseTTL)
	}
}

// Lost() is what stops the work: the supervisor watching it tears the source
// down. Cancelling here only ends this loop's own context, so that a holder
// that has given up does not keep talking to the database about a lease it no
// longer claims.
func (h *Held) giveUp() {
	h.lostOnce.Do(func() { close(h.lost) })
	h.cancel()
}
