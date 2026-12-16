package clickhouse

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeConn struct {
	clickhouse.Conn
	err error
}

type fakeRows struct {
	driver.Rows
	left int
}

func (r *fakeRows) Next() bool   { r.left--; return r.left >= 0 }
func (r *fakeRows) Close() error { return nil }
func (r *fakeRows) Err() error   { return nil }

func (c fakeConn) Query(context.Context, string, ...any) (driver.Rows, error) {
	if c.err != nil {
		return nil, c.err
	}
	return &fakeRows{left: 2}, nil
}

func TestQueryLog_OnlyWhenAskedFor(t *testing.T) {
	var out bytes.Buffer
	logger := func(level slog.Level) *slog.Logger {
		return slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: level}))
	}
	t.Cleanup(func() { SetLogQueries(false) })
	ctx := context.Background()

	_, err := withQueryLog(fakeConn{}, logger(slog.LevelDebug)).Query(ctx, "SELECT 1")
	require.NoError(t, err)
	assert.Empty(t, out.String(), "the debug level alone does not write the SQL")

	SetLogQueries(true)

	rows, err := withQueryLog(fakeConn{}, logger(slog.LevelInfo)).Query(ctx, "SELECT 1")
	require.NoError(t, err)
	assert.Contains(t, out.String(), `sql="SELECT 1"`, "written before the answer")
	for rows.Next() {
	}
	require.NoError(t, rows.Close())
	require.NoError(t, rows.Close())
	assert.Contains(t, out.String(), "rows=2")
	assert.Equal(t, 1, strings.Count(out.String(), "clickhouse query done"))

	out.Reset()
	_, err = withQueryLog(fakeConn{err: errors.New("too slow")}, logger(slog.LevelInfo)).Query(ctx, "SELECT 1")
	require.Error(t, err)
	assert.Contains(t, out.String(), `error="too slow"`)
}
