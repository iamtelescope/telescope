package starrocks

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func (c *starrocksDS) ListDatabases(ctx context.Context, connData json.RawMessage, catalog string) ([]string, datasources.FieldErrors, error) {
	query := "SHOW DATABASES"
	if catalog != "" {
		query = fmt.Sprintf("SHOW DATABASES FROM `%s`", quoteIdent(catalog))
	}
	return c.names(ctx, connData, query)
}

func (c *starrocksDS) ListTables(ctx context.Context, connData json.RawMessage, catalog, database string) ([]string, datasources.FieldErrors, error) {
	if database == "" {
		return nil, datasources.FieldErrors{"database": "This field may not be blank."}, nil
	}
	from := fmt.Sprintf("`%s`", quoteIdent(database))
	if catalog != "" {
		from = fmt.Sprintf("`%s`.`%s`", quoteIdent(catalog), quoteIdent(database))
	}
	return c.names(ctx, connData, "SHOW TABLES FROM "+from)
}

func (c *starrocksDS) names(ctx context.Context, connData json.RawMessage, query string) ([]string, datasources.FieldErrors, error) {
	connIn, err := decodeConnData(connData)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, testConnectionTimeout)
	defer cancel()
	db, err := openClient(ctx, connIn)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, nil, err
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	sort.Strings(out)
	return out, nil, nil
}
