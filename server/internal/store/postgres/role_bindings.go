package postgres

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

func (s *Store) GrantGlobalRoleToGroup(ctx context.Context, groupID int64, role string) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)

		var exists int
		err := ps.q.QueryRow(ctx,
			`SELECT 1 FROM groups WHERE id = $1`, groupID).Scan(&exists)
		if err != nil {
			return mapErr(err)
		}

		_, err = ps.q.Exec(ctx, `
			INSERT INTO global_role_bindings (group_id, role)
			VALUES ($1, $2)
			ON CONFLICT DO NOTHING
		`, groupID, role)
		if err != nil {
			return mapErr(err)
		}
		return nil
	})
}

func (s *Store) RevokeGlobalRoleFromGroup(ctx context.Context, groupID int64, role string) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)

		var exists int
		err := ps.q.QueryRow(ctx,
			`SELECT 1 FROM groups WHERE id = $1`, groupID).Scan(&exists)
		if err != nil {
			return mapErr(err)
		}
		_, err = ps.q.Exec(ctx,
			`DELETE FROM global_role_bindings WHERE group_id = $1 AND role = $2`,
			groupID, role)
		if err != nil {
			return mapErr(err)
		}
		return nil
	})
}

func (s *Store) GrantGlobalRoleToUser(ctx context.Context, userID int64, role string) error {
	tag, err := s.q.Exec(ctx, `
		INSERT INTO global_role_bindings (user_id, role)
		SELECT id, $2 FROM users WHERE id = $1
		ON CONFLICT DO NOTHING`,
		userID, role)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var exists int
		if err := s.q.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1`, userID).Scan(&exists); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

func (s *Store) RevokeGlobalRoleFromUser(ctx context.Context, userID int64, role string) error {
	var exists int
	if err := s.q.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1`, userID).Scan(&exists); err != nil {
		return mapErr(err)
	}
	_, err := s.q.Exec(ctx,
		`DELETE FROM global_role_bindings WHERE user_id = $1 AND role = $2`,
		userID, role)
	return mapErr(err)
}

func selectUserGlobalRoles(ctx context.Context, q querier, userIDs []int64) (map[int64][]string, error) {
	if len(userIDs) == 0 {
		return map[int64][]string{}, nil
	}
	var rows []struct {
		UserID int64  `db:"user_id"`
		Role   string `db:"role"`
	}
	err := pgxscan.Select(ctx, q, &rows, `
		SELECT user_id, role
		FROM global_role_bindings
		WHERE user_id = ANY($1)
		ORDER BY user_id, role
	`, userIDs)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make(map[int64][]string, len(userIDs))
	for _, r := range rows {
		out[r.UserID] = append(out[r.UserID], r.Role)
	}
	return out, nil
}

func (s *Store) AddUserToGroupWithGlobalRole(ctx context.Context, userID int64, groupSlug, role string) error {
	tag, err := s.q.Exec(ctx, `
		WITH g AS (
			INSERT INTO groups (slug, name) VALUES ($2, $2)
			ON CONFLICT (slug) DO UPDATE SET slug = EXCLUDED.slug
			RETURNING id
		), bound AS (
			INSERT INTO global_role_bindings (group_id, role)
			SELECT id, $3 FROM g
			ON CONFLICT DO NOTHING
		)
		INSERT INTO user_groups (user_id, group_id)
		SELECT u.id, g.id FROM users u CROSS JOIN g WHERE u.id = $1
		ON CONFLICT (user_id, group_id) DO UPDATE SET user_id = EXCLUDED.user_id`,
		userID, groupSlug, role)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) ListGlobalRoleBindings(ctx context.Context) ([]store.GlobalRoleBinding, error) {
	var rows []store.GlobalRoleBinding
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, role
		FROM global_role_bindings
	`)
	if err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) ListGlobalRoleBindingsForSubject(ctx context.Context, userID int64, groupIDs []int64) ([]store.GlobalRoleBinding, error) {
	var rows []store.GlobalRoleBinding
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, role
		FROM global_role_bindings
		WHERE user_id = $1 OR group_id = ANY($2)
	`, userID, groupIDs)
	if err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) CountGlobalRoleBindings(ctx context.Context) ([]store.GlobalRoleBindingCount, error) {
	var rows []store.GlobalRoleBindingCount
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT role,
		       count(*) FILTER (WHERE user_id  IS NOT NULL)::int AS users,
		       count(*) FILTER (WHERE group_id IS NOT NULL)::int AS groups
		FROM global_role_bindings
		GROUP BY role
		ORDER BY role
	`)
	if err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}
