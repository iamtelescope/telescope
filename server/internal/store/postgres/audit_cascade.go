package postgres

import (
	"context"
	"fmt"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

var bindingTables = map[store.RoleBindingObject][2]string{
	store.RoleBindingObjectGlobal:         {"global_role_bindings", ""},
	store.RoleBindingObjectConnection:     {"connection_role_bindings", "connection_id"},
	store.RoleBindingObjectSource:         {"source_role_bindings", "source_id"},
	store.RoleBindingObjectServiceAccount: {"service_account_role_bindings", "service_account_id"},
}

func (s *Store) RevokeRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (int, error) {
	t, ok := bindingTables[object]
	if !ok {
		return 0, fmt.Errorf("postgres: unknown role binding object %q", object)
	}
	if err := s.LockRoleBindings(ctx, object, key.ObjectID); err != nil {
		return 0, err
	}
	var args sqlArgs
	where := "role = " + args.add(key.Role)
	switch {
	case key.GroupID != nil:
		where += " AND group_id = " + args.add(*key.GroupID)
	case key.UserID != nil:
		where += " AND user_id = " + args.add(*key.UserID)
	default:
		return 0, fmt.Errorf("postgres: role binding key without a subject")
	}
	if t[1] != "" {
		where += " AND " + t[1] + " = " + args.add(key.ObjectID)
	}
	if key.UID != "" {
		where += " AND uid = " + args.add(key.UID) + "::uuid"
	}
	tag, err := s.q.Exec(ctx, `DELETE FROM `+t[0]+` WHERE `+where, args...)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) ListBindingsHeldBy(ctx context.Context, userID, groupID *int64) ([]store.HeldBinding, error) {
	col, id := "user_id", userID
	if groupID != nil {
		col, id = "group_id", groupID
	}
	if id == nil {
		return nil, fmt.Errorf("postgres: held bindings need a user or a group")
	}
	var out []store.HeldBinding
	err := pgxscan.Select(ctx, s.q, &out, `
		SELECT 'connection' AS object, c.id AS object_id, c.slug AS object_slug, b.role
		FROM connection_role_bindings b JOIN connections c ON c.id = b.connection_id WHERE b.`+col+` = $1
		UNION ALL
		SELECT 'source', x.id, x.slug, b.role
		FROM source_role_bindings b JOIN sources x ON x.id = b.source_id WHERE b.`+col+` = $1
		UNION ALL
		SELECT 'service_account', u.id, u.username, b.role
		FROM service_account_role_bindings b JOIN users u ON u.id = b.service_account_id WHERE b.`+col+` = $1
		UNION ALL
		SELECT 'global', NULL::BIGINT, '', b.role
		FROM global_role_bindings b WHERE b.`+col+` = $1
		ORDER BY 1, 3, 4
	`, *id)
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) ListGuardrailOverridesBySubject(ctx context.Context, subjectID int64) ([]store.GuardrailOverrideRow, error) {
	var out []store.GuardrailOverrideRow
	if err := pgxscan.Select(ctx, s.q, &out,
		`SELECT * FROM (`+guardrailOverridesSQL+`) x WHERE subject_id = $1 ORDER BY level, slug`, subjectID); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) ListGroupMemberRefs(ctx context.Context, groupID int64) ([]store.MemberRef, error) {
	var out []store.MemberRef
	if err := pgxscan.Select(ctx, s.q, &out, `
		SELECT u.id, u.kind, u.username, ug.uid::text AS uid
		FROM user_groups ug JOIN users u ON u.id = ug.user_id
		WHERE ug.group_id = $1
		ORDER BY u.username
	`, groupID); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) ListGroupsOf(ctx context.Context, userID int64) ([]store.Group, error) {
	var out []store.Group
	if err := pgxscan.Select(ctx, s.q, &out, `
		SELECT g.id, g.uid, g.slug, g.name, g.created_at, g.updated_at
		FROM groups g JOIN user_groups ug ON ug.group_id = g.id
		WHERE ug.user_id = $1
		ORDER BY g.slug
	`, userID); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) ListGroupsGrantedBy(ctx context.Context, userID int64, grantedBy string) ([]store.Group, error) {
	var out []store.Group
	if err := pgxscan.Select(ctx, s.q, &out, `
		SELECT g.id, g.uid, g.slug, g.name, g.created_at, g.updated_at
		FROM groups g JOIN user_groups ug ON ug.group_id = g.id
		WHERE ug.user_id = $1 AND ug.granted_by = $2
		ORDER BY g.slug
	`, userID, grantedBy); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) MarkGroupGrantedBy(ctx context.Context, groupID, userID int64, grantedBy string) error {
	_, err := s.q.Exec(ctx,
		`UPDATE user_groups SET granted_by = $3 WHERE group_id = $1 AND user_id = $2`,
		groupID, userID, grantedBy)
	return mapErr(err)
}

func (s *Store) LockUser(ctx context.Context, id int64) error {
	var got int64
	return mapErr(s.q.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&got))
}

func (s *Store) LockGroup(ctx context.Context, id int64) error {
	var got int64
	return mapErr(s.q.QueryRow(ctx, `SELECT id FROM groups WHERE id = $1 FOR UPDATE`, id).Scan(&got))
}

func (s *Store) GetAPITokensForUpdate(ctx context.Context, userID int64, slugs []string) ([]store.APIToken, error) {
	var out []store.APIToken
	if err := pgxscan.Select(ctx, s.q, &out, `
		SELECT `+apiTokenColumns+`
		FROM api_tokens
		WHERE user_id = $1 AND ($2::TEXT[] IS NULL OR (slug = ANY($2) AND origin = 'key'))
		ORDER BY slug
		FOR UPDATE
	`, userID, slugs); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) CountUserSessions(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1`, userID).Scan(&n)
	return n, mapErr(err)
}

func (s *Store) PurgeAuditEvents(ctx context.Context, p store.AuditPurge) (int, error) {
	pick := `SELECT id FROM audit_events WHERE category = $1 AND time < $2 ORDER BY id LIMIT $3`
	if p.OfDeletedOnly {
		pick = `SELECT e.id FROM audit_events e
			JOIN audit_deletions d ON d.target_kind = e.target_kind AND d.target_id = e.target_id
			WHERE e.category = $1 AND d.deleted_at < $2 ORDER BY e.id LIMIT $3`
	}
	tag, err := s.q.Exec(ctx, `DELETE FROM audit_events WHERE id IN (`+pick+`)`, p.Category, p.Before, p.Limit)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}
