package starrocks

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

const killTimeout = 5 * time.Second

func runQuery(ctx context.Context, db *sql.DB, text string, args ...any) (*sql.Rows, func(), error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	var id int64
	if err := conn.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&id); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	var mu sync.Mutex
	finished := false
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if finished {
			return
		}
		killCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), killTimeout)
		defer cancel()
		_, _ = db.ExecContext(killCtx, fmt.Sprintf("KILL QUERY %d", id))
	})
	finish := func() {
		stop()
		mu.Lock()
		finished = true
		mu.Unlock()
	}

	datasources.QuerySent(ctx)
	datasources.RecordQuery(ctx, func() datasources.SentQuery { return datasources.SentQuery{SQL: text} })
	rows, err := conn.QueryContext(ctx, text, args...)
	if err != nil {
		finish()
		_ = conn.Close()
		return nil, nil, err
	}
	return rows, func() {
		_ = rows.Close()
		finish()
		_ = conn.Close()
	}, nil
}
