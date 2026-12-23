package postgres

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const connectionColumns = `id, uid, kind, slug, name, description, data, secrets, created_at, updated_at, managed_by`

func (s *Store) ListConnections(ctx context.Context) ([]store.Connection, error) {
	var rows []store.Connection
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT `+connectionSelect+` FROM connections ORDER BY id`); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

var connectionColumnsQualified = qualifyColumns(connectionColumns, "c") + ", " + etagColumn("c")

var connectionSelect = connectionColumns + ", " + etagColumn("connections")

func connectionSortColumn(key store.ConnectionSort) string {
	switch key {
	case store.ConnectionSortSlug:
		return "c.slug"
	case store.ConnectionSortKind:
		return "c.kind"
	case store.ConnectionSortDescription:
		return "lower(c.description)"
	case store.ConnectionSortCreatedAt:
		return "c.created_at"
	case store.ConnectionSortUpdatedAt:
		return "c.updated_at"
	default:
		return "lower(c.name)"
	}
}

func (s *Store) ListConnectionsPage(ctx context.Context, in store.ConnectionListParams) ([]store.Connection, int, error) {
	var args sqlArgs
	var kind string
	if in.Kind != "" {
		kind = "c.kind = " + args.add(in.Kind)
	}
	where := whereSQL(
		visibilityClause(&args, in.Visibility, "c.id", "connection_role_bindings", "connection_id"),
		kind,
		searchClause(&args, in.Search, "c.name", "c.slug", "c.kind", "c.description"),
		filterClause(in.Where),
	)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM connections c`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.Connection{}, 0, nil
	}

	query := `SELECT ` + connectionColumnsQualified + ` FROM connections c` +
		where +
		orderSQL(searchRank(&args, in.Search, "c.slug", "c.name"), orderColumn(in.OrderColumn, connectionSortColumn(in.Sort)), in.Desc, "c.id") +
		windowSQL(&args, in.Window)

	rows := []store.Connection{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) GetConnection(ctx context.Context, id int64) (store.Connection, error) {
	var c store.Connection
	err := pgxscan.Get(ctx, s.q, &c,
		`SELECT `+connectionSelect+` FROM connections WHERE id = $1`, id)
	if err != nil {
		return store.Connection{}, mapErr(err)
	}
	return c, nil
}

func (s *Store) GetConnectionBySlug(ctx context.Context, slug string) (store.Connection, error) {
	var c store.Connection
	err := pgxscan.Get(ctx, s.q, &c,
		`SELECT `+connectionSelect+` FROM connections WHERE slug = $1`, slug)
	if err != nil {
		return store.Connection{}, mapErr(err)
	}
	return c, nil
}

func (s *Store) GetConnectionForUpdate(ctx context.Context, id int64) (store.Connection, error) {
	var c store.Connection
	err := pgxscan.Get(ctx, s.q, &c,
		`SELECT `+connectionSelect+` FROM connections WHERE id = $1 FOR UPDATE`, id)
	if err != nil {
		return store.Connection{}, mapErr(err)
	}
	return c, nil
}

