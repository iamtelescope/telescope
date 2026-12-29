package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func rowFilterProbe(src datasources.SourceContext) string {
	database, table := extractDatabaseTable(src.Data)
	return fmt.Sprintf("SELECT 1 FROM %s WHERE (%s) LIMIT 0%s", fromDBTable(database, table), src.RowFilter, settingsClause(src.Data))
}

func (c *clickhouseDS) CheckRowFilter(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) error {
	connIn, err := decodeConnData(connData)
	if err != nil {
		return err
	}
	database, table := extractDatabaseTable(src.Data)
	connIn.Database = database
	connIn.Table = table
	conn, release, err := c.client(ctx, connIn)
	if err != nil {
		return err
	}
	defer release()

	rows, err := conn.Query(withQuerySettings(ctx, database), rowFilterProbe(src))
	if err != nil {
		return queryErr(err)
	}
	defer rows.Close()
	for rows.Next() {
	}
	return queryErr(rows.Err())
}
