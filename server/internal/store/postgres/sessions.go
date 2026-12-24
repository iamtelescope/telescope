package postgres

import (
	"context"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

func (s *Store) GetSessionWithUser(ctx context.Context, id string) (store.Session, store.User, error) {
	var row struct {
		store.Session
		User store.User `db:"user"`
	}

	err := pgxscan.Get(ctx, s.q, &row, `
		SELECT
			s.id, s.user_id, s.created_at, s.expires_at, s.last_seen_at,
			u.id              AS "user.id",
			u.username        AS "user.username",
			u.kind            AS "user.kind",
			u.first_name      AS "user.first_name",
			u.last_name       AS "user.last_name",
			u.provider        AS "user.provider",
			u.provider_user_id AS "user.provider_user_id",
			u.provider_login  AS "user.provider_login",
			u.password_hash   AS "user.password_hash",
			u.is_active       AS "user.is_active",
			u.created_at      AS "user.created_at",
			u.updated_at      AS "user.updated_at",
			u.last_login_at   AS "user.last_login_at",
			u.avatar_url      AS "user.avatar_url"
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.id = $1
	`, id)
	if err != nil {
		return store.Session{}, store.User{}, mapErr(err)
	}
	return row.Session, row.User, nil
}

func (s *Store) CreateSession(ctx context.Context, in store.CreateSessionParams) error {
	tag, err := s.q.Exec(ctx, `
		INSERT INTO sessions (id, user_id, created_at, expires_at, last_seen_at)
		SELECT $1, u.id, $3, $4, $5 FROM users u WHERE u.id = $2 AND u.kind = 'user'
	`, in.ID, in.UserID, in.CreatedAt, in.ExpiresAt, in.LastSeenAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	_, err := s.q.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, id)
	return err
}

func (s *Store) EndSession(ctx context.Context, id string) (int, error) {
	tag, err := s.q.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, id)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, nowUTC time.Time) (int64, error) {
	tag, err := s.q.Exec(ctx, `DELETE FROM sessions WHERE expires_at < $1`, nowUTC)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