func (s *Store) CreateConnection(ctx context.Context, in store.CreateConnectionParams) (store.Connection, error) {
	var out store.Connection
	err := pgxscan.Get(ctx, s.q, &out, `
		WITH c AS (
			INSERT INTO connections (kind, slug, name, description, data, managed_by)
			VALUES ($1, $2, $3, $4, $5::jsonb, $7)
			RETURNING `+connectionSelect+`
		), limits AS (
			INSERT INTO guardrails (connection_id, timeout_ms)
			SELECT id, $6 FROM c
		)
		SELECT * FROM c`,
		in.Kind, in.Slug, in.Name, in.Description, string(in.Data), store.DefaultQueryTimeoutMS, in.ManagedBy)
	if err != nil {
		return store.Connection{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateConnection(ctx context.Context, in store.UpdateConnectionParams) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE connections
		SET kind = $2, name = $3, description = $4, data = $5::jsonb, secrets = $6, managed_by = $7, updated_at = now()
		WHERE id = $1
	`, in.ID, in.Kind, in.Name, in.Description, string(in.Data), in.Secrets, in.ManagedBy)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) UpdateConnectionSecrets(ctx context.Context, id int64, secrets []byte) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE connections SET secrets = $2, updated_at = now() WHERE id = $1
	`, id, secrets)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) DeleteConnection(ctx context.Context, id int64) error {
	var deleted int
	err := s.q.QueryRow(ctx, `
		WITH d AS (
			DELETE FROM connections WHERE id = $1 RETURNING id
		), leases AS (
			DELETE FROM guardrail_leases WHERE connection_id IN (SELECT id FROM d)
		), rates AS (
			DELETE FROM guardrail_rate_state WHERE connection_id IN (SELECT id FROM d)
		)
		SELECT count(*) FROM d`, id).Scan(&deleted)
	if err != nil {
		return mapErr(err)
	}
	if deleted == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) CountSourcesByConnection(ctx context.Context, connectionID int64) (int, error) {
	var n int
	err := s.q.QueryRow(ctx,
		`SELECT count(*)::int FROM sources WHERE conn_id = $1`, connectionID).Scan(&n)
	if err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

func (s *Store) ListConnectionRoleBindingsByConnections(ctx context.Context, connIDs []int64) ([]store.ConnectionRoleBinding, error) {
	if len(connIDs) == 0 {
		return []store.ConnectionRoleBinding{}, nil
	}
	var rows []store.ConnectionRoleBinding
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, connection_id, role
		FROM connection_role_bindings
		WHERE connection_id = ANY($1)
	`, connIDs); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) ListConnectionRoleBindingsByConnection(ctx context.Context, connectionID int64) ([]store.ConnectionRoleBinding, error) {
	var rows []store.ConnectionRoleBinding
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, connection_id, role
		FROM connection_role_bindings
		WHERE connection_id = $1
	`, connectionID); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) GrantConnectionRoleToUser(ctx context.Context, connectionID, userID int64, role string) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO connection_role_bindings (user_id, connection_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, userID, connectionID, role)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

func (s *Store) GrantConnectionRoleToGroup(ctx context.Context, connectionID, groupID int64, role string) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO connection_role_bindings (group_id, connection_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, groupID, connectionID, role)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

func (s *Store) RevokeConnectionRoleFromUser(ctx context.Context, connectionID, userID int64, role string) (int, error) {
	tag, err := s.q.Exec(ctx, `
		DELETE FROM connection_role_bindings
		WHERE user_id = $1 AND connection_id = $2 AND role = $3
	`, userID, connectionID, role)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) RevokeConnectionRoleFromGroup(ctx context.Context, connectionID, groupID int64, role string) (int, error) {
	tag, err := s.q.Exec(ctx, `
		DELETE FROM connection_role_bindings
		WHERE group_id = $1 AND connection_id = $2 AND role = $3
	`, groupID, connectionID, role)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) GetGroupBySlug(ctx context.Context, slug string) (store.Group, error) {
	var g store.Group
	err := pgxscan.Get(ctx, s.q, &g,
		`SELECT `+groupSelect+` FROM groups WHERE slug = $1`, slug)
	if err != nil {
		return store.Group{}, mapErr(err)
	}
	return g, nil
}

func (s *Store) GetGroupByID(ctx context.Context, id int64) (store.Group, error) {
	var g store.Group
	err := pgxscan.Get(ctx, s.q, &g,
		`SELECT `+groupSelect+` FROM groups WHERE id = $1`, id)
	if err != nil {
		return store.Group{}, mapErr(err)
	}
	return g, nil
}

func (s *Store) ListUserGroupIDs(ctx context.Context, userID int64) ([]int64, error) {
	var ids []int64
	if err := pgxscan.Select(ctx, s.q, &ids,
		`SELECT group_id FROM user_groups WHERE user_id = $1`, userID); err != nil {
		return nil, mapErr(err)
	}
	return ids, nil
}
