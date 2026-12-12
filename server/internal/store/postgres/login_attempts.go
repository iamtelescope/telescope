package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"
)

func (s *Store) CountLoginAttempts(ctx context.Context, key string, windowStart time.Time) (int, error) {
	var count int
	err := pgxscan.Get(ctx, s.q, &count,
		`SELECT count FROM login_attempts WHERE key = $1 AND window_start >= $2`,
		key, windowStart)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return count, nil
}

func (s *Store) IncrLoginAttempts(ctx context.Context, key string, windowStart time.Time, pruneBefore time.Time) (int, error) {
	var count int
	err := pgxscan.Get(ctx, s.q, &count, `
		WITH pruned AS (
			DELETE FROM login_attempts WHERE window_start < $3 AND key <> $1
		)
		INSERT INTO login_attempts (key, window_start, count)
		VALUES ($1, $2, 1)
		ON CONFLICT (key) DO UPDATE SET
			count = CASE WHEN login_attempts.window_start < $2 THEN 1 ELSE login_attempts.count + 1 END,
			window_start = CASE WHEN login_attempts.window_start < $2 THEN $2 ELSE login_attempts.window_start END
		RETURNING count`,
		key, windowStart, pruneBefore)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// Scoped to the window the slot was taken in. Without that, a refund from a
// request still in flight when the window rolled over subtracted from the new
// window's count instead of its own -- and the new count belongs to whoever
// arrived after the roll.
func (s *Store) DecrLoginAttempts(ctx context.Context, key string, windowStart time.Time) error {
	_, err := s.q.Exec(ctx,
		`UPDATE login_attempts SET count = count - 1
		 WHERE key = $1 AND window_start = $2 AND count > 0`, key, windowStart)
	return err
}

func (s *Store) ResetLoginAttempts(ctx context.Context, key string) error {
	_, err := s.q.Exec(ctx, `DELETE FROM login_attempts WHERE key = $1`, key)
	return err
}
