package clickhouse

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/iamtelescope/telescope/internal/observability"
)

var logQueries atomic.Bool

func SetLogQueries(on bool) { logQueries.Store(on) }

type loggedConn struct {
	clickhouse.Conn
	logger *slog.Logger
}

type loggedRows struct {
	driver.Rows
	rows int
	done func(rows int, err error)
}

func withQueryLog(conn clickhouse.Conn, logger *slog.Logger) clickhouse.Conn {
	if !logQueries.Load() {
		return conn
	}
	return loggedConn{Conn: conn, logger: logger}
}

func (c loggedConn) Query(ctx context.Context, query string, args ...any) (driver.Rows, error) {
	id := queryIDOf(ctx)
	started := time.Now()
	c.logger.LogAttrs(ctx, slog.LevelInfo, "clickhouse query sent",
		slog.String("query_id", id), slog.String("sql", query))
	var answered time.Duration
	done := func(rows int, err error) {
		attrs := []slog.Attr{
			slog.String("query_id", id),
			slog.Float64("answer_ms", float64(answered.Microseconds())/1000),
			observability.DurationMS(time.Since(started)),
			slog.Int("rows", rows),
		}
		if err != nil {
			attrs = append(attrs, slog.String("error", err.Error()))
		}
		c.logger.LogAttrs(ctx, slog.LevelInfo, "clickhouse query done", attrs...)
	}
	rows, err := c.Conn.Query(clickhouse.Context(ctx, clickhouse.WithQueryID(id)), query, args...)
	answered = time.Since(started)
	if err != nil {
		done(0, err)
		return nil, err
	}
	return &loggedRows{Rows: rows, done: done}, nil
}

func (r *loggedRows) Next() bool {
	ok := r.Rows.Next()
	if ok {
		r.rows++
	}
	return ok
}

func (r *loggedRows) Close() error {
	err := r.Rows.Close()
	if r.done != nil {
		r.done(r.rows, r.Err())
		r.done = nil
	}
	return err
}
