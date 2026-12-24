package postgres

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

func (s *Store) ListGroups(ctx context.Context) ([]store.Group, error) {
	var rows []store.Group
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT `+groupSelect+` FROM groups ORDER BY id`); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

var groupSelect = "id, uid, slug, name, created_at, updated_at, managed_by, " + etagColumn("groups")

const groupUserCount = `(SELECT count(*) FROM user_groups ug WHERE ug.group_id = g.id)`

func groupSortColumn(key store.GroupSort) string {
	switch key {
	case store.GroupSortUserCount:
		return groupUserCount
	case store.GroupSortSlug:
		return "g.slug"
	case store.GroupSortCreatedAt:
		return "g.created_at"
	case store.GroupSortUpdatedAt:
		return "g.updated_at"
	default:
		return "lower(g.name)"
	}
}

func (s *Store) ListGroupsPage(ctx context.Context, in store.GroupListParams) ([]store.GroupSummary, int, error) {
	var args sqlArgs
	var member string
	if in.MemberName != "" {
		member = "EXISTS (SELECT 1 FROM user_groups mg JOIN users mu ON mu.id = mg.user_id WHERE mg.group_id = g.id AND mu.kind = " +
			args.add(in.MemberKind) + " AND mu.username = " + args.add(in.MemberName) + ")"
	}
	where := whereSQL(searchClause(&args, in.Search, "g.name", "g.slug"), member, filterClause(in.Where))

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM groups g`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.GroupSummary{}, 0, nil
	}

	query := `SELECT g.id, g.uid, g.slug, g.name, g.created_at, g.updated_at, g.managed_by, ` + etagColumn("g") + `, ` + groupUserCount + ` AS user_count FROM groups g` +
		where +
		orderSQL(searchRank(&args, in.Search, "g.name"), orderColumn(in.OrderColumn, groupSortColumn(in.Sort)), in.Desc, "g.id") +
		windowSQL(&args, in.Window)

	rows := []store.GroupSummary{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) GetGroupWithDetailsByID(ctx context.Context, id int64) (store.GroupWithDetails, error) {
	var g store.GroupSummary
	err := pgxscan.Get(ctx, s.q, &g,
		`SELECT g.id, g.uid, g.slug, g.name, g.created_at, g.updated_at, g.managed_by, `+etagColumn("g")+`, `+groupUserCount+` AS user_count FROM groups g WHERE g.id = $1`, id)
	if err != nil {
		return store.GroupWithDetails{}, mapErr(err)
	}
	roles, err := selectGlobalRoles(ctx, s.q, "group_id", []int64{id})
	if err != nil {
		return store.GroupWithDetails{}, err
	}
	out := store.GroupWithDetails{Group: store.Group{ID: g.ID, UID: g.UID, Slug: g.Slug, Name: g.Name, ManagedBy: g.ManagedBy, Etag: g.Etag, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt}, UserCount: g.UserCount, Roles: orNoRoles(roles[id].slugs), RoleManagers: roles[id].managers}
	return out, nil
}

