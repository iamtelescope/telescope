package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	chgen "github.com/iamtelescope/flyql/golang/v2/generators/clickhouse"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *clickhouseDS) FetchFacets(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	if fe := datasources.RefuseScopeColumn(in.Query, src.Scope); fe != nil {
		return datasources.Facets{}, fe, nil
	}
	filterClause, fieldErrs, err := buildFilterClause(in.Query, flyqlColumnMap(srcCols))
	if err != nil || fieldErrs != nil {
		return datasources.Facets{}, fieldErrs, err
	}
	narrowClause := ""
	if strings.TrimSpace(in.NarrowQuery) != "" {
		narrowClause, fieldErrs, err = buildFilterClause(in.NarrowQuery, flyqlColumnMap(srcCols))
		if err != nil {
			return datasources.Facets{}, nil, err
		}
		if fieldErrs != nil {
			return datasources.Facets{}, datasources.FieldErrors{"narrow_query": fieldErrs["query"]}, nil
		}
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
	byKey := func(name string) bool { return datasources.FacetByKey(srcCols[name].Type) }

	where := datasources.Where(windowClause(src, in.Range), filterClause, rawWhere)
	query, err := facetsQuery(fromDBTable(database, table), where, narrowClause, in, byKey, settingsClause(src.Data))
	if err != nil {
		return datasources.Facets{}, nil, err
	}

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

	facets := datasources.NewFacetCollector(in)
	for rows.Next() {
		var (
			idx                                  int32
			key, value                           *string
			count, narrowed, keyRows, keyNarrows uint64
		)
		if err := rows.Scan(&idx, &key, &value, &count, &narrowed, &keyRows, &keyNarrows); err != nil {
			return datasources.Facets{}, nil, err
		}
		facets.Add(datasources.FacetRow{
			Index:       int(idx),
			Key:         key,
			Value:       datasources.FacetValue{Value: value, Count: int64(count), Narrowed: int64(narrowed)},
			KeyRows:     int64(keyRows),
			KeyNarrowed: int64(keyNarrows),
		})
	}
	if err := rows.Err(); err != nil {
		return datasources.Facets{}, nil, queryErr(err)
	}
	return facets.Facets(byKey, narrowClause != ""), nil, nil
}

const facetFields = "tlsc_f, tlsc_k, tlsc_v, tlsc_n, tlsc_m, tlsc_kn, tlsc_km"

func facetsQuery(from, where, narrow string, in datasources.ReadInput, byKey func(string) bool, settings string) (string, error) {
	narrowed := "toUInt64(0)"
	if narrow != "" {
		narrowed = "countIf(" + narrow + ")"
	}
	const noKey = "CAST(NULL AS Nullable(String)) AS tlsc_k"
	const noKeyRows = "toUInt64(0) AS tlsc_kn, toUInt64(0) AS tlsc_km"
	limit := in.FacetValueLimit() + 1
	found := ""
	if in.FacetSearch != "" {
		found = " WHERE positionCaseInsensitiveUTF8(ifNull(tlsc_v, ''), '" + escapeStringLit(in.FacetSearch) + "') > 0"
		if in.FacetSearchLike {
			like, err := facetSearchLike(in.FacetSearch)
			if err != nil {
				return "", err
			}
			found = " WHERE " + like
		}
	}
	keyWhere := where
	if in.FacetKey != nil {
		keyWhere = "(" + where + ") AND toString(tlsc_kv.1) = '" + escapeStringLit(*in.FacetKey) + "'"
	}
	parts := make([]string, 0, len(in.FacetColumns)+1)
	parts = append(parts, fmt.Sprintf(
		"SELECT toInt32(-1) AS tlsc_f, %s, CAST(NULL AS Nullable(String)) AS tlsc_v, count() AS tlsc_n, %s AS tlsc_m, %s FROM %s WHERE %s",
		noKey, narrowed, noKeyRows, from, where))
	for i, name := range in.FacetColumns {
		col := quoteIdent(name)
		if byKey(name) {
			parts = append(parts, fmt.Sprintf(
				"SELECT %[1]s FROM (SELECT *, dense_rank() OVER (ORDER BY tlsc_kn DESC, tlsc_k) AS tlsc_kr FROM ("+
					"SELECT *, sum(tlsc_n) OVER (PARTITION BY tlsc_k) AS tlsc_kn, sum(tlsc_m) OVER (PARTITION BY tlsc_k) AS tlsc_km, "+
					"row_number() OVER (PARTITION BY tlsc_k ORDER BY tlsc_n DESC, tlsc_v) AS tlsc_r FROM ("+
					"SELECT toInt32(%[2]d) AS tlsc_f, CAST(toString(tlsc_kv.1) AS Nullable(String)) AS tlsc_k, CAST(toString(tlsc_kv.2) AS Nullable(String)) AS tlsc_v, count() AS tlsc_n, %[3]s AS tlsc_m "+
					"FROM %[4]s ARRAY JOIN arrayZip(mapKeys(`%[5]s`), mapValues(`%[5]s`)) AS tlsc_kv WHERE %[6]s GROUP BY tlsc_k, tlsc_v"+
					")%[9]s) WHERE tlsc_r <= %[7]d) WHERE tlsc_kr <= %[8]d",
				facetFields, i, narrowed, from, col, keyWhere, limit, in.FacetKeyLimit()+1, found))
			continue
		}
		if found != "" {
			parts = append(parts, fmt.Sprintf(
				"SELECT %s FROM (SELECT *, sum(tlsc_n) OVER () AS tlsc_kn, sum(tlsc_m) OVER () AS tlsc_km FROM ("+
					"SELECT toInt32(%d) AS tlsc_f, %s, CAST(toString(`%s`) AS Nullable(String)) AS tlsc_v, count() AS tlsc_n, %s AS tlsc_m FROM %s WHERE %s GROUP BY tlsc_v"+
					")%s ORDER BY tlsc_n DESC, tlsc_v LIMIT %d)",
				facetFields, i, noKey, col, narrowed, from, where, found, limit))
			continue
		}
		parts = append(parts, fmt.Sprintf(
			"SELECT %s FROM (SELECT toInt32(%d) AS tlsc_f, %s, CAST(toString(`%s`) AS Nullable(String)) AS tlsc_v, count() AS tlsc_n, %s AS tlsc_m, %s FROM %s WHERE %s GROUP BY tlsc_v ORDER BY tlsc_n DESC, tlsc_v LIMIT %d)",
			facetFields, i, noKey, col, narrowed, noKeyRows, from, where, limit))
	}
	return "SELECT " + facetFields + " FROM (" + strings.Join(parts, " UNION ALL ") + ")" + settings, nil
}

func facetSearchLike(pattern string) (string, error) {
	expr, err := datasources.FacetSearchLike(pattern)
	if err != nil {
		return "", err
	}
	column := chgen.NewColumn(chgen.ColumnDef{Name: datasources.FacetValueColumn, Type: "String"})
	return chgen.ExpressionToSQLWhere(expr, map[string]*chgen.Column{datasources.FacetValueColumn: column})
}
