package starrocks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func scopeValueExpr(column, letterCase string) string {
	value := fmt.Sprintf("ifnull(CAST(`%s` AS STRING), '')", quoteIdent(column))
	switch letterCase {
	case datasources.CaseLower:
		return "lower(" + value + ")"
	case datasources.CaseUpper:
		return "upper(" + value + ")"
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

func windowClause(src datasources.SourceContext, timeType string, window datasources.TimeRange) string {
	clause := buildTimeClause(src.TimeColumn, timeType, src.DateColumn, window)
	if scope := scopeClause(src.Scope); scope != "" {
		clause = scope + " AND " + clause
	}
	return datasources.AndRowFilter(src.RowFilter, clause)
}

func distinctValuesQuery(src datasources.SourceContext, q datasources.DistinctQuery, hints string) (string, datasources.FieldErrors, error) {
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
	catalog, database, table := extractCatalogDatabaseTable(src.Data)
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
		search = fmt.Sprintf("instr(lower(%s), lower('%s')) > 0", value, escapeStringLit(q.Search))
	}
	return fmt.Sprintf("SELECT %stlsc_value, COUNT(*) OVER () AS tlsc_total FROM (SELECT DISTINCT %s AS tlsc_value FROM %s WHERE %s) tlsc_values ORDER BY tlsc_value LIMIT %d",
		hints, value, fromDBTable(catalog, database, table), datasources.Where(where, filter, search), q.Limit), nil, nil
}

func (c *starrocksDS) DistinctValues(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, q datasources.DistinctQuery) (datasources.DistinctResult, datasources.FieldErrors, error) {
	query, fe, err := distinctValuesQuery(src, q, queryHints(ctx, src.Data))
	if err != nil || fe != nil {
		return datasources.DistinctResult{}, fe, err
	}
	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.DistinctResult{}, nil, err
	}
	db, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.DistinctResult{}, nil, err
	}
	defer release()

	rows, done, err := runQuery(ctx, db, query)
	if err != nil {
		return datasources.DistinctResult{}, nil, queryErr(err)
	}
	defer done()
	out := datasources.DistinctResult{Items: []string{}}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value, &out.Total); err != nil {
			return datasources.DistinctResult{}, nil, err
		}
		out.Items = append(out.Items, value)
	}
	if err := rows.Err(); err != nil {
		return datasources.DistinctResult{}, nil, queryErr(err)
	}
	return out, nil, nil
}