func (s *Store) ListGroupMembersPage(ctx context.Context, in store.GroupMemberListParams) ([]store.GroupMember, int, error) {
	var args sqlArgs
	where := whereSQL(
		"ug.group_id = "+args.add(in.GroupID),
		searchClause(&args, in.Search, "u.username", "u.first_name", "u.last_name", userFullName),
		filterClause(in.Where),
	)
	from := ` FROM user_groups ug JOIN users u ON u.id = ug.user_id`

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.GroupMember{}, 0, nil
	}

	column := userSortColumn(in.Sort)
	if in.Sort == store.UserSortJoinedAt {
		column = "ug.created_at"
	}
	column = orderColumn(in.OrderColumn, column)
	query := `SELECT u.id, u.username, u.kind, u.first_name, u.last_name, u.is_active, u.last_login_at, ug.created_at AS joined_at, ug.uid::text AS uid, COALESCE(u.provider, '') AS provider, u.provider_login` + from +
		where +
		orderSQL(searchRank(&args, in.Search, "u.username"), column, in.Desc, "u.id") +
		windowSQL(&args, in.Window)

	rows := []store.GroupMember{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) ListAllGroupMembers(ctx context.Context, groupID int64) ([]store.GroupMember, error) {
	rows := []store.GroupMember{}
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT u.id, u.username, u.kind, u.first_name, u.last_name, u.is_active, u.last_login_at, ug.created_at AS joined_at, ug.uid::text AS uid, COALESCE(u.provider, '') AS provider, u.provider_login
		FROM user_groups ug JOIN users u ON u.id = ug.user_id
		WHERE ug.group_id = $1
		ORDER BY u.username
	`, groupID); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) GroupMembersRevision(ctx context.Context, groupID int64) (string, error) {
	var uids []string
	if err := pgxscan.Select(ctx, s.q, &uids, `SELECT uid::text FROM user_groups WHERE group_id = $1`, groupID); err != nil {
		return "", mapErr(err)
	}
	return store.ListRevision(uids), nil
}

func (s *Store) GroupSlugExists(ctx context.Context, slug string) (bool, error) {
	var exists bool
	if err := s.q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM groups WHERE slug = $1)`, slug).Scan(&exists); err != nil {
		return false, mapErr(err)
	}
	return exists, nil
}

func (s *Store) CreateGroup(ctx context.Context, slug, name string) (store.Group, error) {
	var g store.Group
	err := pgxscan.Get(ctx, s.q, &g,
		`INSERT INTO groups (slug, name) VALUES ($1, $2) RETURNING `+groupSelect, slug, name)
	if err != nil {
		return store.Group{}, mapErr(err)
	}
	return g, nil
}

func (s *Store) EnsureGroup(ctx context.Context, slug string) (bool, error) {
	tag, err := s.q.Exec(ctx,
		`INSERT INTO groups (slug, name) VALUES ($1, $1) ON CONFLICT (slug) DO NOTHING`, slug)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) SetGroupManagedBy(ctx context.Context, id int64, managedBy string) error {
	tag, err := s.q.Exec(ctx,
		`UPDATE groups SET managed_by = $2, updated_at = now() WHERE id = $1`, id, managedBy)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) UpdateGroupName(ctx context.Context, id int64, name string) error {
	tag, err := s.q.Exec(ctx,
		`UPDATE groups SET name = $2, updated_at = now() WHERE id = $1`, id, name)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) AddUsersToGroup(ctx context.Context, groupID int64, userIDs []int64) error {
	return s.withServiceAccountGraphLock(ctx, func(ps *Store) error {
		var exists int
		err := ps.q.QueryRow(ctx,
			`SELECT 1 FROM groups WHERE id = $1`, groupID).Scan(&exists)
		if err != nil {
			return mapErr(err)
		}

		if len(userIDs) == 0 {
			return nil
		}

		var accounts, targets []int64
		if err := pgxscan.Select(ctx, ps.q, &accounts,
			`SELECT id FROM users WHERE id = ANY($1) AND kind = 'service_account'`, userIDs); err != nil {
			return mapErr(err)
		}
		if len(accounts) > 0 {
			if err := pgxscan.Select(ctx, ps.q, &targets,
				`SELECT DISTINCT service_account_id FROM service_account_role_bindings WHERE group_id = $1`, groupID); err != nil {
				return mapErr(err)
			}
			if err := ps.serviceAccountCycle(ctx, accounts, targets); err != nil {
				return err
			}
		}

		_, err = ps.q.Exec(ctx, `
			INSERT INTO user_groups (user_id, group_id)
			SELECT id, $1 FROM users WHERE id = ANY($2)
			ON CONFLICT (user_id, group_id) DO NOTHING
		`, groupID, userIDs)
		if err != nil {
			return mapErr(err)
		}
		return nil
	})
}

func (s *Store) RemoveUsersFromGroup(ctx context.Context, groupID int64, userIDs []int64) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)

		var exists int
		err := ps.q.QueryRow(ctx,
			`SELECT 1 FROM groups WHERE id = $1`, groupID).Scan(&exists)
		if err != nil {
			return mapErr(err)
		}
		if len(userIDs) == 0 {
			return nil
		}
		_, err = ps.q.Exec(ctx,
			`DELETE FROM user_groups WHERE group_id = $1 AND user_id = ANY($2)`,
			groupID, userIDs)
		if err != nil {
			return mapErr(err)
		}
		return nil
	})
}

