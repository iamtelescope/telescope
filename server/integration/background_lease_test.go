package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestBackgroundLease_SecondOwnerIsRefused(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker", testutil.UniqueUsername(t)

	_, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", time.Minute)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if !ok {
		t.Fatal("an unheld lease must be grantable")
	}

	_, ok, err = s.AcquireBackgroundLease(ctx, kind, scope, "owner-b", time.Minute)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if ok {
		t.Fatal("a live lease must not be handed to a second owner")
	}
}

func TestBackgroundLease_OwnerCanReacquireItsOwn(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker", testutil.UniqueUsername(t)

	first, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", time.Second)
	if err != nil || !ok {
		t.Fatalf("first acquire: %v, ok=%v", err, ok)
	}

	second, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", time.Minute)
	if err != nil || !ok {
		t.Fatalf("re-acquire: %v, ok=%v", err, ok)
	}
	if !second.ExpiresAt.After(first.ExpiresAt) {
		t.Fatalf("re-acquiring must push the expiry out, got %v then %v", first.ExpiresAt, second.ExpiresAt)
	}
}

func TestBackgroundLease_ExpiredLeaseIsTakenOver(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker", testutil.UniqueUsername(t)

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", -time.Second); err != nil || !ok {
		t.Fatalf("seed: %v, ok=%v", err, ok)
	}

	lease, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-b", time.Minute)
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if !ok {
		t.Fatal("an expired lease must be takeable")
	}
	if lease.Owner != "owner-b" {
		t.Fatalf("expected owner-b to hold it, got %q", lease.Owner)
	}
}

func TestBackgroundLease_RenewalFailsAfterLosingIt(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker", testutil.UniqueUsername(t)

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", -time.Second); err != nil || !ok {
		t.Fatalf("seed: %v, ok=%v", err, ok)
	}
	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-b", time.Minute); err != nil || !ok {
		t.Fatalf("takeover: %v, ok=%v", err, ok)
	}

	ok, err := s.RenewBackgroundLease(ctx, kind, scope, "owner-a", time.Minute)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if ok {
		t.Fatal("the former owner must not be able to renew a lease it lost")
	}

	ok, err = s.RenewBackgroundLease(ctx, kind, scope, "owner-b", time.Minute)
	if err != nil {
		t.Fatalf("renew by holder: %v", err)
	}
	if !ok {
		t.Fatal("the holder must be able to renew")
	}
}

func TestBackgroundLease_ReleaseFreesItAtOnce(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker", testutil.UniqueUsername(t)

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", time.Hour); err != nil || !ok {
		t.Fatalf("acquire: %v, ok=%v", err, ok)
	}
	if err := s.ReleaseBackgroundLease(ctx, kind, scope, "owner-a"); err != nil {
		t.Fatalf("release: %v", err)
	}

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-b", time.Minute); err != nil || !ok {
		t.Fatalf("a released lease must be grantable at once: %v, ok=%v", err, ok)
	}
}

func TestBackgroundLease_ReleaseIsScopedToTheOwner(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker", testutil.UniqueUsername(t)

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", time.Hour); err != nil || !ok {
		t.Fatalf("acquire: %v, ok=%v", err, ok)
	}
	if err := s.ReleaseBackgroundLease(ctx, kind, scope, "owner-b"); err != nil {
		t.Fatalf("release by a stranger: %v", err)
	}

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-c", time.Minute); err != nil {
		t.Fatalf("acquire after stranger release: %v", err)
	} else if ok {
		t.Fatal("a stranger's release must not free a live lease")
	}
}

func TestBackgroundLease_FencedWriteGoesThroughForTheHolder(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	fence := store.LeaseFence{Kind: "test-worker", Scope: testutil.UniqueUsername(t), Owner: "owner-a"}

	if _, ok, err := s.AcquireBackgroundLease(ctx, fence.Kind, fence.Scope, fence.Owner, time.Minute); err != nil || !ok {
		t.Fatalf("acquire: %v, ok=%v", err, ok)
	}
	if err := s.WithLease(ctx, fence, func(tx store.Store) error {
		return tx.ReplaceK8sContextNamespaces(ctx, srcID, "ctx-a", []string{"default"})
	}); err != nil {
		t.Fatalf("fenced write by the holder: %v", err)
	}

	got, err := s.ListK8sNamespaces(ctx, srcID, nil)
	if err != nil {
		t.Fatalf("ListK8sNamespaces: %v", err)
	}
	if len(got) != 1 || got[0].Name != "default" {
		t.Fatalf("expected the holder's write to land, got %+v", got)
	}
}

func TestBackgroundLease_FencedWriteIsRefusedAfterTakeover(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	srcID := testutil.CreateSource(t, s, "kubernetes", "k8s-"+testutil.UniqueUsername(t), nil)
	kind, scope := "test-worker", testutil.UniqueUsername(t)
	stale := store.LeaseFence{Kind: kind, Scope: scope, Owner: "owner-a"}

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", -time.Second); err != nil || !ok {
		t.Fatalf("seed expired: %v, ok=%v", err, ok)
	}

	err := s.WithLease(ctx, stale, func(tx store.Store) error {
		return tx.ReplaceK8sContextNamespaces(ctx, srcID, "ctx-a", []string{"stale"})
	})
	if !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("an expired holder must be refused with ErrLeaseLost, got %v", err)
	}

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-b", time.Minute); err != nil || !ok {
		t.Fatalf("takeover: %v, ok=%v", err, ok)
	}
	if err := s.WithLease(ctx, store.LeaseFence{Kind: kind, Scope: scope, Owner: "owner-b"}, func(tx store.Store) error {
		return tx.ReplaceK8sContextNamespaces(ctx, srcID, "ctx-a", []string{"fresh"})
	}); err != nil {
		t.Fatalf("fenced write by the new holder: %v", err)
	}

	err = s.WithLease(ctx, stale, func(tx store.Store) error {
		return tx.ReplaceK8sContextNamespaces(ctx, srcID, "ctx-a", []string{"stale"})
	})
	if !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("the former holder must be refused after a takeover, got %v", err)
	}

	got, err := s.ListK8sNamespaces(ctx, srcID, nil)
	if err != nil {
		t.Fatalf("ListK8sNamespaces: %v", err)
	}
	if len(got) != 1 || got[0].Name != "fresh" {
		t.Fatalf("the former holder's write must not land, got %+v", got)
	}
}

func TestBackgroundLease_ReadsReportLiveness(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	kind, scope := "test-worker-"+testutil.UniqueUsername(t), "source:1"

	if _, err := s.GetBackgroundLease(ctx, kind, scope); err == nil {
		t.Fatal("a lease that was never taken must not be found")
	} else if err != store.ErrNotFound {
		t.Fatalf("expected ErrNotFound for an absent lease, got %v", err)
	}

	if _, ok, err := s.AcquireBackgroundLease(ctx, kind, scope, "owner-a", -time.Second); err != nil || !ok {
		t.Fatalf("seed expired: %v, ok=%v", err, ok)
	}

	lease, err := s.GetBackgroundLease(ctx, kind, scope)
	if err != nil {
		t.Fatalf("get expired: %v", err)
	}
	if !lease.ExpiresAt.Before(time.Now()) {
		t.Fatalf("expected an expired lease, got expiry %v", lease.ExpiresAt)
	}

	leases, err := s.ListBackgroundLeases(ctx, kind)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(leases) != 1 || leases[0].Scope != scope {
		t.Fatalf("expected the one lease of this kind, got %+v", leases)
	}
}
