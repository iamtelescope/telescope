package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"

	"github.com/iamtelescope/telescope/internal/store"
)

func (s *Store) AcquireBackgroundLease(ctx context.Context, kind, scope, owner string, ttl time.Duration) (store.BackgroundLease, bool, error) {
	var lease store.BackgroundLease
	err := pgxscan.Get(ctx, s.q, &lease, `
		INSERT INTO background_lease (kind, scope, owner, acquired_at, renewed_at, expires_at)
		VALUES ($1, $2, $3, now(), now(), now() + $4::interval)
		ON CONFLICT (kind, scope) DO UPDATE
		   SET owner       = EXCLUDED.owner,
		       acquired_at = EXCLUDED.acquired_at,
		       renewed_at  = EXCLUDED.renewed_at,
		       expires_at  = EXCLUDED.expires_at
		 WHERE background_lease.expires_at < now()
		    OR background_lease.owner = EXCLUDED.owner
		RETURNING kind, scope, owner, acquired_at, renewed_at, expires_at`,
		kind, scope, owner, ttl.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.BackgroundLease{}, false, nil
		}
		return store.BackgroundLease{}, false, mapErr(err)
	}
	return lease, true, nil
}

func (s *Store) RenewBackgroundLease(ctx context.Context, kind, scope, owner string, ttl time.Duration) (bool, error) {
	// Ownership has to still be valid, not merely recorded. Matching on owner
	// alone let a holder that had already expired -- paused, partitioned, or
	// just slow -- put its own lease back as though nothing had happened, even
	// though during that gap any other process was entitled to take it.
	tag, err := s.q.Exec(ctx, `
		UPDATE background_lease
		   SET renewed_at = now(),
		       expires_at = now() + $4::interval
		 WHERE kind = $1 AND scope = $2 AND owner = $3
		   AND expires_at > now()`,
		kind, scope, owner, ttl.String())
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Store) ReleaseBackgroundLease(ctx context.Context, kind, scope, owner string) error {
	_, err := s.q.Exec(ctx, `
		DELETE FROM background_lease
		 WHERE kind = $1 AND scope = $2 AND owner = $3`,
		kind, scope, owner)
	return mapErr(err)
}

func (s *Store) GetBackgroundLease(ctx context.Context, kind, scope string) (store.BackgroundLease, error) {
	var lease store.BackgroundLease
	err := pgxscan.Get(ctx, s.q, &lease, `
		SELECT kind, scope, owner, acquired_at, renewed_at, expires_at
		  FROM background_lease
		 WHERE kind = $1 AND scope = $2`,
		kind, scope)
	if err != nil {
		return store.BackgroundLease{}, mapErr(err)
	}
	return lease, nil
}

func (s *Store) WithLease(ctx context.Context, fence store.LeaseFence, fn func(tx store.Store) error) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		var held int
		err := tx.(*Store).q.QueryRow(ctx, `
			SELECT 1 FROM background_lease
			 WHERE kind = $1 AND scope = $2 AND owner = $3
			   AND expires_at > now()
			   FOR SHARE`,
			fence.Kind, fence.Scope, fence.Owner).Scan(&held)
		if errors.Is(err, pgx.ErrNoRows) {
			return store.ErrLeaseLost
		}
		if err != nil {
			return mapErr(err)
		}
		return fn(tx)
	})
}

func (s *Store) ListBackgroundLeases(ctx context.Context, kind string) ([]store.BackgroundLease, error) {
	var leases []store.BackgroundLease
	err := pgxscan.Select(ctx, s.q, &leases, `
		SELECT kind, scope, owner, acquired_at, renewed_at, expires_at
		  FROM background_lease
		 WHERE kind = $1
		 ORDER BY scope`,
		kind)
	if err != nil {
		return nil, mapErr(err)
	}
	return leases, nil
}
