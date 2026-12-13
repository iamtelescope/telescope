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

type autocompleteInput struct {
	Column string          `json:"column"`
	Value  string          `json:"value"`
	From   json.RawMessage `json:"from"`
	To     json.RawMessage `json:"to"`
}

const autocompleteLimit = 500

func (c *clickhouseDS) Autocomplete(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.AutocompleteResult, datasources.FieldErrors, error) {
	if len(body) == 0 {
		return datasources.AutocompleteResult{}, nil, errors.New("empty request body")
	}
	var in autocompleteInput
	if err := json.Unmarshal(body, &in); err != nil {
		return datasources.AutocompleteResult{}, nil, fmt.Errorf("invalid request body: %w", err)
	}
	errs := datasources.FieldErrors{}
	if strings.TrimSpace(in.Column) == "" {
		errs["column"] = "This field may not be blank."
	}
	if datasources.IsBlankJSON(in.From) {
		errs["from"] = "This field may not be blank."
	}
	if datasources.IsBlankJSON(in.To) {
		errs["to"] = "This field may not be blank."
	}
	if len(errs) > 0 {
		return datasources.AutocompleteResult{}, errs, nil
	}
	window, fieldErrs := datasources.ParseRangeFields(in.From, in.To, time.Now())
	if fieldErrs != nil {
		return datasources.AutocompleteResult{}, fieldErrs, nil
	}
	srcCols, err := parseSourceColumns(src.Columns)
	if err != nil {
		return datasources.AutocompleteResult{}, nil, err
	}
	if _, ok := srcCols[in.Column]; !ok {
		return datasources.AutocompleteResult{}, nil, fmt.Errorf("Invalid column: %q", in.Column)
	}
	database, table := extractDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.AutocompleteResult{}, nil, errors.New("source.data missing database/table")
	}

	col := quoteIdent(in.Column)
	timeClause := buildTimeClause(src.TimeColumn, src.DateColumn, window)
	settings := settingsClause(src.Data)
	query := fmt.Sprintf(
		"SELECT DISTINCT `%s` FROM %s WHERE %s AND `%s` LIKE ? ORDER BY `%s` LIMIT %d%s",
		col, fromDBTable(database, table), timeClause, col, col, autocompleteLimit, settings,
	)

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.AutocompleteResult{}, nil, err
	}
	connIn.Database = database
	connIn.Table = table

	ctx = withQuerySettings(ctx, database)

	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.AutocompleteResult{}, nil, err
	}
	defer release()

	rows, err := conn.Query(ctx, query, "%"+in.Value+"%")
	if err != nil {
		return datasources.AutocompleteResult{}, nil, queryErr(err)
	}
	defer rows.Close()

	items := []string{}
	for rows.Next() {
		scanned, err := scanRowDynamic(rows, 1)
		if err != nil {
			return datasources.AutocompleteResult{}, nil, err
		}
		items = append(items, fmt.Sprintf("%v", scanned[0]))
	}
	if err := rows.Err(); err != nil {
		return datasources.AutocompleteResult{}, nil, queryErr(err)
	}
	return datasources.AutocompleteResult{
		Items:      items,
		Incomplete: len(items) >= autocompleteLimit,
	}, nil, nil
}
