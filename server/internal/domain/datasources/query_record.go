package datasources

import (
	"context"
	"sync"
)

type SentQuery struct {
	ID  string
	SQL string
}

type queryRecordKey struct{}

type queryRecord struct {
	mu   sync.Mutex
	sent []func() SentQuery
}

func RecordQueries(ctx context.Context) (context.Context, func() []SentQuery) {
	r := &queryRecord{}
	return context.WithValue(ctx, queryRecordKey{}, r), func() []SentQuery {
		r.mu.Lock()
		defer r.mu.Unlock()
		out := make([]SentQuery, len(r.sent))
		for i, query := range r.sent {
			out[i] = query()
		}
		return out
	}
}

func RecordQuery(ctx context.Context, query func() SentQuery) {
	if r, ok := ctx.Value(queryRecordKey{}).(*queryRecord); ok {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sent = append(r.sent, query)
	}
}
