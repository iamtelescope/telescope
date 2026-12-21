package datasources

import (
	"context"
	"encoding/json"
	"time"
)

type StreamCursor struct {
	Time time.Time `json:"t"`
	Seen int       `json:"n,omitempty"`
}

func (c StreamCursor) After(o StreamCursor) bool {
	if c.Time.Equal(o.Time) {
		return c.Seen > o.Seen
	}
	return c.Time.After(o.Time)
}

type GapReason string

const (
	GapBytesLimit   GapReason = "bytes_limit"
	GapSlowClient   GapReason = "slow_client"
	GapBacklog      GapReason = "backlog"
	GapStreamFailed GapReason = "stream_failed"
	GapTargetsLimit GapReason = "targets_limit"
)

type TailGap struct {
	Reason  GapReason
	Message string
	Stream  string
	From    time.Time
	To      time.Time
	Dropped int64
}

type FollowInput struct {
	Columns        string
	Query          string
	ContextColumns map[string]any
	Start          time.Time
	Cursors        map[string]StreamCursor
	MaxTargets     int
}

type FollowSink interface {
	Rows(ctx context.Context, stream string, res ReadResult) error
	Gap(ctx context.Context, gap TailGap) error
}

type Follower interface {
	Follow(ctx context.Context, src SourceContext, connData json.RawMessage, in FollowInput, sink FollowSink) (FieldErrors, error)
}

func Follows(ds DataSource) (Follower, bool) {
	f, ok := ds.(Follower)
	return f, ok
}

type CursorFilter struct {
	cursor StreamCursor
	seen   int
}

func NewCursorFilter(c StreamCursor) *CursorFilter {
	return &CursorFilter{cursor: c}
}

func (f *CursorFilter) Keep(t time.Time) bool {
	if t.Before(f.cursor.Time) {
		return false
	}
	if t.Equal(f.cursor.Time) && f.seen < f.cursor.Seen {
		f.seen++
		return false
	}
	return true
}

type CursorTracker struct {
	Cursor StreamCursor
}

func (c *CursorTracker) Advance(t time.Time) {
	if t.Equal(c.Cursor.Time) {
		c.Cursor.Seen++
		return
	}
	if t.After(c.Cursor.Time) {
		c.Cursor = StreamCursor{Time: t, Seen: 1}
	}
}

const (
	FollowBatchAge = 200 * time.Millisecond
	FollowBatchMax = 500
)

func Batch[T any](ctx context.Context, in <-chan T, flush func([]T) error) error {
	var batch []T
	send := func() error {
		if len(batch) == 0 {
			return nil
		}
		out := batch
		batch = nil
		return flush(out)
	}
	timer := time.NewTimer(FollowBatchAge)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case item, ok := <-in:
			if !ok {
				return send()
			}
			batch = append(batch, item)
			if len(batch) >= FollowBatchMax {
				if err := send(); err != nil {
					return err
				}
			}
		case <-timer.C:
			if err := send(); err != nil {
				return err
			}
			timer.Reset(FollowBatchAge)
		}
	}
}
