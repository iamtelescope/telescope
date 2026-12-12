package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func noCatalogs() datasources.FieldErrors {
	return datasources.FieldErrors{"catalog": "ClickHouse has no catalogs"}
}

func (c *clickhouseDS) ListDatabases(ctx context.Context, connData json.RawMessage, catalog string) ([]string, datasources.FieldErrors, error) {
	if catalog != "" {
		return nil, noCatalogs(), nil
	}
	return c.names(ctx, connData, "SELECT name FROM system.databases ORDER BY name")
}

func (c *clickhouseDS) ListTables(ctx context.Context, connData json.RawMessage, catalog, database string) ([]string, datasources.FieldErrors, error) {
	if catalog != "" {
		return nil, noCatalogs(), nil
	}
	if database == "" {
		return nil, datasources.FieldErrors{"database": "This field may not be blank."}, nil
	}
	return c.names(ctx, connData, "SELECT name FROM system.tables WHERE database = ? ORDER BY name", database)
}

func (c *clickhouseDS) names(ctx context.Context, connData json.RawMessage, query string, args ...any) ([]string, datasources.FieldErrors, error) {
	var connIn testInput
	if len(connData) > 0 && string(connData) != "null" {
		if err := json.Unmarshal(connData, &connIn); err != nil {
			return nil, nil, fmt.Errorf("invalid connection data: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, testConnectionTimeout)
	defer cancel()
	conn, err := openClient(ctx, &connIn)
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()
	rows, err := conn.Query(ctx, query, args...)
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
	return out, nil, nil
}
