package clickhouse

import (
	"context"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type countedConn struct{ clickhouse.Conn }

type queryIDKey struct{}

func queryIDOf(ctx context.Context) string {
	if id, ok := ctx.Value(queryIDKey{}).(string); ok {
		return id
	}
	return uuid.NewString()
}

func (c countedConn) Query(ctx context.Context, query string, args ...any) (driver.Rows, error) {
	id := uuid.NewString()
	datasources.QuerySent(ctx)
	datasources.RecordQuery(ctx, func() datasources.SentQuery {
		return datasources.SentQuery{ID: id, SQL: formatSQL(query)}
	})
	ctx = clickhouse.Context(context.WithValue(ctx, queryIDKey{}, id), clickhouse.WithQueryID(id))
	return c.Conn.Query(ctx, query, args...)
}
