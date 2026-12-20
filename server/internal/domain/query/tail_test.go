package query

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
)

func identityProject(res datasources.ReadResult) (datasources.Projection, error) {
	out := datasources.Projection{Columns: []datasources.ProjectedColumn{{Name: "message", Source: datasources.Column{Name: "message", Type: "String"}}}}
	for _, r := range res.Rows {
		out.Rows = append(out.Rows, datasources.ProjectedRow{Time: r.Time, Values: r.Values})
	}
	return out, nil
}

func rowsAt(times ...time.Time) datasources.ReadResult {
	var res datasources.ReadResult
	for _, t := range times {
		res.Rows = append(res.Rows, datasources.Row{Time: t, Values: []any{"line"}})
	}
	return res
}

func drain(em *emitter) []TailEvent {
	var out []TailEvent
	for {
		select {
		case ev := <-em.out:
			out = append(out, ev)
		default:
			return out
		}
	}
}

var tailBase = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func TestEmitterSendsColumnsOnceAndMovesTheCursor(t *testing.T) {
	em := newEmitter(identityProject, guardrails.StreamGrant{}, 0, tailBase, nil)
	ctx := context.Background()
	require.NoError(t, em.Rows(ctx, "", datasources.ReadResult{}))
	require.NoError(t, em.Rows(ctx, "", rowsAt(tailBase, tailBase)))
	require.NoError(t, em.Rows(ctx, "", datasources.ReadResult{}))
	evs := drain(em)
	require.Len(t, evs, 2)
	assert.Len(t, evs[0].Columns, 1)
	assert.Empty(t, evs[0].Rows)
	assert.Nil(t, evs[1].Columns)
	assert.Len(t, evs[1].Rows, 2)
	assert.Equal(t, &datasources.StreamCursor{Time: tailBase, Seen: 2}, evs[1].Cursor.Poll)
	assert.Equal(t, tailBase, evs[1].Cursor.Start)
}

func TestEmitterKeepsACursorPerStream(t *testing.T) {
	resume := &TailCursor{Streams: map[string]datasources.StreamCursor{"a": {Time: tailBase, Seen: 1}}}
	em := newEmitter(identityProject, guardrails.StreamGrant{}, 0, tailBase, resume)
	ctx := context.Background()
	require.NoError(t, em.Rows(ctx, "a", rowsAt(tailBase)))
	require.NoError(t, em.Rows(ctx, "b", rowsAt(tailBase.Add(time.Second))))
	cur := em.snapshot()
	assert.Equal(t, datasources.StreamCursor{Time: tailBase, Seen: 2}, cur.Streams["a"])
	assert.Equal(t, datasources.StreamCursor{Time: tailBase.Add(time.Second), Seen: 1}, cur.Streams["b"])
	assert.Nil(t, cur.Poll)
	assert.Equal(t, datasources.StreamCursor{Time: tailBase, Seen: 1}, resume.Streams["a"])
}

func TestEmitterBytesBudgetDropsRowsWithAGap(t *testing.T) {
	grant := guardrails.StreamGrant{BytesPerMinute: 30, BytesFrom: guardrails.Resource{Kind: "source", Name: "logs"}}
	em := newEmitter(identityProject, grant, 0, tailBase, nil)
	ctx := context.Background()
	dropped, err := em.rows(ctx, "", rowsAt(tailBase, tailBase.Add(time.Second), tailBase.Add(2*time.Second)))
	require.NoError(t, err)
	assert.False(t, dropped)
	evs := drain(em)
	require.Len(t, evs, 1)
	assert.Len(t, evs[0].Rows, 1)
	assert.Equal(t, &datasources.StreamCursor{Time: tailBase.Add(2 * time.Second), Seen: 1}, evs[0].Cursor.Poll)

	em.bucket.tokens = float64(em.bucket.perMinute)
	em.flushGaps(ctx)
	evs = drain(em)
	require.Len(t, evs, 1)
	gap := evs[0].Gap
	require.NotNil(t, gap)
	assert.Equal(t, datasources.GapBytesLimit, gap.Reason)
	assert.Equal(t, int64(2), gap.Dropped)
	assert.Equal(t, tailBase.Add(time.Second), gap.From)
	assert.Equal(t, tailBase.Add(2*time.Second), gap.To)
	assert.True(t, strings.Contains(gap.Message, "source logs"), gap.Message)
}

func TestEmitterReportsWhenEveryRowWasDropped(t *testing.T) {
	em := newEmitter(identityProject, guardrails.StreamGrant{BytesPerMinute: 1}, 0, tailBase, nil)
	dropped, err := em.rows(context.Background(), "", rowsAt(tailBase))
	require.NoError(t, err)
	assert.True(t, dropped)
}

func TestEmitterSlowClientGap(t *testing.T) {
	em := newEmitter(identityProject, guardrails.StreamGrant{}, 0, tailBase, nil)
	ctx, cancel := context.WithCancel(context.Background())
	for range tailBuffer {
		em.out <- TailEvent{}
	}
	cancel()
	require.NoError(t, em.Rows(ctx, "s", rowsAt(tailBase, tailBase.Add(time.Second))))
	assert.True(t, em.slowGap.set)
	assert.Equal(t, int64(2), em.slowGap.gap.Dropped)
	assert.Equal(t, datasources.GapSlowClient, em.slowGap.gap.Reason)
	assert.False(t, em.columnsSent)

	drain(em)
	em.flushGaps(context.Background())
	evs := drain(em)
	require.Len(t, evs, 1)
	require.NotNil(t, evs[0].Gap)
	assert.Equal(t, datasources.GapSlowClient, evs[0].Gap.Reason)
	assert.Equal(t, &datasources.StreamCursor{Time: tailBase.Add(time.Second), Seen: 1}, ptr(evs[0].Cursor.Streams["s"]))
}

func ptr[T any](v T) *T { return &v }

func TestByteBucketRefills(t *testing.T) {
	b := newByteBucket(60)
	assert.True(t, b.take(60))
	assert.False(t, b.take(1))
	b.last = b.last.Add(-time.Second)
	assert.True(t, b.take(1))
	b.last = b.last.Add(-time.Hour)
	b.refill()
	assert.Equal(t, float64(60), b.tokens)
}

func TestResumeWindowStartsAtTheEarliestCursor(t *testing.T) {
	resume := &TailCursor{
		Poll:    &datasources.StreamCursor{Time: tailBase.Add(-time.Hour), Seen: 2},
		Streams: map[string]datasources.StreamCursor{"a": {Time: tailBase.Add(-3 * time.Hour), Seen: 1}},
	}
	assert.Equal(t, tailBase.Add(-3*time.Hour), earliest(tailBase, resume))
	assert.Equal(t, tailBase, earliest(tailBase, nil))

	floor := tailBase.Add(-2 * time.Hour)
	start, out := clampResume(tailBase.Add(-4*time.Hour), resume, floor)
	assert.Equal(t, floor, start)
	assert.Equal(t, floor, out.Start)
	assert.Equal(t, datasources.StreamCursor{Time: tailBase.Add(-time.Hour), Seen: 2}, *out.Poll)
	assert.Equal(t, datasources.StreamCursor{Time: floor}, out.Streams["a"])
	assert.Equal(t, tailBase.Add(-3*time.Hour), resume.Streams["a"].Time, "the token itself is not changed")
}
