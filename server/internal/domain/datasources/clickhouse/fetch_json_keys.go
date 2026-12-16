package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type jsonKeysInput struct {
	Column   string          `json:"column"`
	Segments []string        `json:"segments"`
	From     json.RawMessage `json:"from"`
	To       json.RawMessage `json:"to"`
}

const (
	jsonKeysSampleSize = 1000
	jsonKeysReturnCap  = 200
)

func (c *clickhouseDS) DiscoverJSONKeys(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.JSONKeysResult, datasources.FieldErrors, error) {
	if len(body) == 0 {
		return datasources.JSONKeysResult{}, nil, errors.New("empty request body")
	}
	var in jsonKeysInput
	if err := json.Unmarshal(body, &in); err != nil {
		return datasources.JSONKeysResult{}, nil, fmt.Errorf("invalid request body: %w", err)
	}
	errs := datasources.FieldErrors{}
	if strings.TrimSpace(in.Column) == "" {
		errs["column"] = "This field may not be blank."
	}
	if len(in.Segments) == 0 {
		errs["segments"] = "Ensure this field has at least 1 elements."
	}
	if datasources.IsBlankJSON(in.From) {
		errs["from"] = "This field may not be blank."
	}
	if datasources.IsBlankJSON(in.To) {
		errs["to"] = "This field may not be blank."
	}
	if len(errs) > 0 {
		return datasources.JSONKeysResult{}, errs, nil
	}
	for _, s := range in.Segments {
		if s == "" {
			return datasources.JSONKeysResult{}, datasources.FieldErrors{
				"segments": "This field may not be blank.",
			}, nil
		}
	}
	window, fieldErrs := datasources.ParseRangeFields(in.From, in.To, time.Now())
	if fieldErrs != nil {
		return datasources.JSONKeysResult{}, fieldErrs, nil
	}
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return datasources.JSONKeysResult{}, nil, err
	}
	srcCol, ok := srcCols[in.Column]
	if !ok {
		return datasources.JSONKeysResult{}, nil, fmt.Errorf("Invalid column: %q", in.Column)
	}
	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.JSONKeysResult{}, nil, errors.New("source.data missing database/table")
	}

	colType := strings.ToLower(srcCol.Type)
	isJSONString := srcCol.JSONString || colType == "jsonstring"
	isJSON := strings.Contains(colType, "json") && !isJSONString
	isMap := strings.Contains(colType, "map(")

	if !isJSONString && !isJSON && !isMap {
		return datasources.JSONKeysResult{Keys: []datasources.JSONKeyEntry{}}, nil, nil
	}

	if isMap && len(in.Segments) > 1 {
		return datasources.JSONKeysResult{Keys: []datasources.JSONKeyEntry{}}, nil, nil
	}

	col := quoteIdent(in.Column)
	timeClause := buildTimeClause(src.TimeColumn, src.DateColumn, window)
	settings := settingsClause(src.Data)

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.JSONKeysResult{}, nil, err
	}
	connIn.Database = database
	connIn.Table = table

	ctx = withQuerySettings(ctx, database)

	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.JSONKeysResult{}, nil, err
	}
	defer release()

	if isMap {
		sql := fmt.Sprintf(
			"SELECT k, COUNT() AS cnt FROM ("+
				"SELECT arrayJoin(mapKeys(`%s`)) AS k FROM %s WHERE %s ORDER BY %s LIMIT %d"+
				") GROUP BY k ORDER BY cnt DESC LIMIT %d%s",
			col, fromDBTable(database, table), timeClause,
			newestFirst(src.TimeColumn, src.DateColumn), jsonKeysSampleSize, jsonKeysReturnCap, settings,
		)
		rows, err := conn.Query(ctx, sql)
		if err != nil {
			return datasources.JSONKeysResult{}, nil, queryErr(err)
		}
		defer rows.Close()
		entries := []datasources.JSONKeyEntry{}
		for rows.Next() {
			scanned, err := scanRowDynamic(rows, 2)
			if err != nil {
				return datasources.JSONKeysResult{}, nil, err
			}
			entries = append(entries, datasources.JSONKeyEntry{
				Name: fmt.Sprintf("%v", scanned[0]),
				Type: "string",
			})
		}
		if err := rows.Err(); err != nil {
			return datasources.JSONKeysResult{}, nil, queryErr(err)
		}
		return datasources.JSONKeysResult{Keys: entries}, nil, nil
	}

	pathArgs := ""
	args := []any{}
	for _, seg := range in.Segments[1:] {
		pathArgs += ", ?"
		args = append(args, seg)
	}
	nonEmpty := ""
	if isJSONString {
		nonEmpty = fmt.Sprintf(" AND `%s` != '' AND isValidJSON(`%s`)", col, col)
	}
	sql := fmt.Sprintf(
		"WITH sample AS ("+
			"SELECT JSONExtractKeysAndValuesRaw(`%s`%s) AS kv FROM %s WHERE %s%s ORDER BY %s LIMIT %d"+
			") SELECT pair.1 AS key, groupUniqArray(JSONType(pair.2)) AS types FROM sample ARRAY JOIN kv AS pair GROUP BY key ORDER BY key LIMIT %d%s",
		col, pathArgs,
		fromDBTable(database, table), timeClause, nonEmpty,
		newestFirst(src.TimeColumn, src.DateColumn), jsonKeysSampleSize, jsonKeysReturnCap, settings,
	)
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return datasources.JSONKeysResult{}, nil, queryErr(err)
	}
	defer rows.Close()

	entries := []datasources.JSONKeyEntry{}
	for rows.Next() {
		scanned, err := scanRowDynamic(rows, 2)
		if err != nil {
			return datasources.JSONKeysResult{}, nil, err
		}
		key := fmt.Sprintf("%v", scanned[0])

		types := toStringSlice(scanned[1])
		entries = append(entries, datasources.JSONKeyEntry{
			Name:        key,
			Type:        clickhouseJSONTypeToFlyql(types),
			HasChildren: containsString(types, "Object"),
		})
	}
	if err := rows.Err(); err != nil {
		return datasources.JSONKeysResult{}, nil, queryErr(err)
	}
	return datasources.JSONKeysResult{Keys: entries}, nil, nil
}

func toStringSlice(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			out = append(out, fmt.Sprintf("%v", e))
		}
		return out
	}
	return nil
}

func containsString(haystack []string, needle string) bool {
	for _, h := range haystack {
		if h == needle {
			return true
		}
	}
	return false
}

func clickhouseJSONTypeToFlyql(chTypes []string) string {
	if len(chTypes) == 0 {
		return "unknown"
	}
	mapping := map[string]string{
		"Object": "json",
		"Array":  "array",
		"String": "string",
		"Bool":   "bool",
		"Int64":  "int",
		"UInt64": "int",
		"Double": "float",
		"Null":   "unknown",
	}
	seen := map[string]struct{}{}
	for _, t := range chTypes {
		if t == "Null" {
			continue
		}
		v, ok := mapping[t]
		if !ok {
			v = "unknown"
		}
		seen[v] = struct{}{}
	}
	if len(seen) == 1 {
		for k := range seen {
			return k
		}
	}
	return "unknown"
}
