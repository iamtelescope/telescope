package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

type roleBindingTable struct {
	name     string
	objectFK string
}

func roleBindingTableFor(object store.RoleBindingObject) (roleBindingTable, error) {
	switch object {
	case store.RoleBindingObjectGlobal:
		return roleBindingTable{name: "global_role_bindings"}, nil
	case store.RoleBindingObjectSource:
		return roleBindingTable{name: "source_role_bindings", objectFK: "source_id"}, nil
	case store.RoleBindingObjectConnection:
		return roleBindingTable{name: "connection_role_bindings", objectFK: "connection_id"}, nil
	case store.RoleBindingObjectServiceAccount:
		return roleBindingTable{name: "service_account_role_bindings", objectFK: "service_account_id"}, nil
	}
	return roleBindingTable{}, fmt.Errorf("postgres: unknown role binding object %q", object)
}

const (
	roleBindingSubjectKind = `COALESCE(u.kind, 'group')`
	roleBindingSubjectName = `COALESCE(u.username, g.slug)`
	roleBindingColumns     = `b.role, b.created_at, b.uid::text AS uid, b.managed_by, ` + roleBindingSubjectKind + ` AS subject_kind, ` + roleBindingSubjectName + ` AS subject_name,
		u.id AS user_id, u.username, u.kind AS user_kind, u.first_name, u.last_name, u.is_active, u.last_login_at,
		g.id AS group_id, g.slug AS group_slug, g.name AS group_name`
)

func (t roleBindingTable) from() string {
	return ` FROM ` + t.name + ` b LEFT JOIN users u ON u.id = b.user_id LEFT JOIN groups g ON g.id = b.group_id`
}

func (t roleBindingTable) objectClause(args *sqlArgs, objectID int64) string {
	if t.objectFK == "" {
		return ""
	}
	return "b." + t.objectFK + " = " + args.add(objectID)
}

func (s *Store) ListSourceRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error) {
	return s.listRoleBindingsPage(ctx, store.RoleBindingObjectSource, in)
}

func (s *Store) ListConnectionRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error) {
	return s.listRoleBindingsPage(ctx, store.RoleBindingObjectConnection, in)
}

func (s *Store) ListGlobalRoleBindingsPage(ctx context.Context, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error) {
	return s.listRoleBindingsPage(ctx, store.RoleBindingObjectGlobal, in)
}

func roleBindingNameColumn(in store.RoleBindingListParams) string {
	if in.BySlug {
		return roleBindingSubjectName
	}
	switch in.Subject {
	case store.RoleBindingSubjectGroup:
		return "lower(g.name)"
	case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount:
		return "lower(u.username)"
	}
	return "lower(" + roleBindingSubjectName + ")"
}

func roleBindingRankColumn(in store.RoleBindingListParams) string {
	if in.BySlug {
		return roleBindingSubjectName
	}
	switch in.Subject {
	case store.RoleBindingSubjectGroup:
		return "g.name"
	case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount:
		return "u.username"
	}
	return roleBindingSubjectName
}

