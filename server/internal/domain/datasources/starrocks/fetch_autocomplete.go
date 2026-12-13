package starrocks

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

func (c *starrocksDS) Autocomplete(ctx context.Context, src datasources.SourceContext, connData, body json.RawMessage) (datasources.AutocompleteResult, datasources.FieldErrors, error) {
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
	catalog, database, table := extractCatalogDatabaseTable(src.Data)
	if database == "" || table == "" {
		return datasources.AutocompleteResult{}, nil, errors.New("source.data missing database/table")
	}

	query := buildAutocompleteQuery(
		in.Column,
		fromDBTable(catalog, database, table),
		buildTimeClause(src.TimeColumn, srcCols[src.TimeColumn].Type, src.DateColumn, window),
		queryHints(ctx, src.Data),
	)

	connIn, err := decodeConnData(connData)
	if err != nil {
		return datasources.AutocompleteResult{}, nil, err
	}

	db, release, err := c.client(ctx, connIn)
	if err != nil {
		return datasources.AutocompleteResult{}, nil, err
	}
	defer release()

	rows, done, err := runQuery(ctx, db, query, "%"+in.Value+"%")
	if err != nil {
		return datasources.AutocompleteResult{}, nil, queryErr(err)
	}
	defer done()

	items := []string{}
	for rows.Next() {
		scanned, err := scanRowDynamic(rows)
		if err != nil {
			return datasources.AutocompleteResult{}, nil, err
		}
		if len(scanned) > 0 {
			items = append(items, fmt.Sprintf("%v", scanned[0]))
		}
	}
	if err := rows.Err(); err != nil {
		return datasources.AutocompleteResult{}, nil, queryErr(err)
	}
	return datasources.AutocompleteResult{
		Items:      items,
		Incomplete: len(items) >= autocompleteLimit,
	}, nil, nil
}

// Split out so the target can be asserted without a StarRocks to connect to:
// autocomplete used to drop the source's catalog and query a two-part target,
// which resolves in whatever catalog the session is in. Data and graph
// queries qualify theirs, so suggestions could come from a same-named table in
// another catalog than the one the rows come from.
func buildAutocompleteQuery(column, target, timeClause, hints string) string {
	col := quoteIdent(column)
	return fmt.Sprintf(
		"SELECT %sDISTINCT `%s` FROM %s WHERE %s AND CAST(`%s` AS STRING) LIKE ? ORDER BY `%s` LIMIT %d",
		hints, col, target, timeClause, col, col, autocompleteLimit,
	)
}
