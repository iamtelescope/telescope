package postgres

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/iamtelescope/telescope/internal/store"
)

type sqlArgs []any

func (a *sqlArgs) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func containsPattern(s string) string {
	return "%" + likeEscaper.Replace(s) + "%"
}

func searchClause(args *sqlArgs, search string, columns ...string) string {
	if search == "" {
		return ""
	}
	p := args.add(containsPattern(search))
	parts := make([]string, len(columns))
	for i, col := range columns {
		parts[i] = col + ` ILIKE ` + p + ` ESCAPE '\'`
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

func searchRank(args *sqlArgs, search string, columns ...string) string {
	if search == "" {
		return ""
	}
	exact := args.add(search)
	prefix := args.add(likeEscaper.Replace(search) + "%")
	eq := make([]string, len(columns))
	starts := make([]string, len(columns))
	for i, col := range columns {
		eq[i] = `lower(` + col + `) = lower(` + exact + `)`
		starts[i] = col + ` ILIKE ` + prefix + ` ESCAPE '\'`
	}
	return `CASE WHEN ` + strings.Join(eq, " OR ") + ` THEN 0 WHEN ` + strings.Join(starts, " OR ") + ` THEN 1 ELSE 2 END`
}

func visibilityClause(args *sqlArgs, v store.Visibility, idExpr, bindingsTable, bindingFK string) string {
	var restrict string
	if v.Restrict {
		if len(v.IDs) == 0 {
			return "FALSE"
		}
		restrict = idExpr + ` = ANY(` + args.add(v.IDs) + `)`
	}
	if v.All {
		return restrict
	}
	if len(v.Roles) == 0 {
		return "FALSE"
	}
	roles := args.add(v.Roles)
	user := args.add(v.UserID)
	groups := args.add(nonNilIDs(v.GroupIDs))
	bound := idExpr + ` IN (SELECT b.` + bindingFK + ` FROM ` + bindingsTable + ` b
		WHERE b.role = ANY(` + roles + `) AND (b.user_id = ` + user + ` OR b.group_id = ANY(` + groups + `)))`
	if restrict == "" {
		return bound
	}
	return "(" + restrict + " AND " + bound + ")"
}

func filterClause(where string) string {
	if where == "" {
		return ""
	}
	return "(" + where + ")"
}

func orderColumn(override, fallback string) string {
	if override != "" {
		return override
	}
	return fallback
}

func leadingOrder(column string, desc bool) string {
	if column == "" {
		return ""
	}
	if desc {
		return column + " DESC, "
	}
	return column + " ASC, "
}

func whereSQL(clauses ...string) string {
	kept := clauses[:0:0]
	for _, c := range clauses {
		if c != "" {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(kept, " AND ")
}

func orderSQL(rank, column string, desc bool, tiebreak string) string {
	dir := " ASC"
	if desc {
		dir = " DESC"
	}
	order := " ORDER BY "
	if rank != "" {
		order += rank + " ASC, "
	}
	return order + column + dir + ", " + tiebreak + " ASC"
}

func windowSQL(args *sqlArgs, w store.Window) string {
	return " LIMIT " + args.add(w.Limit) + " OFFSET " + args.add(w.Offset)
}

func qualifyColumns(columns, alias string) string {
	parts := strings.Split(columns, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

func nonNilIDs(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

func (s *Store) AnyVisible(ctx context.Context, kind store.VisibleKind, v store.Visibility) (bool, error) {
	var args sqlArgs
	var from, clause string
	switch kind {
	case store.VisibleSources:
		from = "sources s"
		clause = visibilityClause(&args, v, "s.id", "source_role_bindings", "source_id")
	case store.VisibleConnections:
		from = "connections c"
		clause = visibilityClause(&args, v, "c.id", "connection_role_bindings", "connection_id")
	case store.VisibleServiceAccounts:
		from = "users u"
		clause = "u.kind = 'service_account'"
		if vc := visibilityClause(&args, v, "u.id", "service_account_role_bindings", "service_account_id"); vc != "" {
			clause += " AND " + vc
		}
	default:
		return false, fmt.Errorf("postgres: unknown visible kind %q", kind)
	}
	var ok bool
	err := s.q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+from+whereSQL(clause)+`)`, args...).Scan(&ok)
	return ok, mapErr(err)
}

func etagColumn(ref string, volatile ...string) string {
	row := "to_jsonb(" + ref + ") - 'updated_at'"
	for _, v := range volatile {
		row += " - '" + v + "'"
	}
	return "encode(sha256(convert_to((" + row + ")::text, 'UTF8')), 'hex') AS etag"
}
