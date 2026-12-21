package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
	chgen "github.com/iamtelescope/flyql/golang/v2/generators/clickhouse"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *clickhouseDS) FetchData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return datasources.ReadResult{}, nil, err
	}
	if _, ok := srcCols[src.TimeColumn]; !ok && src.TimeColumn != "" {
		return datasources.ReadResult{}, datasources.FieldErrors{
			"columns": fmt.Sprintf("source time_column %q not present in source.columns", src.TimeColumn),
		}, nil
	}
	flyCols := flyqlColumnMap(srcCols)

	parsedCols, fieldErrs, err := parseColumnsAgainstSource(in.Columns, srcCols)
	if err != nil {
		return datasources.ReadResult{}, nil, err
	}
	if fieldErrs != nil {
		return datasources.ReadResult{}, fieldErrs, nil
	}

	if fe := datasources.RefuseScopeColumn(in.Query, src.Scope); fe != nil {
		return datasources.ReadResult{}, fe, nil
	}
	filterClause, fieldErrs, err := buildFilterClause(in.Query, flyCols)
	if err != nil {
		return datasources.ReadResult{}, nil, err
	}
	if fieldErrs != nil {
		return datasources.ReadResult{}, fieldErrs, nil
	}

	rawWhere := "true"
	if in.RawQuery != "" {
		if !src.SupportRawQuery {
			return datasources.ReadResult{}, datasources.FieldErrors{
				"raw_query": "This source does not support raw queries",
			}, nil
		}
		if !src.HasRawQueryPerm {
			return datasources.ReadResult{}, datasources.FieldErrors{
				"raw_query": "Insufficient permissions to use source raw queries",
			}, nil
		}
		rawWhere = in.RawQuery
	}

	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.ReadResult{}, nil,
			errors.New("source.data missing database/table")
	}

	colNames := sortedColumnNames(srcCols)
	timeColType := ""
	if tc, ok := srcCols[src.TimeColumn]; ok {
		timeColType = tc.Type
	}
	selectExprs := make([]string, 0, len(colNames))
	for _, name := range colNames {
		if name == src.TimeColumn {
			selectExprs = append(selectExprs, timeColumnExpr(src.TimeColumn, timeColType))
		} else {
			selectExprs = append(selectExprs, fmt.Sprintf("`%s`", quoteIdent(name)))
		}
	}

	settings := settingsClause(src.Data)
	queryOf := func(window datasources.TimeRange, limit int) string {
		return fmt.Sprintf(
			"SELECT %s FROM %s WHERE %s ORDER BY %s LIMIT %d%s",
			strings.Join(selectExprs, ", "),
			fromDBTable(database, table),
			datasources.Where(windowClause(src, window), filterClause, rawWhere),
			readOrder(src, in), limit, settings,
		)
	}

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.ReadResult{}, nil, err
	}
	connIn.Database = database
	connIn.Table = table

	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.ReadResult{}, nil, err
	}
	defer release()

	result := datasources.ReadResult{
		Columns:        make([]datasources.Column, len(colNames)),
		Rows:           make([]datasources.Row, 0),
		QueryColumns:   parsedCols,
		SeverityColumn: src.SeverityColumn,
	}
	timeIdx := -1
	for i, name := range colNames {
		col := srcCols[name]
		result.Columns[i] = datasources.Column{Name: name, Type: col.Type, JSONString: col.JSONString}
		if name == src.TimeColumn {
			timeIdx = i
		}
	}

	budget := datasources.NewReadBudget(in.MaxBytes)
	readRows := func(ctx context.Context, window datasources.TimeRange) error {
		ctx, stop := context.WithCancel(withQuerySettings(ctx, database))
		defer stop()
		rows, err := conn.Query(ctx, queryOf(window, in.Limit-len(result.Rows)))
		if err != nil {
			return queryErr(err)
		}
		defer rows.Close()
		for rows.Next() {
			values, err := scanRowDynamic(rows, len(colNames))
			if err != nil {
				return err
			}
			if !budget.Take(values) {
				result.Cut = true
				stop()
				return nil
			}
			row := datasources.Row{Values: values}
			if timeIdx >= 0 {
				row.Time = datasources.TimeOf(values[timeIdx])
			}
			result.Rows = append(result.Rows, row)
		}
		return queryErr(rows.Err())
	}
	read := func(window datasources.TimeRange) error {
		return datasources.RecordWindow(ctx, in, &result, window, readRows)
	}
	if err := datasources.ReadWindows(ctx, in, &result, read); err != nil {
		return datasources.ReadResult{Windows: result.Windows}, nil, err
	}
	return result, nil, nil
}

