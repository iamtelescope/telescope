package starrocks

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func rowFilterProbe(src datasources.SourceContext, hints string) string {
	catalog, database, table := extractCatalogDatabaseTable(src.Data)
	return fmt.Sprintf("SELECT %s1 FROM %s WHERE (%s) LIMIT 0", hints, fromDBTable(catalog, database, table), src.RowFilter)
}

func (c *starrocksDS) CheckRowFilter(ctx context.Context, src datasources.SourceContext, connData json.RawMessage) error {
	connIn, err := decodeConnData(connData)
	if err != nil {
		return err
	}
	db, release, err := c.client(ctx, connIn)
	if err != nil {
		return err
	}
	defer release()

	rows, done, err := runQuery(ctx, db, rowFilterProbe(src, queryHints(ctx, src.Data)))
	if err != nil {
		return queryErr(err)
	}
	defer done()
	for rows.Next() {
	}
	return queryErr(rows.Err())
}
