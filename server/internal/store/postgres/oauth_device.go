package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const oauthDeviceColumns = `id, uid, device_hash, user_code_hash, client_id, client_name, resource, name_hint, client_addr,
	created_at, expires_at, poll_interval, polled_at, user_id, decided_at, approved, scopes, access_until, grant_set,
	connection_name, consumed_at, token_id, only_set`

func (s *Store) CreateOAuthDeviceRequest(ctx context.Context, in store.CreateOAuthDeviceRequestParams) (store.OAuthDeviceRequest, error) {
	if _, err := s.q.Exec(ctx, `DELETE FROM oauth_device_requests WHERE created_at < $1`, in.PruneBefore); err != nil {
		return store.OAuthDeviceRequest{}, mapErr(err)
	}
	var out store.OAuthDeviceRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		INSERT INTO oauth_device_requests
			(uid, device_hash, user_code_hash, client_id, client_name, resource, name_hint, client_addr,
				created_at, expires_at, poll_interval, only_set)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8, $9, $10, $11, NULLIF($12, ''))
		RETURNING `+oauthDeviceColumns,
		in.UID, in.DeviceHash, in.UserCodeHash, in.ClientID, in.ClientName, in.Resource, in.NameHint, in.ClientAddr,
		in.Now, in.ExpiresAt, in.PollInterval, in.OnlySet)
	if err != nil {
		return store.OAuthDeviceRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) ClaimOAuthDeviceRequest(ctx context.Context, userCodeHash string, userID int64, now time.Time) (store.OAuthDeviceRequest, error) {
	var out store.OAuthDeviceRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE oauth_device_requests
		SET user_id = $2
		WHERE user_code_hash = $1 AND (user_id IS NULL OR user_id = $2) AND decided_at IS NULL AND expires_at > $3
		RETURNING `+oauthDeviceColumns,
		userCodeHash, userID, now)
	if err != nil {
		return store.OAuthDeviceRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) GetOAuthDeviceRequest(ctx context.Context, uid string) (store.OAuthDeviceRequest, error) {
	var out store.OAuthDeviceRequest
	err := pgxscan.Get(ctx, s.q, &out, `SELECT `+oauthDeviceColumns+` FROM oauth_device_requests WHERE uid = $1`, uid)
	if err != nil {
		return store.OAuthDeviceRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) DecideOAuthDeviceRequest(ctx context.Context, in store.DecideOAuthDeviceRequestParams) (store.OAuthDeviceRequest, error) {
	var (
		scopes   *string
		until    *time.Time
		grantSet *string
		name     *string
	)
	if in.Approved {
		list := in.Scopes
		if list == nil {
			list = []store.APITokenScope{}
		}
		raw, err := json.Marshal(list)
		if err != nil {
			return store.OAuthDeviceRequest{}, err
		}
		text := string(raw)
		scopes, until, grantSet = &text, in.AccessUntil, &in.GrantSet
		if in.Name != "" {
			name = &in.Name
		}
	}
	var out store.OAuthDeviceRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE oauth_device_requests
		SET decided_at = $3, approved = $4, scopes = $5::jsonb, access_until = $6, grant_set = $7, connection_name = $8
		WHERE uid = $1 AND user_id = $2 AND decided_at IS NULL AND expires_at > $3
		RETURNING `+oauthDeviceColumns,
		in.UID, in.UserID, in.Now, in.Approved, scopes, until, grantSet, name)
	if err != nil {
		return store.OAuthDeviceRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) PollOAuthDeviceRequest(ctx context.Context, in store.PollOAuthDeviceRequestParams) (store.OAuthDeviceRequest, bool, error) {
	var out struct {
		store.OAuthDeviceRequest
		TooFast bool `db:"too_fast"`
	}
	err := pgxscan.Get(ctx, s.q, &out, `
		WITH before AS (
			SELECT id, polled_at IS NOT NULL AND polled_at + make_interval(secs => poll_interval) > $2 AS too_fast
			FROM oauth_device_requests
			WHERE device_hash = $1
			FOR UPDATE
		)
		UPDATE oauth_device_requests d
		SET polled_at = $2, poll_interval = d.poll_interval + CASE WHEN before.too_fast THEN $3 ELSE 0 END
		FROM before
		WHERE d.id = before.id
		RETURNING `+qualifyColumns(oauthDeviceColumns, "d")+`, before.too_fast`,
		in.DeviceHash, in.Now, in.SlowDown)
	if err != nil {
		return store.OAuthDeviceRequest{}, false, mapErr(err)
	}
	return out.OAuthDeviceRequest, out.TooFast, nil
}

func (s *Store) ConsumeOAuthDeviceRequest(ctx context.Context, id int64, now time.Time) (store.OAuthDeviceRequest, error) {
	var out store.OAuthDeviceRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE oauth_device_requests
		SET consumed_at = $2
		WHERE id = $1 AND consumed_at IS NULL AND approved AND expires_at > $2
		RETURNING `+oauthDeviceColumns,
		id, now)
	if err != nil {
		return store.OAuthDeviceRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) SetOAuthDeviceRequestToken(ctx context.Context, id, tokenID int64) error {
	_, err := s.q.Exec(ctx, `UPDATE oauth_device_requests SET token_id = $2 WHERE id = $1`, id, tokenID)
	return mapErr(err)
}
