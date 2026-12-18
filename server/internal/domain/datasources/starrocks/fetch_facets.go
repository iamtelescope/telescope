package starrocks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	srgen "github.com/iamtelescope/flyql/golang/v2/generators/starrocks"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *starrocksDS) FetchFacets(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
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
	catalog, database, table := extractCatalogDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.Facets{}, nil, errors.New("source.data missing database/table")
	}
	for _, name := range in.FacetColumns {
		if _, ok := srcCols[name]; !ok {
			return datasources.Facets{}, datasources.FieldErrors{"columns": fmt.Sprintf("column %q is not a column of the source", name)}, nil
		}
	}
	byKey := func(name string) bool { return datasources.FacetByKey(srcCols[name].Type) }

	timeColType := ""
	if tc, ok := srcCols[src.TimeColumn]; ok {
		timeColType = tc.Type
	}
	where := datasources.Where(windowClause(src, timeColType, in.Range), filterClause, rawWhere)
	query, err := facetsQuery(queryHints(ctx, src.Data), fromDBTable(catalog, database, table), where, narrowClause, in, byKey)
	if err != nil {
		return datasources.Facets{}, nil, err
	}

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	db, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.Facets{}, nil, err
	}
	defer release()

	rows, done, err := runQuery(ctx, db, query)
	if err != nil {
		return datasources.Facets{}, nil, queryErr(err)
	}
	defer done()

	facets := datasources.NewFacetCollector(in)
	text := func(v sql.NullString) *string {
		if !v.Valid {
			return nil
		}
		return &v.String
	}
	for rows.Next() {
		var (
			idx                                  int64
			key, value                           sql.NullString
			count, narrowed, keyRows, keyNarrows int64
		)
		if err := rows.Scan(&idx, &key, &value, &count, &narrowed, &keyRows, &keyNarrows); err != nil {
			return datasources.Facets{}, nil, err
		}
		facets.Add(datasources.FacetRow{
			Index:       int(idx),
			Key:         text(key),
			Value:       datasources.FacetValue{Value: text(value), Count: count, Narrowed: narrowed},
			KeyRows:     keyRows,
			KeyNarrowed: keyNarrows,
		})
	}
	if err := rows.Err(); err != nil {
		return datasources.Facets{}, nil, queryErr(err)
	}
	return facets.Facets(byKey, narrowClause != ""), nil, nil
}

const facetFields = "tlsc_f, tlsc_k, tlsc_v, tlsc_n, tlsc_m, tlsc_kn, tlsc_km"

func facetsQuery(hints, from, where, narrow string, in datasources.ReadInput, byKey func(string) bool) (string, error) {
	narrowed := "0"
	if narrow != "" {
		narrowed = "COUNT(IF(" + narrow + ", 1, NULL))"
	}
	const noKey = "CAST(NULL AS VARCHAR) AS tlsc_k"
	const noKeyRows = "0 AS tlsc_kn, 0 AS tlsc_km"
	limit := in.FacetValueLimit() + 1
	found := ""
	if in.FacetSearch != "" {
		found = " WHERE LOCATE(LOWER('" + escapeStringLit(in.FacetSearch) + "'), LOWER(tlsc_v)) > 0"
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
		keyWhere = "(" + where + ") AND CAST(tlsc_uk AS VARCHAR) = '" + escapeStringLit(*in.FacetKey) + "'"
	}
	parts := make([]string, 0, len(in.FacetColumns)+1)
	parts = append(parts, fmt.Sprintf(
		"SELECT -1 AS tlsc_f, %s, CAST(NULL AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n, %s AS tlsc_m, %s FROM %s WHERE %s",
		noKey, narrowed, noKeyRows, from, where))
	for i, name := range in.FacetColumns {
		col := quoteIdent(name)
		if byKey(name) {
			parts = append(parts, fmt.Sprintf(
				"SELECT %[1]s FROM (SELECT %[1]s, DENSE_RANK() OVER (ORDER BY tlsc_kn DESC, tlsc_k) AS tlsc_kr FROM ("+
					"SELECT tlsc_f, tlsc_k, tlsc_v, tlsc_n, tlsc_m, SUM(tlsc_n) OVER (PARTITION BY tlsc_k) AS tlsc_kn, SUM(tlsc_m) OVER (PARTITION BY tlsc_k) AS tlsc_km, "+
					"ROW_NUMBER() OVER (PARTITION BY tlsc_k ORDER BY tlsc_n DESC, tlsc_v) AS tlsc_r FROM ("+
					"SELECT %[2]d AS tlsc_f, CAST(tlsc_uk AS VARCHAR) AS tlsc_k, CAST(tlsc_uv AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n, %[3]s AS tlsc_m "+
					"FROM %[4]s, UNNEST(MAP_KEYS(`%[5]s`), MAP_VALUES(`%[5]s`)) AS tlsc_u(tlsc_uk, tlsc_uv) WHERE %[6]s AND tlsc_uk IS NOT NULL GROUP BY tlsc_k, tlsc_v"+
					") tlsc_a%[2]d%[9]s) tlsc_b%[2]d WHERE tlsc_r <= %[7]d) tlsc_c%[2]d WHERE tlsc_kr <= %[8]d",
				facetFields, i, narrowed, from, col, keyWhere, limit, in.FacetKeyLimit()+1, found))
			continue
		}
		if found != "" {
			parts = append(parts, fmt.Sprintf(
				"SELECT %[1]s FROM (SELECT tlsc_f, tlsc_k, tlsc_v, tlsc_n, tlsc_m, SUM(tlsc_n) OVER () AS tlsc_kn, SUM(tlsc_m) OVER () AS tlsc_km FROM ("+
					"SELECT %[2]d AS tlsc_f, %[3]s, CAST(`%[4]s` AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n, %[5]s AS tlsc_m FROM %[6]s WHERE %[7]s GROUP BY tlsc_v"+
					") tlsc_g%[2]d%[8]s ORDER BY tlsc_n DESC, tlsc_v LIMIT %[9]d) tlsc_facet_%[2]d",
				facetFields, i, noKey, col, narrowed, from, where, found, limit))
			continue
		}
		parts = append(parts, fmt.Sprintf(
			"SELECT %s FROM (SELECT %d AS tlsc_f, %s, CAST(`%s` AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n, %s AS tlsc_m, %s FROM %s WHERE %s GROUP BY tlsc_v ORDER BY tlsc_n DESC, tlsc_v LIMIT %d) tlsc_facet_%d",
			facetFields, i, noKey, col, narrowed, noKeyRows, from, where, limit, i))
	}
	return "SELECT " + hints + facetFields + " FROM (" + strings.Join(parts, " UNION ALL ") + ") tlsc_facets", nil
}

func facetSearchLike(pattern string) (string, error) {
	expr, err := datasources.FacetSearchLike(pattern)
	if err != nil {
		return "", err
	}
	column := srgen.NewColumn(srgen.ColumnDef{Name: datasources.FacetValueColumn, Type: "varchar"})
	return srgen.ExpressionToSQL(expr, map[string]*srgen.Column{datasources.FacetValueColumn: column})
}
