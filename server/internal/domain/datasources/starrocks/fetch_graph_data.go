package starrocks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
	srgen "github.com/iamtelescope/flyql/golang/v2/generators/starrocks"
	flytrans "github.com/iamtelescope/flyql/golang/v2/transformers"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *starrocksDS) FetchGraphData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Histogram, datasources.FieldErrors, error) {
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return datasources.Histogram{}, nil, err
	}
	flyCols := flyqlColumnMap(srcCols)

	groupByExpr, fieldErrs := parseGroupBy(in.GroupBy, flyCols)
	if fieldErrs != nil {
		return datasources.Histogram{}, fieldErrs, nil
	}

	if fe := datasources.RefuseScopeColumn(in.Query, src.Scope); fe != nil {
		return datasources.Histogram{}, fe, nil
	}
	filterClause, fieldErrs, err := buildFilterClause(in.Query, flyCols)
	if err != nil {
		return datasources.Histogram{}, nil, err
	}
	if fieldErrs != nil {
		return datasources.Histogram{}, fieldErrs, nil
	}

	rawWhere := "true"
	if in.RawQuery != "" {
		if !src.SupportRawQuery {
			return datasources.Histogram{}, datasources.FieldErrors{
				"raw_query": "This source does not support raw queries",
			}, nil
		}
		if !src.HasRawQueryPerm {
			return datasources.Histogram{}, datasources.FieldErrors{
				"raw_query": "Insufficient permissions to use source raw queries",
			}, nil
		}
		rawWhere = in.RawQuery
	}

	catalog, database, table := extractCatalogDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.Histogram{}, nil,
			errors.New("source.data missing database/table")
	}

	timeColType := ""
	if tc, ok := srcCols[src.TimeColumn]; ok {
		timeColType = tc.Type
	}
	timeSelector := fmt.Sprintf("%d", in.Range.From.UnixMilli())
	if !in.WholeWindow {
		stepMs := in.HistogramStep().Milliseconds()
		timeSelector = fmt.Sprintf("(%s DIV %d) * %d", timeMillisExpr(src.TimeColumn, timeColType), stepMs, stepMs)
	}

	hints := queryHints(ctx, src.Data)
	from := fromDBTable(catalog, database, table)
	where := datasources.Where(windowClause(src, timeColType, in.Range), filterClause, rawWhere)
	query := fmt.Sprintf("SELECT %s%s as t, COUNT(*) as Count FROM %s WHERE %s GROUP BY t ORDER BY t", hints, timeSelector, from, where)
	if groupByExpr != "" {
		query = groupedGraphQuery(hints, timeSelector, groupByExpr, from, where, in.GroupLimit())
	}

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.Histogram{}, nil, err
	}

	db, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.Histogram{}, nil, err
	}
	defer release()

	rows, done, err := runQuery(ctx, db, query)
	if err != nil {
		return datasources.Histogram{}, nil, queryErr(err)
	}
	defer done()

	out := datasources.Histogram{Grouped: groupByExpr != "", Buckets: []datasources.Bucket{}}
	for rows.Next() {
		var ts, count int64
		var b datasources.Bucket
		if groupByExpr != "" {
			var grp sql.NullString
			var top int64
			if err := rows.Scan(&ts, &count, &grp, &top); err != nil {
				return datasources.Histogram{}, nil, err
			}
			b.Other = top == 0
			if !b.Other && grp.Valid {
				b.Group = datasources.GroupLabel(grp.String)
			}
		} else {
			if err := rows.Scan(&ts, &count); err != nil {
				return datasources.Histogram{}, nil, err
			}
		}
		b.Time = time.UnixMilli(ts).UTC()
		b.Count = count
		out.Buckets = append(out.Buckets, b)
		out.Total += count
	}
	if err := rows.Err(); err != nil {
		return datasources.Histogram{}, nil, queryErr(err)
	}
	datasources.SortBuckets(out.Buckets)
	return out, nil, nil
}

func groupedGraphQuery(hints, timeSelector, groupExpr, from, where string, limit int) string {
	value := "ifnull(cast(" + groupExpr + " as string), '')"
	return fmt.Sprintf(
		"SELECT %ss.t as t, COUNT(*) as Count, if(k.telescope_group_key IS NULL, '', s.telescope_group_value) as `%s`, if(k.telescope_group_key IS NULL, 0, 1) as telescope_group_top"+
			" FROM (SELECT %s as t, %s as telescope_group_value FROM %s WHERE %s) s"+
			" LEFT JOIN (SELECT %s as telescope_group_key FROM %s WHERE %s GROUP BY telescope_group_key ORDER BY COUNT(*) DESC, telescope_group_key LIMIT %d) k"+
			" ON s.telescope_group_value = k.telescope_group_key"+
			" GROUP BY s.t, `%s`, telescope_group_top ORDER BY t",
		hints, datasources.GroupAlias, timeSelector, value, from, where, value, from, where, limit, datasources.GroupAlias,
	)
}

func parseGroupBy(text string, flyCols map[string]*srgen.Column) (string, datasources.FieldErrors) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	selectText, fe := datasources.GroupSelectText(text)
	if fe != nil {
		return "", fe
	}
	res, err := srgen.ToSQLSelect(selectText, flyCols, flytrans.NewRegistry())
	if err != nil {
		return "", datasources.FieldErrors{datasources.FieldGroupBy: err.Error()}
	}
	sc := res.Columns[0]
	expr, err := datasources.GroupExpr(sc.SQLExpr, "`"+datasources.GroupAlias+"`")
	if err != nil {
		return "", datasources.FieldErrors{datasources.FieldGroupBy: err.Error()}
	}
	switch sc.Column.FlyQLType() {
	case flyqltype.JSON, flyqltype.JSONString:
		return "cast(" + expr + " as string)", nil
	}
	return expr, nil
}

func (c *starrocksDS) CheckRead(src datasources.SourceContext, in datasources.ReadInput) (datasources.FieldErrors, error) {
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Columns) != "" {
		if _, fe, err := parseColumnsAgainstSource(in.Columns, srcCols); err != nil || fe != nil {
			return fe, err
		}
	}
	if _, fe := parseGroupBy(in.GroupBy, flyqlColumnMap(srcCols)); fe != nil {
		return fe, nil
	}
	if fe := datasources.RefuseScopeColumn(in.Query, src.Scope); fe != nil {
		return fe, nil
	}
	_, fe, err := buildFilterClause(in.Query, flyqlColumnMap(srcCols))
	return fe, err
}
