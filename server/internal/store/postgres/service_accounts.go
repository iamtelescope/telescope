package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const serviceAccountColumns = `id, uid, username, is_active, description, created_by, created_at, managed_by`

var serviceAccountSelect = serviceAccountColumns + ", " + etagColumn("users", "last_login_at", "provider_login")

func (s *Store) CreateServiceAccount(ctx context.Context, in store.CreateServiceAccountParams) (store.ServiceAccount, error) {
	var out store.ServiceAccount
	err := pgxscan.Get(ctx, s.q, &out, `
		WITH u AS (
			INSERT INTO users (username, kind, is_active, description, created_by, managed_by)
			VALUES ($1, 'service_account', TRUE, $2, NULLIF($3::bigint, 0), $5)
			RETURNING `+serviceAccountColumns+`
		), owner AS (
			INSERT INTO service_account_role_bindings (user_id, user_kind, service_account_id, role)
			SELECT c.id, c.kind, u.id, $4 FROM u, users c WHERE c.id = $3
		)
		SELECT `+serviceAccountColumns+` FROM u`,
		in.Username, in.Description, in.CreatedBy, in.OwnerRole, in.ManagedBy)
	if err != nil {
		return store.ServiceAccount{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) GetServiceAccountByUsername(ctx context.Context, username string) (store.ServiceAccount, error) {
	var out store.ServiceAccount
	err := pgxscan.Get(ctx, s.q, &out, `
		SELECT `+serviceAccountSelect+`
		FROM users
		WHERE username = $1 AND kind = 'service_account'`, username)
	if err != nil {
		return store.ServiceAccount{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateServiceAccount(ctx context.Context, in store.UpdateServiceAccountParams) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE users SET
			description = COALESCE($2, description),
			is_active   = COALESCE($3, is_active),
			managed_by  = COALESCE($4, managed_by),
			updated_at  = now()
		WHERE id = $1 AND kind = 'service_account'`,
		in.ID, in.Description, in.IsActive, in.ManagedBy)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

var serviceAccountListColumns = `u.id, u.uid, u.username, u.is_active, u.description, u.created_by, u.created_at, u.managed_by, ` + etagColumn("u", "last_login_at", "provider_login") + `,
	cb.username AS created_by_username,
	(SELECT count(*) FROM api_tokens t WHERE t.user_id = u.id) AS token_count,
	(SELECT max(t.last_used_at) FROM api_tokens t WHERE t.user_id = u.id) AS token_last_used_at,
	(SELECT count(*) FROM service_account_role_bindings b
		WHERE b.service_account_id = u.id AND b.role = 'tlsc-owner' AND b.user_kind = 'user') AS owner_users,
	(SELECT count(*) FROM service_account_role_bindings b
		WHERE b.service_account_id = u.id AND b.role = 'tlsc-owner' AND b.group_id IS NOT NULL) AS owner_groups,
	(SELECT count(*) FROM service_account_role_bindings b
		WHERE b.service_account_id = u.id AND b.role = 'tlsc-owner' AND b.user_kind = 'service_account') AS owner_accounts`

func serviceAccountSortColumn(key store.ServiceAccountSort) string {
	switch key {
	case store.ServiceAccountSortCreated:
		return "u.created_at"
	case store.ServiceAccountSortLastUsed:
		return "COALESCE((SELECT max(t.last_used_at) FROM api_tokens t WHERE t.user_id = u.id), '-infinity')"
	default:
		return "lower(u.username)"
	}
}

func (s *Store) ListServiceAccountsPage(ctx context.Context, in store.ServiceAccountListParams) ([]store.ServiceAccountListRow, int, error) {
	var args sqlArgs
	where := whereSQL(
		"u.kind = 'service_account'",
		visibilityClause(&args, in.Visibility, "u.id", "service_account_role_bindings", "service_account_id"),
		searchClause(&args, in.Search, "u.username", "u.description"),
		filterClause(in.Where),
	)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM users u LEFT JOIN users cb ON cb.id = u.created_by`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.ServiceAccountListRow{}, 0, nil
	}

	query := `SELECT ` + serviceAccountListColumns + `
		FROM users u LEFT JOIN users cb ON cb.id = u.created_by` +
		where +
		orderSQL(searchRank(&args, in.Search, "u.username"), orderColumn(in.OrderColumn, serviceAccountSortColumn(in.Sort)), in.Desc, "u.id") +
		windowSQL(&args, in.Window)

	rows := []store.ServiceAccountListRow{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) ListServiceAccountRoleBindingsByAccount(ctx context.Context, accountID int64) ([]store.ServiceAccountRoleBinding, error) {
	return s.ListServiceAccountRoleBindingsByAccounts(ctx, []int64{accountID})
}

func (s *Store) ListServiceAccountRoleBindingsByAccounts(ctx context.Context, accountIDs []int64) ([]store.ServiceAccountRoleBinding, error) {
	rows := []store.ServiceAccountRoleBinding{}
	if len(accountIDs) == 0 {
		return rows, nil
	}
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, service_account_id, role
		FROM service_account_role_bindings
		WHERE service_account_id = ANY($1)
		ORDER BY id
	`, accountIDs); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) ListServiceAccountRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error) {
	return s.listRoleBindingsPage(ctx, store.RoleBindingObjectServiceAccount, in)
}

const serviceAccountGraphLockKey int64 = 0x73_61_67_72_61_70_68

func (s *Store) withServiceAccountGraphLock(ctx context.Context, fn func(ps *Store) error) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if err := ps.LockServiceAccountGraph(ctx); err != nil {
			return err
		}
		return fn(ps)
	})
}

func (s *Store) LockServiceAccountGraph(ctx context.Context) error {
	if _, err := s.q.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", serviceAccountGraphLockKey); err != nil {
		return fmt.Errorf("postgres: service account graph lock: %w", err)
	}
	return nil
}

func (s *Store) serviceAccountCycle(ctx context.Context, actors, targets []int64) error {
	if len(actors) == 0 || len(targets) == 0 {
		return nil
	}
	var found []struct {
		Actor  string `db:"actor"`
		Target string `db:"target"`
	}
	err := pgxscan.Select(ctx, s.q, &found, `
		WITH RECURSIVE edges(actor, target) AS (
			SELECT b.user_id, b.service_account_id
			FROM service_account_role_bindings b
			WHERE b.user_kind = 'service_account'
			UNION
			SELECT ug.user_id, b.service_account_id
			FROM service_account_role_bindings b
			JOIN user_groups ug ON ug.group_id = b.group_id
			JOIN users m ON m.id = ug.user_id AND m.kind = 'service_account'
		), reach(start, node) AS (
			SELECT t, t FROM unnest($1::bigint[]) AS t
			UNION
			SELECT r.start, e.target FROM reach r JOIN edges e ON e.actor = r.node
		)
		SELECT a.username AS actor, t.username AS target
		FROM reach r
		JOIN users a ON a.id = r.node
		JOIN users t ON t.id = r.start
		WHERE r.node = ANY($2::bigint[])
		ORDER BY lower(a.username), lower(t.username)
		LIMIT 1`, targets, actors)
	if err != nil {
		return mapErr(err)
	}
	if len(found) > 0 {
		return &store.ServiceAccountCycleError{Actor: found[0].Actor, Target: found[0].Target}
	}
	return nil
}

func (s *Store) GrantServiceAccountRoleToUser(ctx context.Context, accountID, userID int64, role string) error {
	return s.withServiceAccountGraphLock(ctx, func(ps *Store) error {
		var kind string
		if err := ps.q.QueryRow(ctx, `SELECT kind FROM users WHERE id = $1`, userID).Scan(&kind); err != nil {
			return mapErr(err)
		}
		if kind == store.UserKindServiceAccount {
			if err := ps.serviceAccountCycle(ctx, []int64{userID}, []int64{accountID}); err != nil {
				return err
			}
		}
		_, err := ps.q.Exec(ctx, `
			INSERT INTO service_account_role_bindings (user_id, user_kind, service_account_id, role)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT DO NOTHING
		`, userID, kind, accountID, role)
		return mapErr(err)
	})
}

func (s *Store) GrantServiceAccountRoleToGroup(ctx context.Context, accountID, groupID int64, role string) error {
	return s.withServiceAccountGraphLock(ctx, func(ps *Store) error {
		var members []int64
		if err := pgxscan.Select(ctx, ps.q, &members, `
			SELECT ug.user_id FROM user_groups ug JOIN users u ON u.id = ug.user_id
			WHERE ug.group_id = $1 AND u.kind = 'service_account'
		`, groupID); err != nil {
			return mapErr(err)
		}
		if err := ps.serviceAccountCycle(ctx, members, []int64{accountID}); err != nil {
			return err
		}
		_, err := ps.q.Exec(ctx, `
			INSERT INTO service_account_role_bindings (group_id, service_account_id, role)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING
		`, groupID, accountID, role)
		return mapErr(err)
	})
}

func (s *Store) RevokeServiceAccountRoleFromUser(ctx context.Context, accountID, userID int64, role string) (int, error) {
	tag, err := s.q.Exec(ctx, `
		DELETE FROM service_account_role_bindings
		WHERE user_id = $1 AND service_account_id = $2 AND role = $3
	`, userID, accountID, role)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) RevokeServiceAccountRoleFromGroup(ctx context.Context, accountID, groupID int64, role string) (int, error) {
	tag, err := s.q.Exec(ctx, `
		DELETE FROM service_account_role_bindings
		WHERE group_id = $1 AND service_account_id = $2 AND role = $3
	`, groupID, accountID, role)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

const serviceAccountGrants = `(
	SELECT 'global' AS kind, NULL::bigint AS object_id, '' AS object_slug, '' AS object_name, b.role, b.managed_by
	FROM global_role_bindings b WHERE b.user_id = $1
	UNION ALL
	SELECT 'source', s.id, s.slug, s.name, b.role, b.managed_by
	FROM source_role_bindings b JOIN sources s ON s.id = b.source_id WHERE b.user_id = $1
	UNION ALL
	SELECT 'connection', c.id, c.slug, c.name, b.role, b.managed_by
	FROM connection_role_bindings b JOIN connections c ON c.id = b.connection_id WHERE b.user_id = $1
	UNION ALL
	SELECT 'group', g.id, g.slug, g.name, '', ''
	FROM user_groups ug JOIN groups g ON g.id = ug.group_id WHERE ug.user_id = $1
) gr`

func serviceAccountGrantSortColumn(key store.ServiceAccountGrantSort) (string, string) {
	switch key {
	case store.ServiceAccountGrantSortObject:
		return "lower(gr.object_name)", "gr.kind ASC, gr.role ASC, gr.object_id"
	case store.ServiceAccountGrantSortRole:
		return "gr.role", "gr.kind ASC, lower(gr.object_name) ASC, gr.object_id"
	default:
		return "gr.kind", "lower(gr.object_name) ASC, gr.role ASC, gr.object_id"
	}
}

func (s *Store) ListServiceAccountGrantsPage(ctx context.Context, in store.ServiceAccountGrantListParams) ([]store.ServiceAccountGrant, int, error) {
	var args sqlArgs
	args.add(in.ServiceAccountID)
	where := whereSQL(searchClause(&args, in.Search, "gr.object_name", "gr.object_slug", "gr.role"))

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM `+serviceAccountGrants+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.ServiceAccountGrant{}, 0, nil
	}

	column, tiebreak := serviceAccountGrantSortColumn(in.Sort)
	query := `SELECT gr.kind, gr.object_id, gr.object_slug, gr.object_name, gr.role, gr.managed_by FROM ` + serviceAccountGrants +
		where +
		orderSQL(searchRank(&args, in.Search, "gr.object_name"), column, in.Desc, tiebreak) +
		windowSQL(&args, in.Window)

	rows := []store.ServiceAccountGrant{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func backedServiceAccounts(args *sqlArgs, name string, loss store.OwnerLoss) string {
	keep := []string{"b.role = 'tlsc-owner'"}
	dropped := func(column string, ids []int64) {
		if len(ids) == 0 {
			return
		}
		cond := "NOT COALESCE(" + column + " = ANY(" + args.add(ids) + "::bigint[]), FALSE)"
		if loss.AccountID != 0 {
			cond = "(" + cond + " OR b.service_account_id <> " + args.add(loss.AccountID) + ")"
		}
		keep = append(keep, cond)
	}
	dropped("b.user_id", loss.OwnerUserIDs)
	dropped("b.group_id", loss.GroupIDs)
	notMember := func(col string) string {
		if loss.MemberUserID == 0 {
			return ""
		}
		return " AND " + col + " <> " + args.add(loss.MemberUserID)
	}
	kept := strings.Join(keep, " AND ")
	return name + `(id) AS (
		SELECT b.service_account_id FROM service_account_role_bindings b
		WHERE ` + kept + ` AND (
			(b.user_kind = 'user' AND EXISTS (
				SELECT 1 FROM users ou WHERE ou.id = b.user_id AND ou.is_active` + notMember("ou.id") + `
			)) OR
			(b.group_id IS NOT NULL AND EXISTS (
				SELECT 1 FROM user_groups ug JOIN users gu ON gu.id = ug.user_id
				WHERE ug.group_id = b.group_id AND gu.is_active AND gu.kind = 'user'` + notMember("gu.id") + `
			))
		)
		UNION
		SELECT b.service_account_id FROM service_account_role_bindings b
		JOIN ` + name + ` k ON k.id = b.user_id
		JOIN users so ON so.id = b.user_id AND so.is_active` + notMember("so.id") + `
		WHERE ` + kept + ` AND b.user_kind = 'service_account'
	)`
}

func (s *Store) ServiceAccountHasActiveOwner(ctx context.Context, accountID int64) (bool, error) {
	var args sqlArgs
	backed := backedServiceAccounts(&args, "backed", store.OwnerLoss{})
	var out bool
	err := s.q.QueryRow(ctx, `WITH RECURSIVE `+backed+`
		SELECT EXISTS (SELECT 1 FROM backed WHERE id = `+args.add(accountID)+`)`, args...).Scan(&out)
	return out, mapErr(err)
}

func (s *Store) ListServiceAccountsOrphanedBy(ctx context.Context, in store.OwnerLoss) ([]store.ServiceAccountRef, error) {
	var args sqlArgs
	before := backedServiceAccounts(&args, "before", store.OwnerLoss{})
	after := backedServiceAccounts(&args, "after", in)
	rows := []store.ServiceAccountRef{}
	err := pgxscan.Select(ctx, s.q, &rows, `WITH RECURSIVE `+before+`, `+after+`
		SELECT u.id, u.username FROM users u
		WHERE u.kind = 'service_account'
			AND u.id IN (SELECT id FROM before)
			AND u.id NOT IN (SELECT id FROM after)
		ORDER BY lower(u.username)`, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}
