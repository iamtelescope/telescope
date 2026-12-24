package postgres

import (
	"context"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const userColumns = `
	id, uid, username, kind, first_name, last_name, provider, provider_user_id, provider_login, password_hash,
	is_active, created_at, updated_at, last_login_at, avatar_url,
	invite_code_hash, invite_expires_at, managed_by
`

var userEtagVolatile = []string{"last_login_at", "avatar_url", "password_hash", "invite_code_hash", "provider_login"}

var userSelect = userColumns + ", " + etagColumn("users", userEtagVolatile...)

func (s *Store) GetUserByID(ctx context.Context, id int64) (store.User, error) {
	return getUserByID(ctx, s.q, id)
}

func getUserByID(ctx context.Context, q querier, id int64) (store.User, error) {
	var u store.User
	err := pgxscan.Get(ctx, q, &u,
		`SELECT `+userSelect+` FROM users WHERE id = $1`, id)
	if err != nil {
		return store.User{}, mapErr(err)
	}
	return u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (store.User, error) {
	return getUserByUsername(ctx, s.q, username)
}

func getUserByUsername(ctx context.Context, q querier, username string) (store.User, error) {
	var u store.User
	err := pgxscan.Get(ctx, q, &u,
		`SELECT `+userSelect+` FROM users WHERE username = $1 AND kind = 'user'`, username)
	if err != nil {
		return store.User{}, mapErr(err)
	}
	return u, nil
}

func (s *Store) GetUserByProvider(ctx context.Context, provider, providerUserID string) (store.User, error) {
	var u store.User
	err := pgxscan.Get(ctx, s.q, &u,
		`SELECT `+userSelect+` FROM users WHERE provider = $1 AND provider_user_id = $2`,
		provider, providerUserID)
	if err != nil {
		return store.User{}, mapErr(err)
	}
	return u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	return countUsers(ctx, s.q)
}

func countUsers(ctx context.Context, q querier) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `SELECT count(*) FROM users WHERE kind = 'user'`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, in store.CreateUserParams) (store.User, error) {
	return createUser(ctx, s.q, in)
}

func createUser(ctx context.Context, q querier, in store.CreateUserParams) (store.User, error) {
	var out store.User
	err := pgxscan.Get(ctx, q, &out, `
		INSERT INTO users (
			username, first_name, last_name, provider, provider_user_id, provider_login, password_hash,
			is_active, avatar_url, invite_code_hash, invite_expires_at, managed_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING `+userSelect,
		in.Username, in.FirstName, in.LastName, in.Provider, in.ProviderUserID, in.ProviderLogin, in.PasswordHash,
		in.IsActive, in.AvatarURL, in.InviteCodeHash, in.InviteExpiresAt, in.ManagedBy,
	)
	if err != nil {
		return store.User{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateUserLastLogin(ctx context.Context, id int64, when time.Time) error {
	_, err := s.q.Exec(ctx,
		`UPDATE users SET last_login_at = $2, updated_at = now() WHERE id = $1`,
		id, when)
	return err
}

func (s *Store) UpdateUserProviderProfile(ctx context.Context, id int64, provider, providerLogin, firstName, lastName, avatarURL string, when time.Time) error {
	tag, err := s.q.Exec(ctx,
		`UPDATE users SET first_name = $2, last_name = $3, avatar_url = $4, last_login_at = $5, provider_login = $7, updated_at = now() WHERE id = $1 AND provider = $6`,
		id, firstName, lastName, avatarURL, when, provider, providerLogin)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) GetUserRefsByUsernames(ctx context.Context, usernames []string) (map[string]store.UserRef, error) {
	out := make(map[string]store.UserRef, len(usernames))
	if len(usernames) == 0 {
		return out, nil
	}
	rows, err := s.q.Query(ctx, `SELECT username, id, kind, COALESCE(provider, '') FROM users WHERE username = ANY($1)`, usernames)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var ref store.UserRef
		if err := rows.Scan(&name, &ref.ID, &ref.Kind, &ref.Provider); err != nil {
			return nil, mapErr(err)
		}
		out[name] = ref
	}
	return out, mapErr(rows.Err())
}

func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	_, err := s.q.Exec(ctx, `
		WITH gone AS (
			DELETE FROM system_rate_state WHERE subject_id = $1
		)
		DELETE FROM users WHERE id = $1`, id)
	return err
}

func (s *Store) SetUserActive(ctx context.Context, id int64, isActive bool) error {
	tag, err := s.q.Exec(ctx,
		`UPDATE users SET is_active = $2, updated_at = now() WHERE id = $1`,
		id, isActive)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) SetUserManagedBy(ctx context.Context, id int64, managedBy string) error {
	tag, err := s.q.Exec(ctx,
		`UPDATE users SET managed_by = $2, updated_at = now() WHERE id = $1`,
		id, managedBy)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) SetUserPassword(ctx context.Context, id int64, passwordHash string) error {
	var updated int64
	err := s.q.QueryRow(ctx, `
		WITH updated AS (
			UPDATE users
			SET password_hash = $2, updated_at = now()
			WHERE id = $1 AND provider = 'local'
			RETURNING id
		), dropped_sessions AS (
			DELETE FROM sessions WHERE user_id IN (SELECT id FROM updated)
		)
		SELECT count(*) FROM updated`,
		id, passwordHash).Scan(&updated)
	if err != nil {
		return err
	}
	if updated == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) RedeemUserInvite(ctx context.Context, id int64, inviteCodeHash, passwordHash string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE users
		SET password_hash = $2, invite_code_hash = NULL, invite_expires_at = NULL, updated_at = now()
		WHERE id = $1 AND provider = 'local'
		  AND invite_code_hash = $3 AND invite_expires_at > now()`,
		id, passwordHash, inviteCodeHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) SetUserInvite(ctx context.Context, id int64, hash string, expiresAt time.Time) error {
	var updated int64
	err := s.q.QueryRow(ctx, `
		WITH updated AS (
			UPDATE users
			SET password_hash = NULL, invite_code_hash = $2, invite_expires_at = $3, updated_at = now()
			WHERE id = $1 AND provider = 'local'
			RETURNING id
		), dropped_sessions AS (
			DELETE FROM sessions WHERE user_id IN (SELECT id FROM updated)
		), dropped_requests AS (
			DELETE FROM oauth_authorization_requests WHERE user_id IN (SELECT id FROM updated)
		), dropped_device_requests AS (
			DELETE FROM oauth_device_requests WHERE user_id IN (SELECT id FROM updated)
		), dropped_tokens AS (
			DELETE FROM api_tokens WHERE user_id IN (SELECT id FROM updated)
		)
		SELECT count(*) FROM updated`,
		id, hash, expiresAt).Scan(&updated)
	if err != nil {
		return err
	}
	if updated == 0 {
		return store.ErrNotFound
	}
	return nil
}
