package datasources

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCursorFilterSkipsWhatWasSent(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f := NewCursorFilter(StreamCursor{Time: base, Seen: 2})
	assert.False(t, f.Keep(base.Add(-time.Nanosecond)))
	assert.False(t, f.Keep(base))
	assert.False(t, f.Keep(base))
	assert.True(t, f.Keep(base))
	assert.True(t, f.Keep(base.Add(time.Nanosecond)))
}

func TestCursorTrackerCountsRowsAtOneTime(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var tr CursorTracker
	tr.Advance(base)
	tr.Advance(base)
	assert.Equal(t, StreamCursor{Time: base, Seen: 2}, tr.Cursor)
	tr.Advance(base.Add(-time.Second))
	assert.Equal(t, StreamCursor{Time: base, Seen: 2}, tr.Cursor)
	tr.Advance(base.Add(time.Second))
	assert.Equal(t, StreamCursor{Time: base.Add(time.Second), Seen: 1}, tr.Cursor)
}

func TestTrackerAndFilterAgree(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	rows := []time.Time{base, base, base.Add(time.Second), base.Add(time.Second), base.Add(time.Second)}
	var tr CursorTracker
	for _, r := range rows[:4] {
		tr.Advance(r)
	}
	f := NewCursorFilter(tr.Cursor)
	var kept []time.Time
	for _, r := range rows {
		if f.Keep(r) {
			kept = append(kept, r)
		}
	}
	assert.Equal(t, rows[4:], kept)
}

func TestCursorAfter(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	assert.True(t, StreamCursor{Time: base, Seen: 2}.After(StreamCursor{Time: base, Seen: 1}))
	assert.True(t, StreamCursor{Time: base.Add(time.Second)}.After(StreamCursor{Time: base, Seen: 9}))
	assert.False(t, StreamCursor{Time: base}.After(StreamCursor{Time: base}))
}

func TestBatchFlushesBySizeAndOnClose(t *testing.T) {
	in := make(chan int, FollowBatchMax+3)
	for i := range FollowBatchMax + 3 {
		in <- i
	}
	close(in)
	var sizes []int
	err := Batch(context.Background(), in, func(b []int) error {
		sizes = append(sizes, len(b))
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []int{FollowBatchMax, 3}, sizes)
}

func TestBatchFlushesByAge(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := make(chan int, 1)
	in <- 1
	got := make(chan []int, 1)
	go func() {
		_ = Batch(ctx, in, func(b []int) error {
			got <- b
			return nil
		})
	}()
	select {
	case b := <-got:
		assert.Equal(t, []int{1}, b)
	case <-time.After(5 * time.Second):
		t.Fatal("the batch was not sent")
	}
}
