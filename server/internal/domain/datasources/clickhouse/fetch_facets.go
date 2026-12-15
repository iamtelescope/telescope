package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *clickhouseDS) FetchFacets(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	filterClause, fieldErrs, err := buildFilterClause(in.Query, flyqlColumnMap(srcCols))
	if err != nil || fieldErrs != nil {
		return datasources.Facets{}, fieldErrs, err
	}
	rawWhere := "true"
	if in.RawQuery != "" {
		if !src.SupportRawQuery {
			return datasources.Facets{}, datasources.FieldErrors{"raw_query": "This source does not support raw queries"}, nil
		}
		if !src.HasRawQueryPerm {
			return datasources.Facets{}, datasources.FieldErrors{"raw_query": "Insufficient permissions to use source raw queries"}, nil
		}
		rawWhere = in.RawQuery
	}
	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.Facets{}, nil, errors.New("source.data missing database/table")
	}
	for _, name := range in.FacetColumns {
		if _, ok := srcCols[name]; !ok {
			return datasources.Facets{}, datasources.FieldErrors{"columns": fmt.Sprintf("column %q is not a column of the source", name)}, nil
		}
	}

	limit := in.FacetValueLimit()
	where := datasources.Where(buildTimeClause(src.TimeColumn, src.DateColumn, in.Range), filterClause, rawWhere)
	query := facetsQuery(fromDBTable(database, table), where, in.FacetColumns, limit, settingsClause(src.Data))

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	connIn.Database = database
	connIn.Table = table
	ctx = withQuerySettings(ctx, database)
	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	defer release()

	rows, err := conn.Query(ctx, query)
	if err != nil {
		return datasources.Facets{}, nil, queryErr(err)
	}
	defer rows.Close()

	var total int64
	byColumn := make(map[string][]datasources.FacetValue, len(in.FacetColumns))
	for rows.Next() {
		var (
			idx   int32
			value *string
			count uint64
		)
		if err := rows.Scan(&idx, &value, &count); err != nil {
			return datasources.Facets{}, nil, err
		}
		if idx < 0 {
			total = int64(count)
			continue
		}
		if int(idx) >= len(in.FacetColumns) {
			continue
		}
		name := in.FacetColumns[idx]
		byColumn[name] = append(byColumn[name], datasources.FacetValue{Value: value, Count: int64(count)})
	}
	if err := rows.Err(); err != nil {
		return datasources.Facets{}, nil, queryErr(err)
	}
	out := datasources.Facets{Total: total, Columns: make([]datasources.FacetColumn, 0, len(in.FacetColumns))}
	for _, name := range in.FacetColumns {
		out.Columns = append(out.Columns, datasources.FinishFacet(name, byColumn[name], total, limit))
	}
	return out, nil, nil
}

func facetsQuery(from, where string, columns []string, limit int, settings string) string {
	parts := make([]string, 0, len(columns)+1)
	parts = append(parts, fmt.Sprintf(
		"SELECT toInt32(-1) AS tlsc_f, CAST(NULL AS Nullable(String)) AS tlsc_v, count() AS tlsc_n FROM %s WHERE %s", from, where))
	for i, name := range columns {
		parts = append(parts, fmt.Sprintf(
			"SELECT tlsc_f, tlsc_v, tlsc_n FROM (SELECT toInt32(%d) AS tlsc_f, CAST(toString(`%s`) AS Nullable(String)) AS tlsc_v, count() AS tlsc_n FROM %s WHERE %s GROUP BY tlsc_v ORDER BY tlsc_n DESC, tlsc_v LIMIT %d)",
			i, quoteIdent(name), from, where, limit+1))
	}
	return "SELECT tlsc_f, tlsc_v, tlsc_n FROM (" + strings.Join(parts, " UNION ALL ") + ")" + settings
}
