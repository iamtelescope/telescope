package datasources

import (
	"context"
	"sync/atomic"
)

type queryCountKey struct{}

func CountQueries(ctx context.Context) (context.Context, func() int) {
	n := &atomic.Int64{}
	return context.WithValue(ctx, queryCountKey{}, n), func() int { return int(n.Load()) }
}

func QuerySent(ctx context.Context) {
	if n, ok := ctx.Value(queryCountKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
}
