package postgres

import (
	"context"
	"fmt"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const roleColumns = `id, kind, slug, name, description, permissions, created_at, updated_at, managed_by`

var roleSelect = roleColumns + ", " + etagColumn("roles")

var roleBindingTables = map[string]string{
	"global":          "global_role_bindings",
	"source":          "source_role_bindings",
	"connection":      "connection_role_bindings",
	"service_account": "service_account_role_bindings",
}

func (s *Store) GetRole(ctx context.Context, kind, slug string) (store.Role, error) {
	var r store.Role
	err := pgxscan.Get(ctx, s.q, &r, `SELECT `+roleSelect+` FROM roles WHERE kind = $1 AND slug = $2`, kind, slug)
	return r, mapErr(err)
}

func (s *Store) ListRolesOfKind(ctx context.Context, kind string) ([]store.Role, error) {
	out := []store.Role{}
	if err := pgxscan.Select(ctx, s.q, &out, `SELECT `+roleSelect+` FROM roles WHERE kind = $1 ORDER BY slug`, kind); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) CreateRole(ctx context.Context, in store.CreateRoleParams) (store.Role, error) {
	var r store.Role
	err := pgxscan.Get(ctx, s.q, &r, `
		INSERT INTO roles (kind, slug, name, description, permissions, managed_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING `+roleSelect, in.Kind, in.Slug, in.Name, in.Description, in.Permissions, in.ManagedBy)
	return r, mapErr(err)
}

func (s *Store) UpdateRole(ctx context.Context, in store.UpdateRoleParams) (store.Role, error) {
	var r store.Role
	err := pgxscan.Get(ctx, s.q, &r, `
		UPDATE roles SET name = $2, description = $3, permissions = $4, managed_by = $5, updated_at = now()
		WHERE id = $1
		RETURNING `+roleSelect, in.ID, in.Name, in.Description, in.Permissions, in.ManagedBy)
	return r, mapErr(err)
}

func (s *Store) DeleteRole(ctx context.Context, id int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM roles WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) LockRole(ctx context.Context, kind, slug string) (store.Role, error) {
	var r store.Role
	err := pgxscan.Get(ctx, s.q, &r, `SELECT `+roleSelect+` FROM roles WHERE kind = $1 AND slug = $2 FOR UPDATE`, kind, slug)
	return r, mapErr(err)
}

func (s *Store) CountRoleBindings(ctx context.Context, kind, slug string) (int, error) {
	table, ok := roleBindingTables[kind]
	if !ok {
		return 0, fmt.Errorf("postgres: no role bindings of kind %q", kind)
	}
	var n int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE role = $1`, slug).Scan(&n); err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

var roleHolderObjects = map[string]struct{ table, join, id, slug string }{
	"global":          {"global_role_bindings", "", "NULL::BIGINT", "''"},
	"source":          {"source_role_bindings", "JOIN sources o ON o.id = b.source_id", "o.id", "o.slug"},
	"connection":      {"connection_role_bindings", "JOIN connections o ON o.id = b.connection_id", "o.id", "o.slug"},
	"service_account": {"service_account_role_bindings", "JOIN users o ON o.id = b.service_account_id", "o.id", "o.username"},
}

func (s *Store) ListRoleHolders(ctx context.Context, kind, slug string) ([]store.RoleHolder, error) {
	o, ok := roleHolderObjects[kind]
	if !ok {
		return nil, fmt.Errorf("postgres: no role bindings of kind %q", kind)
	}
	out := []store.RoleHolder{}
	err := pgxscan.Select(ctx, s.q, &out, `
		SELECT `+o.id+` AS object_id, `+o.slug+` AS object_slug,
			b.user_id, u.kind AS user_kind, u.username, b.group_id, g.slug AS group_slug
		FROM `+o.table+` b `+o.join+`
		LEFT JOIN users u ON u.id = b.user_id
		LEFT JOIN groups g ON g.id = b.group_id
		WHERE b.role = $1
		ORDER BY 2, 5, 7`, slug)
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) DeleteRoleBindingsOf(ctx context.Context, kind, slug string) error {
	table, ok := roleBindingTables[kind]
	if !ok {
		return fmt.Errorf("postgres: no role bindings of kind %q", kind)
	}
	_, err := s.q.Exec(ctx, `DELETE FROM `+table+` WHERE role = $1`, slug)
	return mapErr(err)
}

func (s *Store) LockRoleKind(ctx context.Context, kind string) error {
	_, err := s.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('roles:' || $1))`, kind)
	return mapErr(err)
}

func (s *Store) CountRoleBindingsOfKind(ctx context.Context, kind string) (map[string]int, error) {
	table, ok := roleBindingTables[kind]
	if !ok {
		return nil, fmt.Errorf("postgres: no role bindings of kind %q", kind)
	}
	rows, err := s.q.Query(ctx, `SELECT role, count(*) FROM `+table+` GROUP BY role`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var role string
		var n int
		if err := rows.Scan(&role, &n); err != nil {
			return nil, mapErr(err)
		}
		out[role] = n
	}
	return out, mapErr(rows.Err())
}