func (s *Store) DeleteGroup(ctx context.Context, id int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM groups WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) ListUsers(ctx context.Context) ([]store.User, error) {
	var rows []store.User
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT `+userSelect+` FROM users ORDER BY id`); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

var userColumnsQualified = qualifyColumns(userColumns, "u") + ", " + etagColumn("u", userEtagVolatile...)

const userFullName = `(u.first_name || ' ' || u.last_name)`

func userSortColumn(key store.UserSort) string {
	switch key {
	case store.UserSortFirstName:
		return "lower(u.first_name)"
	case store.UserSortLastName:
		return "lower(u.last_name)"
	case store.UserSortIsActive:
		return "u.is_active"
	case store.UserSortLastLogin:
		return "COALESCE(u.last_login_at, '-infinity')"
	default:
		return "lower(u.username)"
	}
}

func (s *Store) ListUsersPage(ctx context.Context, in store.UserListParams) ([]store.User, int, error) {
	var args sqlArgs
	search := searchClause(&args, in.Search, "u.username", "u.first_name", "u.last_name", userFullName)
	var excluded string
	if in.ExcludeGroupID > 0 {
		excluded = "NOT EXISTS (SELECT 1 FROM user_groups eg WHERE eg.user_id = u.id AND eg.group_id = " +
			args.add(in.ExcludeGroupID) + ")"
	}
	if search != "" && in.SearchGroupNames {
		search = "(" + search + " OR EXISTS (SELECT 1 FROM user_groups ug JOIN groups g ON g.id = ug.group_id" +
			" WHERE ug.user_id = u.id AND " + searchClause(&args, in.Search, "g.name", "g.slug") + "))"
	}
	kind := in.Kind
	if kind == "" {
		kind = store.UserKindUser
	}
	where := whereSQL("u.kind = "+args.add(kind), search, excluded, filterClause(in.Where))

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM users u`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.User{}, 0, nil
	}

	query := `SELECT ` + userColumnsQualified + ` FROM users u` +
		where +
		orderSQL(searchRank(&args, in.Search, "u.username"), orderColumn(in.OrderColumn, userSortColumn(in.Sort)), in.Desc, "u.id") +
		windowSQL(&args, in.Window)

	rows := []store.User{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

type userGroupRow struct {
	UserID    int64  `db:"user_id"`
	GroupID   int64  `db:"group_id"`
	GroupSlug string `db:"group_slug"`
	GroupName string `db:"group_name"`
}

func (s *Store) ListUsersWithGroupsPage(ctx context.Context, in store.UserListParams) ([]store.UserWithGroups, int, error) {
	users, total, err := s.ListUsersPage(ctx, in)
	if err != nil || len(users) == 0 {
		return []store.UserWithGroups{}, total, err
	}
	ids := make([]int64, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	var memberships []userGroupRow
	if err := pgxscan.Select(ctx, s.q, &memberships, `
		SELECT ug.user_id, g.id AS group_id, g.slug AS group_slug, g.name AS group_name
		FROM user_groups ug
		JOIN groups g ON g.id = ug.group_id
		WHERE ug.user_id = ANY($1)
		ORDER BY ug.user_id, g.name
	`, ids); err != nil {
		return nil, 0, mapErr(err)
	}
	byUser := make(map[int64][]store.GroupRef, len(users))
	for _, m := range memberships {
		byUser[m.UserID] = append(byUser[m.UserID], store.GroupRef{ID: m.GroupID, Slug: m.GroupSlug, Name: m.GroupName})
	}
	out := make([]store.UserWithGroups, len(users))
	for i, u := range users {
		groups := byUser[u.ID]
		if groups == nil {
			groups = []store.GroupRef{}
		}
		out[i] = store.UserWithGroups{User: u, Groups: groups}
	}
	out, err = withUserGlobalRoles(ctx, s.q, out)
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

type joinedUserGroup struct {
	store.User
	GroupID   *int64  `db:"group_id"`
	GroupSlug *string `db:"group_slug"`
	GroupName *string `db:"group_name"`
}

func (s *Store) ListUsersWithGroups(ctx context.Context) ([]store.UserWithGroups, error) {
	var rows []joinedUserGroup
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT
			u.id, u.uid, u.username, u.kind, u.first_name, u.last_name, u.provider, u.provider_user_id, u.provider_login, u.password_hash,
			u.is_active, u.created_at, u.updated_at, u.last_login_at, u.avatar_url,
			u.invite_expires_at, u.managed_by, `+etagColumn("u", userEtagVolatile...)+`,
			g.id   AS group_id,
			g.slug AS group_slug,
			g.name AS group_name
		FROM users u
		LEFT JOIN user_groups ug ON ug.user_id = u.id
		LEFT JOIN groups g       ON g.id = ug.group_id
		ORDER BY u.id, g.name
	`); err != nil {
		return nil, mapErr(err)
	}
	return withUserGlobalRoles(ctx, s.q, foldUserGroups(rows))
}

func withUserGlobalRoles(ctx context.Context, q querier, users []store.UserWithGroups) ([]store.UserWithGroups, error) {
	userIDs := make([]int64, len(users))
	var groupIDs []int64
	for i, u := range users {
		userIDs[i] = u.User.ID
		for _, g := range u.Groups {
			groupIDs = append(groupIDs, g.ID)
		}
	}
	userRoles, err := selectGlobalRoles(ctx, q, "user_id", userIDs)
	if err != nil {
		return nil, err
	}
	groupRoles, err := selectGlobalRoles(ctx, q, "group_id", groupIDs)
	if err != nil {
		return nil, err
	}
	for i := range users {
		own := userRoles[users[i].User.ID]
		users[i].Roles, users[i].RoleManagers = orNoRoles(own.slugs), own.managers
		for j := range users[i].Groups {
			users[i].Groups[j].Roles = orNoRoles(groupRoles[users[i].Groups[j].ID].slugs)
		}
	}
	return users, nil
}

func (s *Store) GetUserWithGroupsByID(ctx context.Context, id int64) (store.UserWithGroups, error) {
	var rows []joinedUserGroup
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT
			u.id, u.uid, u.username, u.kind, u.first_name, u.last_name, u.provider, u.provider_user_id, u.provider_login, u.password_hash,
			u.is_active, u.created_at, u.updated_at, u.last_login_at, u.avatar_url,
			u.invite_expires_at, u.managed_by, `+etagColumn("u", userEtagVolatile...)+`,
			g.id   AS group_id,
			g.slug AS group_slug,
			g.name AS group_name
		FROM users u
		LEFT JOIN user_groups ug ON ug.user_id = u.id
		LEFT JOIN groups g       ON g.id = ug.group_id
		WHERE u.id = $1
		ORDER BY g.name
	`, id); err != nil {
		return store.UserWithGroups{}, mapErr(err)
	}
	if len(rows) == 0 {
		return store.UserWithGroups{}, store.ErrNotFound
	}
	folded, err := withUserGlobalRoles(ctx, s.q, foldUserGroups(rows))
	if err != nil {
		return store.UserWithGroups{}, err
	}
	return folded[0], nil
}

func foldUserGroups(rows []joinedUserGroup) []store.UserWithGroups {
	out := make([]store.UserWithGroups, 0)
	byID := make(map[int64]int)
	for _, r := range rows {
		idx, ok := byID[r.User.ID]
		if !ok {
			out = append(out, store.UserWithGroups{
				User:   r.User,
				Groups: []store.GroupRef{},
			})
			idx = len(out) - 1
			byID[r.User.ID] = idx
		}
		if r.GroupID != nil && r.GroupName != nil {
			out[idx].Groups = append(out[idx].Groups, store.GroupRef{
				ID:   *r.GroupID,
				Slug: *r.GroupSlug,
				Name: *r.GroupName,
			})
		}
	}
	return out
}
