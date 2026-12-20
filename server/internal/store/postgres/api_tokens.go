package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const apiTokenColumns = `id, uid, user_id, token, created_at, slug, name, prefix, mode, expires_at, last_used_at,
	origin, client_id, resource, access_expires_at, refresh_expires_at, refreshed_at, grant_set, max_expires_at`

func apiTokenSortColumn(key store.APITokenSort) string {
	switch key {
	case store.APITokenSortCreated:
		return "created_at"
	case store.APITokenSortSlug:
		return "slug"
	}
	return "lower(name)"
}

func (s *Store) ListAPITokensPage(ctx context.Context, in store.APITokenListParams) ([]store.APIToken, int, error) {
	var args sqlArgs
	origin := in.Origin
	if origin == "" {
		origin = store.APITokenOriginKey
	}
	where := whereSQL("user_id = "+args.add(in.UserID), "origin = "+args.add(origin), searchClause(&args, in.Search, "name", "slug"), filterClause(in.Where))

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM api_tokens`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.APIToken{}, 0, nil
	}

	query := `SELECT ` + apiTokenColumns + ` FROM api_tokens` +
		where +
		orderSQL(searchRank(&args, in.Search, "name"), orderColumn(in.OrderColumn, apiTokenSortColumn(in.Sort)), in.Desc, "id") +
		windowSQL(&args, in.Window)

	rows := []store.APIToken{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) CreateAPIToken(ctx context.Context, in store.CreateAPITokenParams) (store.APIToken, error) {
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
			INSERT INTO api_tokens (user_id, token, name, prefix, mode, expires_at, slug)
			VALUES ($1, $2, $3, $7, $4, $5, $8)
			RETURNING `+apiTokenColumns+`
		), scopes AS (
			INSERT INTO api_token_scopes (token_id, kind, source_id, connection_id,
				service_account_id, service_account_kind, permissions)
			SELECT t.id, x.kind, x.source_id, x.connection_id,
				x.service_account_id, CASE WHEN x.service_account_id IS NOT NULL THEN 'service_account' END,
				x.permissions
			FROM t, jsonb_to_recordset($6::jsonb)
				AS x(kind text, source_id bigint, connection_id bigint, service_account_id bigint, permissions text[])
		)
		SELECT `+apiTokenColumns+` FROM t`,
		in.UserID, in.TokenHash, in.Name, in.Mode, in.ExpiresAt, string(scopesJSON), in.Prefix, in.Slug)
	if err != nil {
		return store.APIToken{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) APITokenSlugExists(ctx context.Context, userID int64, slug string) (bool, error) {
	var exists bool
	if err := s.q.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM api_tokens WHERE user_id = $1 AND slug = $2)`, userID, slug).Scan(&exists); err != nil {
		return false, mapErr(err)
	}
	return exists, nil
}

func (s *Store) ListAPITokenScopes(ctx context.Context, tokenIDs []int64) (map[int64][]store.APITokenScope, error) {
	out := make(map[int64][]store.APITokenScope, len(tokenIDs))
	if len(tokenIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		TokenID int64 `db:"token_id"`
		store.APITokenScope
	}
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT sc.token_id, sc.kind, sc.source_id, sc.connection_id, sc.service_account_id, sc.permissions,
			s.slug AS source_slug, s.name AS source_name,
			c.slug AS connection_slug, c.name AS connection_name,
			sa.username AS service_account_name
		FROM api_token_scopes sc
		LEFT JOIN sources s ON s.id = sc.source_id
		LEFT JOIN connections c ON c.id = sc.connection_id
		LEFT JOIN users sa ON sa.id = sc.service_account_id
		WHERE sc.token_id = ANY($1)
		ORDER BY sc.token_id, sc.id
	`, tokenIDs); err != nil {
		return nil, mapErr(err)
	}
	for _, r := range rows {
		out[r.TokenID] = append(out[r.TokenID], r.APITokenScope)
	}
	return out, nil
}

func (s *Store) GetAPITokenAuth(ctx context.Context, tokenHash string) (store.APITokenAuth, error) {
	return s.tokenAuth(ctx, tokenHash, store.APITokenOriginKey)
}

func (s *Store) GetOAuthTokenAuth(ctx context.Context, accessHash string) (store.APITokenAuth, error) {
	return s.tokenAuth(ctx, accessHash, store.APITokenOriginOAuth)
}

func (s *Store) GetAPITokenAuthByID(ctx context.Context, id int64) (store.APITokenAuth, error) {
	return s.tokenAuthWhere(ctx, `t.id = $1`, id)
}

func (s *Store) tokenAuth(ctx context.Context, tokenHash, origin string) (store.APITokenAuth, error) {
	return s.tokenAuthWhere(ctx, `t.token = $1 AND t.origin = $2`, tokenHash, origin)
}

func (s *Store) tokenAuthWhere(ctx context.Context, where string, args ...any) (store.APITokenAuth, error) {
	var row struct {
		store.APIToken
		User store.User `db:"user"`
	}
	err := pgxscan.Get(ctx, s.q, &row, `
		SELECT `+qualifyColumns(apiTokenColumns, "t")+`,
			u.id         AS "user.id",
			u.username   AS "user.username",
			u.kind       AS "user.kind",
			u.first_name AS "user.first_name",
			u.last_name  AS "user.last_name",
			u.provider   AS "user.provider",
			u.is_active  AS "user.is_active",
			u.created_at AS "user.created_at",
			u.updated_at AS "user.updated_at",
			u.avatar_url AS "user.avatar_url"
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE `+where, args...)
	if err != nil {
		return store.APITokenAuth{}, mapErr(err)
	}
	out := store.APITokenAuth{Token: row.APIToken, User: row.User, Scopes: []store.APITokenScope{}}
	if row.Mode == store.APITokenModeScoped {
		scopes, err := s.ListAPITokenScopes(ctx, []int64{row.ID})
		if err != nil {
			return store.APITokenAuth{}, err
		}
		if found := scopes[row.ID]; found != nil {
			out.Scopes = found
		}
	}
	return out, nil
}

func (s *Store) TouchAPIToken(ctx context.Context, id int64, when time.Time) error {
	_, err := s.q.Exec(ctx, `
		UPDATE api_tokens
		SET last_used_at = CASE
				WHEN last_used_at IS NULL OR last_used_at < $2::timestamptz - interval '1 minute' THEN $2::timestamptz
				ELSE last_used_at
			END,
			pair_used_at = CASE WHEN origin = 'oauth' THEN COALESCE(pair_used_at, $2::timestamptz) END
		WHERE id = $1 AND (
			last_used_at IS NULL OR last_used_at < $2::timestamptz - interval '1 minute'
			OR (origin = 'oauth' AND pair_used_at IS NULL)
		)
	`, id, when)
	return err
}

func (s *Store) DeleteAllAPITokensByUser(ctx context.Context, userID int64) error {
	_, err := s.q.Exec(ctx, `
		WITH dropped_requests AS (
			DELETE FROM oauth_authorization_requests WHERE user_id = $1
		), dropped_device_requests AS (
			DELETE FROM oauth_device_requests WHERE user_id = $1
		)
		DELETE FROM api_tokens WHERE user_id = $1`, userID)
	return err
}

func (s *Store) DeleteAPITokensByUserAndSlugs(ctx context.Context, userID int64, slugs []string) (int, error) {
	if len(slugs) == 0 {
		return 0, nil
	}
	tag, err := s.q.Exec(ctx,
		`DELETE FROM api_tokens WHERE user_id = $1 AND slug = ANY($2) AND origin = 'key'`,
		userID, slugs)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}
