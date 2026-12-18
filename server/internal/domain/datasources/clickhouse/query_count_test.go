package clickhouse

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestCountedConn_CountsEveryQueryOfOneRead(t *testing.T) {
	ctx, sent := datasources.CountQueries(context.Background())
	assert.Zero(t, sent())

	_, _ = countedConn{fakeConn{}}.Query(ctx, "SELECT 1")
	_, _ = countedConn{fakeConn{err: errors.New("too slow")}}.Query(withQuerySettings(ctx, "logs"), "SELECT 2")
	assert.Equal(t, 2, sent(), "a query that fails was sent too")

	_, err := countedConn{fakeConn{}}.Query(context.Background(), "SELECT 3")
	assert.NoError(t, err, "a query outside of a read is not counted")
	assert.Equal(t, 2, sent())
}

func TestCountedConn_RecordsTheQueriesWithTheIDOfTheLog(t *testing.T) {
	var out bytes.Buffer
	SetLogQueries(true)
	t.Cleanup(func() { SetLogQueries(false) })
	conn := func(c fakeConn) countedConn {
		return countedConn{withQueryLog(c, slog.New(slog.NewTextHandler(&out, nil)))}
	}

	ctx, sent := datasources.RecordQueries(context.Background())
	_, _ = conn(fakeConn{}).Query(ctx, "SELECT 1")
	_, _ = conn(fakeConn{err: errors.New("too slow")}).Query(ctx, "SELECT FROM WHERE (")

	got := sent()
	require.Len(t, got, 2)
	assert.Equal(t, formatSQL("SELECT 1"), got[0].SQL)
	assert.Equal(t, "SELECT FROM WHERE (", got[1].SQL, "a failed query is recorded too, and one that does not parse stays as it is")
	assert.NotEqual(t, got[0].ID, got[1].ID)
	for _, q := range got {
		assert.Contains(t, out.String(), "query_id="+q.ID)
	}
}
