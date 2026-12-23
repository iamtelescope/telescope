package postgres

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

func (s *Store) GetGroupIDsBySlugs(ctx context.Context, slugs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(slugs))
	if len(slugs) == 0 {
		return out, nil
	}
	var rows []struct {
		ID   int64  `db:"id"`
		Slug string `db:"slug"`
	}
	if err := pgxscan.Select(ctx, s.q, &rows, `SELECT id, slug FROM groups WHERE slug = ANY($1)`, slugs); err != nil {
		return nil, mapErr(err)
	}
	for _, r := range rows {
		out[r.Slug] = r.ID
	}
	return out, nil
}

func (s *Store) GrantRoleBindings(ctx context.Context, object store.RoleBindingObject, objectID int64, keys []store.RoleBindingKey) error {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	users, groups, roles := make([]*int64, len(keys)), make([]*int64, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		users[i], groups[i], roles[i] = k.UserID, k.GroupID, k.Role
	}
	args := sqlArgs{users, groups, roles}
	columns, values := "user_id, group_id, role", "u.id, g.id, k.role"
	if t.objectFK != "" {
		columns += ", " + t.objectFK
		values += ", " + args.add(objectID) + "::bigint"
	}
	if object == store.RoleBindingObjectServiceAccount {
		columns += ", user_kind"
		values += ", u.kind"
	}
	insert := func(ps *Store) error {
		_, err := ps.q.Exec(ctx, `
			INSERT INTO `+t.name+` (`+columns+`)
			SELECT `+values+`
			FROM unnest($1::bigint[], $2::bigint[], $3::text[]) AS k(user_id, group_id, role)
			LEFT JOIN users u ON u.id = k.user_id
			LEFT JOIN groups g ON g.id = k.group_id
			WHERE u.id IS NOT NULL OR g.id IS NOT NULL
			ON CONFLICT DO NOTHING`, args...)
		return mapErr(err)
	}
	if object != store.RoleBindingObjectServiceAccount {
		return insert(s)
	}
	return s.withServiceAccountGraphLock(ctx, func(ps *Store) error {
		var actors []int64
		if err := pgxscan.Select(ctx, ps.q, &actors, `
			SELECT id FROM users WHERE id = ANY($1::bigint[]) AND kind = 'service_account'
			UNION
			SELECT ug.user_id FROM user_groups ug JOIN users u ON u.id = ug.user_id
			WHERE ug.group_id = ANY($2::bigint[]) AND u.kind = 'service_account'`, users, groups); err != nil {
			return mapErr(err)
		}
		if err := ps.serviceAccountCycle(ctx, actors, []int64{objectID}); err != nil {
			return err
		}
		return insert(ps)
	})
}

func (s *Store) RevokeRoleBindings(ctx context.Context, object store.RoleBindingObject, objectID int64, uids []string) ([]string, error) {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return nil, nil
	}
	args := sqlArgs{uids}
	where := whereSQL("b.uid = ANY($1::uuid[])", t.objectClause(&args, objectID))
	var gone []string
	if err := pgxscan.Select(ctx, s.q, &gone, `DELETE FROM `+t.name+` b`+where+` RETURNING b.uid::text`, args...); err != nil {
		return nil, mapErr(err)
	}
	return gone, nil
}
