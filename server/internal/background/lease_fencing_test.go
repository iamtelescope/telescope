package background

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

func silentLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Only the lease calls are real; a Held talks to nothing else.
type fakeLeaseStore struct {
	store.Store

	renew    func(context.Context) (bool, error)
	acquire  func(context.Context) (store.BackgroundLease, bool, error)
	released bool
}

func (f *fakeLeaseStore) RenewBackgroundLease(ctx context.Context, _, _, _ string, _ time.Duration) (bool, error) {
	return f.renew(ctx)
}

func (f *fakeLeaseStore) AcquireBackgroundLease(ctx context.Context, _, _, _ string, _ time.Duration) (store.BackgroundLease, bool, error) {
	return f.acquire(ctx)
}

func (f *fakeLeaseStore) ReleaseBackgroundLease(_ context.Context, _, _, _ string) error {
	f.released = true
	return nil
}

func heldFor(st store.Store, validFor time.Duration) (*Held, context.CancelFunc) {
	_, cancel := context.WithCancel(context.Background())
	return &Held{
		kind: "test", scope: "scope", owner: "owner",
		store: st, logger: silentLogger(),
		cancel:    cancel,
		done:      make(chan struct{}),
		lost:      make(chan struct{}),
		interval:  5 * time.Millisecond,
		validThru: time.Now().Add(validFor),
	}, cancel
}

func waitForLost(t *testing.T, h *Held, within time.Duration) bool {
	t.Helper()
	select {
	case <-h.Lost():
		return true
	case <-time.After(within):
		return false
	}
}

// Renewal errors used to be logged and shrugged off. A holder that could not
// reach the database therefore kept working past its own expiry, while any
// other process was entitled to take the lease -- and it would only find out
// if some later call succeeded and came back negative, which is exactly what
// does not happen during a partition.
func TestHeld_GivesUpOnceTheLeaseHasExpiredUnrenewed(t *testing.T) {
	st := &fakeLeaseStore{renew: func(context.Context) (bool, error) {
		return false, errors.New("database unavailable")
	}}
	h, cancel := heldFor(st, -time.Second)
	defer cancel()

	go h.renewLoop(context.Background())

	if !waitForLost(t, h, 2*time.Second) {
		t.Fatal("a holder whose lease expired without a successful renewal must signal Lost()")
	}
}

// A blip inside the TTL is not a loss: the holder still owns the lease and
// has time to reach the database again.
func TestHeld_SurvivesARenewalErrorInsideTheTTL(t *testing.T) {
	calls := 0
	st := &fakeLeaseStore{renew: func(context.Context) (bool, error) {
		calls++
		if calls == 1 {
			return false, errors.New("transient")
		}
		return true, nil
	}}
	h, cancel := heldFor(st, time.Hour)
	defer cancel()

	go h.renewLoop(context.Background())

	if waitForLost(t, h, 2*time.Second) {
		t.Fatal("a transient failure well inside the TTL must not give the lease up")
	}
}

// Takeover: the row no longer names this owner, so renewal matches nothing.
func TestHeld_GivesUpWhenTheLeaseWasTakenOver(t *testing.T) {
	st := &fakeLeaseStore{renew: func(context.Context) (bool, error) { return false, nil }}
	h, cancel := heldFor(st, time.Hour)
	defer cancel()

	go h.renewLoop(context.Background())

	if !waitForLost(t, h, 2*time.Second) {
		t.Fatal("a holder whose lease was taken over must signal Lost()")
	}
}

// The expiry used to be reachable only through the result of a renewal call,
// so a call that hung held Lost() open for its whole timeout -- ten seconds
// during which the database lease was free for the taking and this holder's
// workers were still writing.
func TestHeld_GivesUpWhileARenewalIsStillHanging(t *testing.T) {
	st := &fakeLeaseStore{renew: func(ctx context.Context) (bool, error) {
		<-ctx.Done()
		return false, ctx.Err()
	}}
	h, cancel := heldFor(st, 60*time.Millisecond)
	defer cancel()

	start := time.Now()
	go h.renewLoop(context.Background())

	if !waitForLost(t, h, 3*time.Second) {
		t.Fatal("a holder whose ownership ran out must signal Lost() even with a renewal in flight")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Lost() arrived %s after ownership ran out; it must not wait out the renewal timeout", elapsed)
	}
}

// Postgres starts the TTL when it executes the statement. Counting from the
// reply instead put the local deadline a round trip beyond the database's own,
// which is time spent believing a lapsed lease is still held.
func TestAcquire_OwnershipIsCountedFromWhenTheCallWasSent(t *testing.T) {
	const roundTrip = 60 * time.Millisecond
	st := &fakeLeaseStore{
		renew: func(context.Context) (bool, error) { return true, nil },
		acquire: func(context.Context) (store.BackgroundLease, bool, error) {
			time.Sleep(roundTrip)
			return store.BackgroundLease{}, true, nil
		},
	}

	before := time.Now()
	held, ok, err := NewLeases(st, silentLogger()).Acquire(context.Background(), "test", "scope")
	if err != nil || !ok {
		t.Fatalf("Acquire: ok=%v err=%v", ok, err)
	}
	defer held.cancel()

	if held.validThru.After(before.Add(LeaseTTL).Add(roundTrip / 4)) {
		t.Fatalf("local deadline runs %s past the database's own; the round trip belongs in the margin",
			held.validThru.Sub(before.Add(LeaseTTL)))
	}
}