func parseColumnsAgainstSource(text string, srcCols map[string]sourceColumn) ([]datasources.ParsedColumn, datasources.FieldErrors, error) {
	parsed, err := flycols.Parse(text, flycols.Capabilities{
		Transformers: true,
		Renderers:    true,
	})
	if err != nil {
		return nil, datasources.FieldErrors{"columns": err.Error()}, nil
	}

	out := make([]datasources.ParsedColumn, 0, len(parsed))
	for _, fc := range parsed {
		root := resolveRootColumn(fc, srcCols)
		if root == "" {
			return nil, datasources.FieldErrors{
				"columns": fmt.Sprintf("Source have no '%s' column", fc.Name),
			}, nil
		}
		src := srcCols[root]
		display := src.DisplayName
		if fc.Alias != nil && *fc.Alias != "" {
			display = *fc.Alias
		} else if display == "" {
			display = titleCase(fc.Name)
		}

		segments := fc.Segments
		if segments == nil {
			segments = []string{}
		}

		transformers := make([]any, len(fc.Transformers))
		for i, t := range fc.Transformers {
			b, _ := json.Marshal(t)
			var m any
			_ = json.Unmarshal(b, &m)
			transformers[i] = m
		}
		renderers := make([]any, len(fc.Renderers))
		for i, r := range fc.Renderers {
			b, _ := json.Marshal(r)
			var m any
			_ = json.Unmarshal(b, &m)
			renderers[i] = m
		}

		out = append(out, datasources.ParsedColumn{
			Name:         fc.Name,
			RootName:     src.Name,
			Type:         src.Type,
			JSONString:   src.JSONString,
			DisplayName:  display,
			Transformers: transformers,
			Renderers:    renderers,
			Segments:     segments,
			IsSegmented:  fc.IsSegmented,
		})
	}
	return out, nil, nil
}

func resolveRootColumn(fc flycols.ParsedColumn, srcCols map[string]sourceColumn) string {
	segments := fc.Segments
	if len(segments) == 0 {
		segments = []string{fc.Name}
	}
	for n := len(segments); n > 0; n-- {
		cand := strings.Join(segments[:n], ".")
		if _, ok := srcCols[cand]; ok {
			return cand
		}
	}
	return ""
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	parts := strings.Split(s, " ")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(string(p[0])) + strings.ToLower(p[1:])
	}
	return strings.Join(parts, " ")
}

func buildFilterClause(query string, cols map[string]*chgen.Column) (string, datasources.FieldErrors, error) {
	if strings.TrimSpace(query) == "" {
		return "true", nil, nil
	}
	res, err := flyql.Parse(query)
	if err != nil {
		return "", datasources.FieldErrors{"query": err.Error()}, nil
	}
	where, err := chgen.ToSQLWhere(res.Root, cols)
	if err != nil {
		return "", datasources.FieldErrors{"query": err.Error()}, nil
	}
	if strings.TrimSpace(where) == "" {
		return "true", nil, nil
	}
	return where, nil, nil
}

func decodeConnData(raw json.RawMessage) (*testInput, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("connection data is empty")
	}
	var in testInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("invalid connection data: %w", err)
	}
	return &in, nil
}
