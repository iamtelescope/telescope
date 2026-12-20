package datasources

import (
	"context"
	"errors"
	"math"
	"time"
)

func RecordWindow(ctx context.Context, in ReadInput, result *ReadResult, window TimeRange, read func(context.Context, TimeRange) error) error {
	queries := func() []SentQuery { return nil }
	if in.WithSQL {
		ctx, queries = RecordQueries(ctx)
	}
	found, began := len(result.Rows), time.Now()
	err := read(ctx, window)
	done := ReadWindow{Range: window, Took: time.Since(began), Failed: err != nil}
	if err == nil {
		done.Rows = len(result.Rows) - found
	}
	done.Queries = queries()
	result.Windows = append(result.Windows, done)
	return err
}

func ReadWindows(ctx context.Context, in ReadInput, result *ReadResult, read func(TimeRange) error) error {
	if in.OldestFirst {
		return read(in.Range)
	}
	return ReadNewest(ctx, in, result, read)
}

func ReadNewest(ctx context.Context, in ReadInput, result *ReadResult, read func(TimeRange) error) error {
	for _, window := range newestWindows(in.Range) {
		found := len(result.Rows)
		if err := read(window); err != nil {
			if found > 0 && timedOut(ctx, err) {
				result.Rows = result.Rows[:found]
				result.StoppedAt = window.To
				return nil
			}
			return err
		}
		if result.Cut || len(result.Rows) >= in.Limit {
			return nil
		}
	}
	return nil
}

const (
	firstWindow  = 5 * time.Minute
	windowGrowth = 3
)

func timedOut(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)
}

func newestWindows(r TimeRange) []TimeRange {
	out := []TimeRange{}
	end, size := r.To, firstWindow
	for end.Sub(r.From) > size {
		start := end.Add(-size)
		out = append(out, TimeRange{From: start, To: end})
		end = start
		if size <= math.MaxInt64/windowGrowth {
			size *= windowGrowth
		}
	}
	return append(out, TimeRange{From: r.From, To: end})
}
