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

type globalRoles struct {
	slugs    []string
	managers map[string]string
}

func orNoRoles(slugs []string) []string {
	if slugs == nil {
		return []string{}
	}
	return slugs
}

func selectGlobalRoles(ctx context.Context, q querier, subjectColumn string, ids []int64) (map[int64]globalRoles, error) {
	if len(ids) == 0 {
		return map[int64]globalRoles{}, nil
	}
	var rows []struct {
		SubjectID int64  `db:"subject_id"`
		Role      string `db:"role"`
		ManagedBy string `db:"managed_by"`
	}
	err := pgxscan.Select(ctx, q, &rows, `
		SELECT `+subjectColumn+` AS subject_id, role, managed_by
		FROM global_role_bindings
		WHERE `+subjectColumn+` = ANY($1)
		ORDER BY 1, 2
	`, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make(map[int64]globalRoles, len(ids))
	for _, r := range rows {
		held := out[r.SubjectID]
		held.slugs = append(held.slugs, r.Role)
		if r.ManagedBy != "" {
			if held.managers == nil {
				held.managers = map[string]string{}
			}
			held.managers[r.Role] = r.ManagedBy
		}
		out[r.SubjectID] = held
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
