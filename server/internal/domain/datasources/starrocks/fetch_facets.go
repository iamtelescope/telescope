package starrocks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *starrocksDS) FetchFacets(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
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
	catalog, database, table := extractCatalogDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.Facets{}, nil, errors.New("source.data missing database/table")
	}
	for _, name := range in.FacetColumns {
		if _, ok := srcCols[name]; !ok {
			return datasources.Facets{}, datasources.FieldErrors{"columns": fmt.Sprintf("column %q is not a column of the source", name)}, nil
		}
	}

	timeColType := ""
	if tc, ok := srcCols[src.TimeColumn]; ok {
		timeColType = tc.Type
	}
	limit := in.FacetValueLimit()
	where := datasources.Where(buildTimeClause(src.TimeColumn, timeColType, src.DateColumn, in.Range), filterClause, rawWhere)
	query := facetsQuery(queryHints(ctx, src.Data), fromDBTable(catalog, database, table), where, in.FacetColumns, limit)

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

	var total int64
	byColumn := make(map[string][]datasources.FacetValue, len(in.FacetColumns))
	for rows.Next() {
		var (
			idx   int64
			value sql.NullString
			count int64
		)
		if err := rows.Scan(&idx, &value, &count); err != nil {
			return datasources.Facets{}, nil, err
		}
		if idx < 0 {
			total = count
			continue
		}
		if int(idx) >= len(in.FacetColumns) {
			continue
		}
		fv := datasources.FacetValue{Count: count}
		if value.Valid {
			s := value.String
			fv.Value = &s
		}
		name := in.FacetColumns[idx]
		byColumn[name] = append(byColumn[name], fv)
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

func facetsQuery(hints, from, where string, columns []string, limit int) string {
	parts := make([]string, 0, len(columns)+1)
	parts = append(parts, fmt.Sprintf(
		"SELECT -1 AS tlsc_f, CAST(NULL AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n FROM %s WHERE %s", from, where))
	for i, name := range columns {
		parts = append(parts, fmt.Sprintf(
			"SELECT tlsc_f, tlsc_v, tlsc_n FROM (SELECT %d AS tlsc_f, CAST(`%s` AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n FROM %s WHERE %s GROUP BY tlsc_v ORDER BY tlsc_n DESC, tlsc_v LIMIT %d) tlsc_facet_%d",
			i, quoteIdent(name), from, where, limit+1, i))
	}
	return "SELECT " + hints + "tlsc_f, tlsc_v, tlsc_n FROM (" + strings.Join(parts, " UNION ALL ") + ") tlsc_facets"
}
