package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const oauthRequestColumns = `id, uid, user_id, client_id, client_name, redirect_uri, state, code_challenge, resource,
	created_at, expires_at, decided_at, scopes, access_until, grant_set, connection_name, code_hash, code_expires_at, consumed_at, token_id, only_set`

func (s *Store) CreateOAuthRequest(ctx context.Context, in store.CreateOAuthRequestParams) (store.OAuthRequest, error) {
	var out store.OAuthRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		WITH pruned AS (
			DELETE FROM oauth_authorization_requests WHERE created_at < $10
		)
		INSERT INTO oauth_authorization_requests
			(uid, user_id, client_id, redirect_uri, state, code_challenge, resource, created_at, expires_at, client_name,
				connection_name, only_set)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $11, NULLIF($12, ''), NULLIF($13, ''))
		RETURNING `+oauthRequestColumns,
		in.UID, in.UserID, in.ClientID, in.RedirectURI, in.State, in.CodeChallenge, in.Resource,
		in.Now, in.ExpiresAt, in.PruneBefore, in.ClientName, in.NameHint, in.OnlySet)
	if err != nil {
		return store.OAuthRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) GetOAuthRequest(ctx context.Context, uid string) (store.OAuthRequest, error) {
	var out store.OAuthRequest
	err := pgxscan.Get(ctx, s.q, &out,
		`SELECT `+oauthRequestColumns+` FROM oauth_authorization_requests WHERE uid = $1`, uid)
	if err != nil {
		return store.OAuthRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) DecideOAuthRequest(ctx context.Context, in store.DecideOAuthRequestParams) (store.OAuthRequest, error) {
	var (
		scopes      *string
		codeHash    *string
		codeExpires *time.Time
		until       *time.Time
		grantSet    *string
		name        *string
	)
	if in.Approved {
		list := in.Scopes
		if list == nil {
			list = []store.APITokenScope{}
		}
		raw, err := json.Marshal(list)
		if err != nil {
			return store.OAuthRequest{}, err
		}
		text := string(raw)
		scopes, codeHash, codeExpires, until, grantSet = &text, &in.CodeHash, &in.CodeExpiresAt, in.AccessUntil, &in.GrantSet
		if in.Name != "" {
			name = &in.Name
		}
	}
	var out store.OAuthRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE oauth_authorization_requests
		SET decided_at = $3, scopes = $4::jsonb, access_until = $5, code_hash = $6, code_expires_at = $7, grant_set = $8,
			connection_name = $9
		WHERE uid = $1 AND user_id = $2 AND decided_at IS NULL AND expires_at > $3
		RETURNING `+oauthRequestColumns,
		in.UID, in.UserID, in.Now, scopes, until, codeHash, codeExpires, grantSet, name)
	if err != nil {
		return store.OAuthRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) ConsumeOAuthCode(ctx context.Context, codeHash string, now time.Time) (store.OAuthRequest, error) {
	var out store.OAuthRequest
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE oauth_authorization_requests
		SET consumed_at = $2
		WHERE code_hash = $1 AND consumed_at IS NULL AND code_expires_at > $2
		RETURNING `+oauthRequestColumns,
		codeHash, now)
	if err != nil {
		return store.OAuthRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) GetOAuthRequestByCode(ctx context.Context, codeHash string) (store.OAuthRequest, error) {
	var out store.OAuthRequest
	err := pgxscan.Get(ctx, s.q, &out,
		`SELECT `+oauthRequestColumns+` FROM oauth_authorization_requests WHERE code_hash = $1`, codeHash)
	if err != nil {
		return store.OAuthRequest{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) SetOAuthRequestToken(ctx context.Context, id, tokenID int64) error {
	_, err := s.q.Exec(ctx, `UPDATE oauth_authorization_requests SET token_id = $2 WHERE id = $1`, id, tokenID)
	return mapErr(err)
}

func (s *Store) CreateOAuthConnection(ctx context.Context, in store.CreateOAuthConnectionParams) (store.APIToken, error) {
	scopes := in.Scopes
	if scopes == nil {
		scopes = []store.APITokenScope{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return store.APIToken{}, err
	}
	var out store.APIToken
	err = pgxscan.Get(ctx, s.q, &out, `
		WITH t AS (
			INSERT INTO api_tokens (user_id, token, name, prefix, mode, expires_at, slug, created_at,
				origin, client_id, resource, refresh_hash, access_expires_at, refresh_expires_at, refreshed_at, grant_set,
				max_expires_at)
			SELECT u.id, $2, $3, $4, $15, $5, $6, $7, 'oauth', $8, $9, $10, $11, $12, $7, $14, $16
			FROM users u
			WHERE u.id = $1 AND u.is_active
			RETURNING `+apiTokenColumns+`
		), scopes AS (
			INSERT INTO api_token_scopes (token_id, kind, source_id, connection_id,
				service_account_id, service_account_kind, permissions)
			SELECT t.id, x.kind, x.source_id, x.connection_id,
				x.service_account_id, CASE WHEN x.service_account_id IS NOT NULL THEN 'service_account' END,
				x.permissions
			FROM t, jsonb_to_recordset($13::jsonb)
				AS x(kind text, source_id bigint, connection_id bigint, service_account_id bigint, permissions text[])
		)
		SELECT `+apiTokenColumns+` FROM t`,
		in.UserID, in.AccessHash, in.Name, in.Prefix, in.ExpiresAt, in.Slug, in.Now,
		in.ClientID, in.Resource, in.RefreshHash, in.AccessExpiresAt, in.RefreshExpiresAt, string(scopesJSON), in.GrantSet, in.Mode,
		in.MaxExpiresAt)
	if err != nil {
		return store.APIToken{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) RotateOAuthRefresh(ctx context.Context, in store.RotateOAuthRefreshParams) (store.APIToken, error) {
	var out store.APIToken
	err := pgxscan.Get(ctx, s.q, &out, `
		WITH rotated AS (
			UPDATE api_tokens t
			SET token = $3, prefix = $4, refresh_hash = $5, refreshed_at = $6, pair_used_at = NULL,
				access_expires_at = LEAST($6 + make_interval(secs => $7), COALESCE(t.expires_at, 'infinity'::timestamptz)),
				refresh_expires_at = $6 + make_interval(secs => $8)
			WHERE t.refresh_hash = $1 AND t.origin = 'oauth' AND t.client_id = $2
				AND t.resource = $9
				AND t.refresh_expires_at > $6
				AND (t.expires_at IS NULL OR t.expires_at > $6)
				AND EXISTS (SELECT 1 FROM users u WHERE u.id = t.user_id AND u.is_active)
			RETURNING `+apiTokenColumns+`
		), generation AS (
			INSERT INTO oauth_refresh_generations (hash, token_id, used_at, access_hash)
			SELECT $1, r.id, $6, before.token FROM rotated r JOIN api_tokens before ON before.id = r.id
		)
		SELECT `+apiTokenColumns+` FROM rotated`,
		in.OldRefreshHash, in.ClientID, in.AccessHash, in.Prefix, in.RefreshHash, in.Now,
		in.AccessTTL.Seconds(), in.RefreshTTL.Seconds(), in.Resource)
	if err != nil {
		return store.APIToken{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) ReissueOAuthPair(ctx context.Context, in store.ReissueOAuthPairParams) (store.APIToken, error) {
	var out store.APIToken
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE api_tokens t
		SET token = $3, prefix = $4, refresh_hash = $5,
			access_expires_at = LEAST($6 + make_interval(secs => $7), COALESCE(t.expires_at, 'infinity'::timestamptz)),
			refresh_expires_at = $6 + make_interval(secs => $8)
		FROM oauth_refresh_generations g
		WHERE g.hash = $1 AND t.id = g.token_id AND t.origin = 'oauth' AND t.client_id = $2
			AND t.resource = $9
			AND t.pair_used_at IS NULL
			AND g.used_at > $6::timestamptz - make_interval(secs => $10)
			AND NOT EXISTS (
				SELECT 1 FROM oauth_refresh_generations later
				WHERE later.token_id = t.id AND later.used_at > g.used_at
			)
			AND t.refresh_expires_at > $6
			AND (t.expires_at IS NULL OR t.expires_at > $6)
			AND EXISTS (SELECT 1 FROM users u WHERE u.id = t.user_id AND u.is_active)
		RETURNING `+qualifyColumns(apiTokenColumns, "t"),
		in.OldRefreshHash, in.ClientID, in.AccessHash, in.Prefix, in.RefreshHash, in.Now,
		in.AccessTTL.Seconds(), in.RefreshTTL.Seconds(), in.Resource, in.Window.Seconds())
	if err != nil {
		return store.APIToken{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) GetOAuthRefreshGeneration(ctx context.Context, refreshHash string) (store.OAuthRefreshGeneration, error) {
	var out store.OAuthRefreshGeneration
	err := s.q.QueryRow(ctx,
		`SELECT token_id, used_at FROM oauth_refresh_generations WHERE hash = $1`, refreshHash).Scan(&out.TokenID, &out.UsedAt)
	if err != nil {
		return store.OAuthRefreshGeneration{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) DeleteOAuthConnection(ctx context.Context, id int64) (bool, error) {
	tag, err := s.q.Exec(ctx, `DELETE FROM api_tokens WHERE id = $1 AND origin = 'oauth'`, id)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Store) ListOAuthConnectionsOnlyForSource(ctx context.Context, sourceID int64) ([]store.APIToken, error) {
	out := []store.APIToken{}
	err := pgxscan.Select(ctx, s.q, &out, `
		SELECT `+apiTokenColumns+` FROM api_tokens t
		WHERE t.origin = 'oauth' AND t.mode = 'scoped'
			AND EXISTS (
				SELECT 1 FROM api_token_scopes sc
				WHERE sc.token_id = t.id AND sc.kind = 'source' AND sc.source_id = $1
			)
			AND NOT EXISTS (
				SELECT 1 FROM api_token_scopes sc
				WHERE sc.token_id = t.id AND sc.kind = 'source' AND sc.source_id IS DISTINCT FROM $1
			)
		ORDER BY t.id
		FOR UPDATE OF t`, sourceID)
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) ListOAuthConnectionIDsOfSourceForUpdate(ctx context.Context, sourceID int64) ([]int64, error) {
	ids := []int64{}
	err := pgxscan.Select(ctx, s.q, &ids, `
		SELECT t.id FROM api_tokens t
		WHERE t.origin = 'oauth' AND EXISTS (
			SELECT 1 FROM api_token_scopes sc
			WHERE sc.token_id = t.id AND sc.kind = 'source' AND sc.source_id = $1
		)
		ORDER BY t.id
		FOR UPDATE OF t`, sourceID)
	if err != nil {
		return nil, mapErr(err)
	}
	return ids, nil
}

func (s *Store) FindOAuthConnectionIDs(ctx context.Context, secretHash string) ([]int64, error) {
	var ids []int64
	err := pgxscan.Select(ctx, s.q, &ids, `
		SELECT id FROM api_tokens
		WHERE origin = 'oauth' AND (
			token = $1 OR refresh_hash = $1
			OR id IN (SELECT token_id FROM oauth_refresh_generations WHERE hash = $1 OR access_hash = $1)
		)
		ORDER BY id`, secretHash)
	if err != nil {
		return nil, mapErr(err)
	}
	return ids, nil
}

func (s *Store) GetOAuthConnectionForUpdate(ctx context.Context, id int64) (store.APIToken, error) {
	var out store.APIToken
	err := pgxscan.Get(ctx, s.q, &out,
		`SELECT `+apiTokenColumns+` FROM api_tokens WHERE id = $1 AND origin = 'oauth' FOR UPDATE`, id)
	if err != nil {
		return store.APIToken{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateOAuthConnection(ctx context.Context, in store.UpdateOAuthConnectionParams) (store.APIToken, error) {
	scopes := in.Scopes
	if scopes == nil {
		scopes = []store.APITokenScope{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return store.APIToken{}, err
	}
	if _, err := s.q.Exec(ctx, `
		DELETE FROM api_token_scopes
		WHERE token_id = (SELECT id FROM api_tokens WHERE id = $1 AND origin = 'oauth')`, in.ID); err != nil {
		return store.APIToken{}, mapErr(err)
	}
	var out store.APIToken
	err = pgxscan.Get(ctx, s.q, &out, `
		WITH t AS (
			UPDATE api_tokens
			SET name = $2, expires_at = $3::timestamptz, grant_set = $4, mode = $6,
				access_expires_at = LEAST(access_expires_at, COALESCE($3::timestamptz, 'infinity'::timestamptz))
			WHERE id = $1 AND origin = 'oauth'
			RETURNING `+apiTokenColumns+`
		), scopes AS (
			INSERT INTO api_token_scopes (token_id, kind, source_id, connection_id,
				service_account_id, service_account_kind, permissions)
			SELECT t.id, x.kind, x.source_id, x.connection_id,
				x.service_account_id, CASE WHEN x.service_account_id IS NOT NULL THEN 'service_account' END,
				x.permissions
			FROM t, jsonb_to_recordset($5::jsonb)
				AS x(kind text, source_id bigint, connection_id bigint, service_account_id bigint, permissions text[])
		)
		SELECT `+apiTokenColumns+` FROM t`,
		in.ID, in.Name, in.ExpiresAt, in.GrantSet, string(scopesJSON), in.Mode)
	if err != nil {
		return store.APIToken{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) ListOAuthConnections(ctx context.Context, userID int64) ([]store.APIToken, error) {
	out := []store.APIToken{}
	err := pgxscan.Select(ctx, s.q, &out, `
		SELECT `+apiTokenColumns+` FROM api_tokens
		WHERE user_id = $1 AND origin = 'oauth'
		ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}
