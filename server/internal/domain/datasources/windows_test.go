package datasources

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewestWindows(t *testing.T) {
	to := time.Date(2026, 12, 16, 12, 0, 0, 999, time.UTC)
	sizes := func(length time.Duration) []time.Duration {
		from := to.Add(-length)
		got := newestWindows(TimeRange{From: from, To: to})
		end := to
		out := []time.Duration{}
		for _, w := range got {
			assert.Equal(t, end, w.To, "no gap and no overlap")
			out = append(out, w.To.Sub(w.From))
			end = w.From
		}
		assert.Equal(t, from, end, "the whole range is covered")
		return out
	}
	m := time.Minute
	assert.Equal(t, []time.Duration{2 * m}, sizes(2*m))
	assert.Equal(t, []time.Duration{5 * m}, sizes(5*m))
	assert.Equal(t, []time.Duration{0}, sizes(0))
	assert.Equal(t, []time.Duration{5 * m, 15 * m, 45 * m, 135 * m, 405 * m, 835 * m}, sizes(24*time.Hour))
	assert.Len(t, sizes(30*24*time.Hour), 9)
	assert.Len(t, sizes(365*24*time.Hour), 12)
	assert.LessOrEqual(t, len(sizes(250*365*24*time.Hour)), 17)
}

func TestReadNewest(t *testing.T) {
	to := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	in := ReadInput{Range: TimeRange{From: to.Add(-24 * time.Hour), To: to}, Limit: 3}
	ctx := context.Background()
	run := func(in ReadInput, perWindow int, failAt int, fail error) (ReadResult, int, error) {
		res := ReadResult{}
		reads := 0
		err := ReadNewest(ctx, in, &res, func(TimeRange) error {
			reads++
			for range perWindow {
				res.Rows = append(res.Rows, Row{})
			}
			if reads == failAt {
				return fail
			}
			return nil
		})
		return res, reads, err
	}

	_, reads, err := run(in, 3, 0, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, reads, "stops as soon as it has the rows")

	_, reads, err = run(in, 0, 0, nil)
	require.NoError(t, err)
	assert.Equal(t, 6, reads, "goes to the start of the range")

	res, _, err := run(in, 1, 2, SourceTimedOut(errors.New("too slow")))
	require.NoError(t, err)
	assert.Len(t, res.Rows, 1, "the rows of the window that was cut are dropped")
	assert.Equal(t, to.Add(-5*time.Minute), res.StoppedAt)

	_, _, err = run(in, 0, 1, SourceTimedOut(errors.New("too slow")))
	require.Error(t, err, "nothing found yet")
	_, _, err = run(in, 1, 2, errors.New("broken"))
	require.Error(t, err)
	_, _, err = run(in, 1, 2, context.Canceled)
	require.Error(t, err, "the reader left")
}

func TestRecordWindow(t *testing.T) {
	window := TimeRange{From: time.UnixMilli(1000), To: time.UnixMilli(2000)}
	for _, withSQL := range []bool{false, true} {
		res := ReadResult{Rows: make([]Row, 2)}
		in := ReadInput{WithSQL: withSQL}
		read := func(err error) func(context.Context, TimeRange) error {
			return func(ctx context.Context, _ TimeRange) error {
				res.Rows = append(res.Rows, Row{})
				RecordQuery(ctx, func() SentQuery { return SentQuery{SQL: "SELECT 1"} })
				return err
			}
		}
		assert.NoError(t, RecordWindow(context.Background(), in, &res, window, read(nil)))
		assert.Error(t, RecordWindow(context.Background(), in, &res, window, read(errors.New("too slow"))))

		assert.Len(t, res.Windows, 2)
		assert.Equal(t, window, res.Windows[0].Range)
		assert.Equal(t, 1, res.Windows[0].Rows, "only the rows of this window")
		assert.False(t, res.Windows[0].Failed)
		assert.True(t, res.Windows[1].Failed)
		for _, w := range res.Windows {
			assert.Equal(t, withSQL, len(w.Queries) == 1, "the SQL is there only when it is asked for")
		}
	}
}