func (s *Store) listRoleBindingsPage(ctx context.Context, object store.RoleBindingObject, in store.RoleBindingListParams) ([]store.RoleBindingRow, int, error) {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return nil, 0, err
	}
	var args sqlArgs
	var kind, name string
	if in.Subject != "" {
		kind = roleBindingSubjectKind + " = " + args.add(string(in.Subject))
		if in.SubjectName != "" {
			name = roleBindingSubjectName + " = " + args.add(in.SubjectName)
		}
	}
	search := searchClause(&args, in.Search, "u.username", "u.first_name", "u.last_name", userFullName, "g.name", "g.slug", "b.role")
	where := whereSQL(t.objectClause(&args, in.ObjectID), kind, name, search, filterClause(in.Where))

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*)`+t.from()+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.RoleBindingRow{}, 0, nil
	}

	nameColumn := roleBindingNameColumn(in)
	stable := roleBindingSubjectKind + " ASC, " + roleBindingSubjectName + " ASC, b.role ASC, b.id"
	column, tiebreak := nameColumn, stable
	switch in.Sort {
	case store.RoleBindingSortRole:
		column = "b.role"
		tiebreak = nameColumn + " ASC, " + stable
	case store.RoleBindingSortCreatedAt:
		column = "b.created_at"
	}
	if in.OrderColumn != "" {
		column, tiebreak = in.OrderColumn, stable
	}
	rank := searchRank(&args, in.Search, roleBindingRankColumn(in))

	rows := []store.RoleBindingRow{}
	query := `SELECT ` + roleBindingColumns + t.from() + where + orderSQL(rank, column, in.Desc, tiebreak) + windowSQL(&args, in.Window)
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) GetRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, error) {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return store.RoleBindingRow{}, err
	}
	var args sqlArgs
	var subject string
	switch {
	case key.UserID != nil:
		subject = "b.user_id = " + args.add(*key.UserID)
	case key.GroupID != nil:
		subject = "b.group_id = " + args.add(*key.GroupID)
	default:
		return store.RoleBindingRow{}, fmt.Errorf("postgres: role binding key without a subject")
	}
	where := whereSQL(t.objectClause(&args, key.ObjectID), subject, "b.role = "+args.add(key.Role))
	var row store.RoleBindingRow
	if err := pgxscan.Get(ctx, s.q, &row, `SELECT `+roleBindingColumns+t.from()+where+` FOR SHARE OF b`, args...); err != nil {
		return store.RoleBindingRow{}, mapErr(err)
	}
	return row, nil
}

func (s *Store) GetRoleBindingByUID(ctx context.Context, object store.RoleBindingObject, objectID int64, uid string) (store.RoleBindingRow, error) {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return store.RoleBindingRow{}, err
	}
	var args sqlArgs
	where := whereSQL(t.objectClause(&args, objectID), "b.uid = "+args.add(uid)+"::uuid")
	var row store.RoleBindingRow
	if err := pgxscan.Get(ctx, s.q, &row, `SELECT `+roleBindingColumns+t.from()+where+` FOR SHARE OF b`, args...); err != nil {
		return store.RoleBindingRow{}, mapErr(err)
	}
	return row, nil
}

const grantReadbackAttempts = 3

func (s *Store) GrantRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error) {
	var row store.RoleBindingRow
	var created bool
	err := s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if err := ps.LockRoleBindings(ctx, object, key.ObjectID); err != nil {
			return err
		}
		_, err := ps.GetRoleBinding(ctx, object, key)
		created = errors.Is(err, store.ErrNotFound)
		if err != nil && !created {
			return err
		}
		for range grantReadbackAttempts {
			if err := ps.grantRoleBinding(ctx, object, key); err != nil {
				return err
			}
			row, err = ps.GetRoleBinding(ctx, object, key)
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return fmt.Errorf("postgres: role binding vanished after grant: %w", err)
	})
	if err != nil {
		return store.RoleBindingRow{}, false, err
	}
	return row, created, nil
}

func (s *Store) SetRoleBindingManagedBy(ctx context.Context, object store.RoleBindingObject, uid, managedBy string) error {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return err
	}
	tag, err := s.q.Exec(ctx, `UPDATE `+t.name+` SET managed_by = $2 WHERE uid = $1::uuid`, uid, managedBy)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) LockRoleBindings(ctx context.Context, object store.RoleBindingObject, objectID int64) error {
	_, err := s.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprintf("role_bindings:%s:%d", object, objectID))
	return mapErr(err)
}

func (s *Store) ListAllRoleBindings(ctx context.Context, object store.RoleBindingObject, objectID int64) ([]store.RoleBindingRow, error) {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return nil, err
	}
	var args sqlArgs
	where := whereSQL(t.objectClause(&args, objectID))
	rows := []store.RoleBindingRow{}
	query := `SELECT ` + roleBindingColumns + t.from() + where + ` ORDER BY ` + roleBindingSubjectKind + `, ` + roleBindingSubjectName + `, b.role`
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) RoleBindingRevision(ctx context.Context, object store.RoleBindingObject, objectID int64) (string, error) {
	t, err := roleBindingTableFor(object)
	if err != nil {
		return "", err
	}
	var args sqlArgs
	where := whereSQL(t.objectClause(&args, objectID))
	var uids []string
	if err := pgxscan.Select(ctx, s.q, &uids, `SELECT b.uid::text FROM `+t.name+` b`+where, args...); err != nil {
		return "", mapErr(err)
	}
	return store.ListRevision(uids), nil
}

func (s *Store) grantRoleBinding(ctx context.Context, object store.RoleBindingObject, key store.RoleBindingKey) error {
	switch {
	case key.GroupID != nil:
		switch object {
		case store.RoleBindingObjectGlobal:
			return s.GrantGlobalRoleToGroup(ctx, *key.GroupID, key.Role)
		case store.RoleBindingObjectSource:
			return s.GrantSourceRoleToGroup(ctx, key.ObjectID, *key.GroupID, key.Role)
		case store.RoleBindingObjectConnection:
			return s.GrantConnectionRoleToGroup(ctx, key.ObjectID, *key.GroupID, key.Role)
		case store.RoleBindingObjectServiceAccount:
			return s.GrantServiceAccountRoleToGroup(ctx, key.ObjectID, *key.GroupID, key.Role)
		}
	case key.UserID != nil:
		switch object {
		case store.RoleBindingObjectGlobal:
			return s.GrantGlobalRoleToUser(ctx, *key.UserID, key.Role)
		case store.RoleBindingObjectSource:
			return s.GrantSourceRoleToUser(ctx, key.ObjectID, *key.UserID, key.Role)
		case store.RoleBindingObjectConnection:
			return s.GrantConnectionRoleToUser(ctx, key.ObjectID, *key.UserID, key.Role)
		case store.RoleBindingObjectServiceAccount:
			return s.GrantServiceAccountRoleToUser(ctx, key.ObjectID, *key.UserID, key.Role)
		}
	default:
		return fmt.Errorf("postgres: role binding key without a subject")
	}
	return fmt.Errorf("postgres: unknown role binding object %q", object)
}

func (s *Store) ListSubjectRoleBindingsPage(ctx context.Context, in store.SubjectRoleBindingListParams) ([]store.SubjectRoleBindingRow, int, error) {
	var args sqlArgs
	var subject string
	switch {
	case in.UserID != nil:
		subject = "b.user_id = " + args.add(*in.UserID)
	case in.GroupID != nil:
		subject = "b.group_id = " + args.add(*in.GroupID)
	default:
		return nil, 0, fmt.Errorf("postgres: subject role bindings without a subject")
	}
	branch := func(kind, rank, name, from, vis string) string {
		return `SELECT '` + kind + `' AS resource_kind, ` + rank + ` AS kind_rank, ` + name + ` AS resource_name, b.role, b.created_at, b.id, b.uid::text AS uid, b.managed_by
			FROM ` + from + whereSQL(subject, vis)
	}
	var parts []string
	if in.Global {
		parts = append(parts, branch(string(store.RoleBindingObjectGlobal), "0", "''", "global_role_bindings b", ""))
	}
	parts = append(parts,
		branch(string(store.RoleBindingObjectSource), "1", "r.slug",
			"source_role_bindings b JOIN sources r ON r.id = b.source_id",
			visibilityClause(&args, in.Sources, "r.id", "source_role_bindings", "source_id")),
		branch(string(store.RoleBindingObjectConnection), "2", "r.slug",
			"connection_role_bindings b JOIN connections r ON r.id = b.connection_id",
			visibilityClause(&args, in.Connections, "r.id", "connection_role_bindings", "connection_id")),
		branch(string(store.RoleBindingObjectServiceAccount), "3", "r.username",
			"service_account_role_bindings b JOIN users r ON r.id = b.service_account_id",
			visibilityClause(&args, in.ServiceAccounts, "r.id", "service_account_role_bindings", "service_account_id")),
	)
	from := ` FROM (` + strings.Join(parts, " UNION ALL ") + `) rb`
	where := whereSQL(searchClause(&args, in.Search, "rb.resource_name", "rb.role"), filterClause(in.Where))

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.SubjectRoleBindingRow{}, 0, nil
	}

	stable := "rb.kind_rank ASC, rb.resource_name ASC, rb.role ASC, rb.id"
	column, tiebreak := "rb.kind_rank", "rb.resource_name ASC, rb.role ASC, rb.id"
	switch in.Sort {
	case store.RoleBindingSortRole:
		column, tiebreak = "rb.role", stable
	case store.RoleBindingSortCreatedAt:
		column, tiebreak = "rb.created_at", stable
	}
	if in.Sort == store.RoleBindingSortName && in.Desc {
		column, tiebreak = "rb.kind_rank DESC, rb.resource_name", "rb.role ASC, rb.id"
	}
	if in.OrderColumn != "" {
		column, tiebreak = in.OrderColumn, stable
	}
	rank := searchRank(&args, in.Search, "rb.resource_name")
	rows := []store.SubjectRoleBindingRow{}
	query := `SELECT rb.resource_kind, rb.resource_name, rb.role, rb.created_at, rb.uid, rb.managed_by` + from + where +
		orderSQL(rank, column, in.Desc, tiebreak) + windowSQL(&args, in.Window)
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}
