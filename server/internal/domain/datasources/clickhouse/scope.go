package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func scopeValueExpr(column, letterCase string) string {
	value := fmt.Sprintf("ifNull(toString(`%s`), '')", quoteIdent(column))
	switch letterCase {
	case datasources.CaseLower:
		return "lowerUTF8(" + value + ")"
	case datasources.CaseUpper:
		return "upperUTF8(" + value + ")"
	}
	return value
}

func scopeClause(scope []datasources.ScopeFilter) string {
	return datasources.ScopeClause(scope, func(f datasources.ScopeFilter) string {
		if f.Case != "" {
			return scopeValueExpr(f.Column, f.Case)
		}
		return "`" + quoteIdent(f.Column) + "`"
	}, func(v string) string { return "'" + escapeStringLit(v) + "'" })
}

func windowClause(src datasources.SourceContext, window datasources.TimeRange) string {
	clause := buildTimeClause(src.TimeColumn, src.DateColumn, window)
	if scope := scopeClause(src.Scope); scope != "" {
		clause = scope + " AND " + clause
	}
	return datasources.AndRowFilter(src.RowFilter, clause)
}

func distinctValuesQuery(src datasources.SourceContext, q datasources.DistinctQuery) (string, datasources.FieldErrors, error) {
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return "", nil, err
	}
	names := []string{q.Column}
	for _, f := range q.Scope {
		names = append(names, f.Column)
	}
	for _, name := range names {
		if _, ok := srcCols[name]; !ok {
			return "", datasources.FieldErrors{"column": fmt.Sprintf("The source has no %q column.", name)}, nil
		}
	}
	filter, fe, err := buildFilterClause(q.Filter, flyqlColumnMap(srcCols))
	if err != nil || fe != nil {
		return "", fe, err
	}
	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		return "", nil, errors.New("source.data missing database/table")
	}
	value := scopeValueExpr(q.Column, q.Case)
	where := value + " != ''"
	if scope := scopeClause(q.Scope); scope != "" {
		where = scope + " AND " + where
	}
	where = datasources.AndRowFilter(src.RowFilter, where)
	search := ""
	if q.Search != "" {
		search = fmt.Sprintf("positionCaseInsensitiveUTF8(%s, '%s') > 0", value, escapeStringLit(q.Search))
	}
	return fmt.Sprintf("SELECT tlsc_value, count() OVER () AS tlsc_total FROM (SELECT DISTINCT %s AS tlsc_value FROM %s WHERE %s) ORDER BY tlsc_value LIMIT %d%s",
		value, fromDBTable(database, table), datasources.Where(where, filter, search), q.Limit, settingsClause(src.Data)), nil, nil
}

func (c *clickhouseDS) DistinctValues(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, q datasources.DistinctQuery) (datasources.DistinctResult, datasources.FieldErrors, error) {
	query, fe, err := distinctValuesQuery(src, q)
	if err != nil || fe != nil {
		return datasources.DistinctResult{}, fe, err
	}
	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.DistinctResult{}, nil, err
	}
	database, table := extractDatabaseTable(src.Data)
	connIn.Database = database
	connIn.Table = table
	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.DistinctResult{}, nil, err
	}
	defer release()

	rows, err := conn.Query(withQuerySettings(ctx, database), query)
	if err != nil {
		return datasources.DistinctResult{}, nil, queryErr(err)
	}
	defer rows.Close()
	out := datasources.DistinctResult{Items: []string{}}
	for rows.Next() {
		var value string
		var total uint64
		if err := rows.Scan(&value, &total); err != nil {
			return datasources.DistinctResult{}, nil, err
		}
		out.Items = append(out.Items, value)
		out.Total = int(total)
	}
	if err := rows.Err(); err != nil {
		return datasources.DistinctResult{}, nil, queryErr(err)
	}
	return out, nil, nil
}
