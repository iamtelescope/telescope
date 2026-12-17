package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	chgen "github.com/iamtelescope/flyql/golang/v2/generators/clickhouse"
	flytrans "github.com/iamtelescope/flyql/golang/v2/transformers"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *clickhouseDS) FetchGraphData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Histogram, datasources.FieldErrors, error) {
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

	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.Histogram{}, nil,
			errors.New("source.data missing database/table")
	}

	timeColType := ""
	if tc, ok := srcCols[src.TimeColumn]; ok {
		timeColType = tc.Type
	}
	timeSelector := fmt.Sprintf("toInt64(%d)", in.Range.From.UnixMilli())
	if !in.WholeWindow {
		stepMs := in.HistogramStep().Milliseconds()
		timeSelector = fmt.Sprintf("intDiv(%s, %d) * %d", timeMillisExpr(src.TimeColumn, timeColType), stepMs, stepMs)
	}

	from := fromDBTable(database, table)
	where := datasources.Where(windowClause(src, in.Range), filterClause, rawWhere)
	settings := settingsClause(src.Data)
	query := fmt.Sprintf("SELECT %s as t, COUNT() as Count FROM %s WHERE %s GROUP BY t ORDER BY t%s", timeSelector, from, where, settings)
	if groupByExpr != "" {
		query = groupedGraphQuery(timeSelector, groupByExpr, from, where, in.GroupLimit(), settings)
	}

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.Histogram{}, nil, err
	}
	connIn.Database = database
	connIn.Table = table

	ctx = withQuerySettings(ctx, database)

	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.Histogram{}, nil, err
	}
	defer release()

	rows, err := conn.Query(ctx, query)
	if err != nil {
		return datasources.Histogram{}, nil, queryErr(err)
	}
	defer rows.Close()

	out := datasources.Histogram{Grouped: groupByExpr != "", Buckets: []datasources.Bucket{}}
	cols := 2
	if groupByExpr != "" {
		cols = 4
	}
	for rows.Next() {
		scanned, err := scanRowDynamic(rows, cols)
		if err != nil {
			return datasources.Histogram{}, nil, err
		}
		b := datasources.Bucket{
			Time:  time.UnixMilli(toInt64(scanned[0])).UTC(),
			Count: toInt64(scanned[1]),
		}
		if groupByExpr != "" {
			b.Other = toInt64(scanned[3]) == 0
			if !b.Other {
				b.Group = datasources.GroupLabel(scanned[2])
			}
		}
		out.Buckets = append(out.Buckets, b)
		out.Total += b.Count
	}
	if err := rows.Err(); err != nil {
		return datasources.Histogram{}, nil, queryErr(err)
	}
	datasources.SortBuckets(out.Buckets)
	return out, nil, nil
}

func groupedGraphQuery(timeSelector, groupExpr, from, where string, limit int, settings string) string {
	value := "ifNull(" + groupExpr + ", '')"
	counts := fmt.Sprintf("SELECT %s as tlsc_t, %s as tlsc_v, COUNT() as tlsc_n FROM %s WHERE %s GROUP BY tlsc_t, tlsc_v", timeSelector, value, from, where)
	return fmt.Sprintf(
		"SELECT tlsc_t as t, sum(tlsc_n) as Count, if(tlsc_top, tlsc_v, '') as `%s`, tlsc_top FROM ("+
			"SELECT tlsc_t, tlsc_v, tlsc_n, dense_rank() OVER (ORDER BY tlsc_vn DESC, tlsc_v) <= %d as tlsc_top FROM ("+
			"SELECT tlsc_t, tlsc_v, tlsc_n, sum(tlsc_n) OVER (PARTITION BY tlsc_v) as tlsc_vn FROM (%s))) GROUP BY t, `%s`, tlsc_top ORDER BY t%s",
		datasources.GroupAlias, limit, counts, datasources.GroupAlias, settings,
	)
}

func timeMillisExpr(name, typ string) string {
	tz := timeColumnExpr(name, typ)
	if convertToBaseClickhouse(typ) == "datetime64" {
		return fmt.Sprintf("toUnixTimestamp64Milli(%s)", tz)
	}
	return fmt.Sprintf("toInt64(toUnixTimestamp(%s)) * 1000", tz)
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case uint32:
		return int64(x)
	case uint8:
		return int64(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return int64(x)
	case time.Time:
		return x.UnixMilli()
	}
	return 0
}

func parseGroupBy(text string, flyCols map[string]*chgen.Column) (string, datasources.FieldErrors) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	selectText, fe := datasources.GroupSelectText(text)
	if fe != nil {
		return "", fe
	}
	res, err := chgen.ToSQLSelect(selectText, flyCols, flytrans.NewRegistry())
	if err != nil {
		return "", datasources.FieldErrors{datasources.FieldGroupBy: err.Error()}
	}
	expr, err := datasources.GroupExpr(res.Columns[0].SQLExpr, "`"+datasources.GroupAlias+"`")
	if err != nil {
		return "", datasources.FieldErrors{datasources.FieldGroupBy: err.Error()}
	}
	return "toString(" + expr + ")", nil
}

func (c *clickhouseDS) CheckRead(src datasources.SourceContext, in datasources.ReadInput) (datasources.FieldErrors, error) {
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
