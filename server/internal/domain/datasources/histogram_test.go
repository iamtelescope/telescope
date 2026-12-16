package datasources

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoundStep(t *testing.T) {
	cases := []struct {
		raw  time.Duration
		want time.Duration
	}{
		{0, time.Millisecond},
		{9 * time.Millisecond, time.Millisecond},
		{14 * time.Millisecond, 10 * time.Millisecond},
		{999 * time.Millisecond, time.Second},
		{2 * time.Second, 2 * time.Second},
		{17 * time.Second, 15 * time.Second},
		{40 * time.Second, 30 * time.Second},
		{100 * time.Second, 2 * time.Minute},
		{24 * time.Minute, 20 * time.Minute},
		{80 * time.Minute, time.Hour},
		{10 * time.Hour, 12 * time.Hour},
		{2 * 24 * time.Hour, 24 * time.Hour},
		{10 * 24 * time.Hour, 7 * 24 * time.Hour},
		{30 * 24 * time.Hour, 30 * 24 * time.Hour},
		{200 * 24 * time.Hour, 365 * 24 * time.Hour},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, RoundStep(c.raw), "raw %s", c.raw)
	}
}

func TestAutoStep(t *testing.T) {
	base := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	window := func(d time.Duration) TimeRange { return TimeRange{From: base.Add(-d), To: base} }

	assert.Equal(t, 2*time.Second, AutoStep(window(5*time.Minute)))
	assert.Equal(t, 20*time.Second, AutoStep(window(time.Hour)))
	assert.Equal(t, 10*time.Minute, AutoStep(window(24*time.Hour)))
	assert.Equal(t, time.Millisecond, AutoStep(window(time.Second)), "1000 intervals, the most allowed")
	assert.Equal(t, 10*time.Millisecond, AutoStep(window(1400*time.Millisecond)), "1ms would give 1400 intervals")

	for _, d := range []time.Duration{2 * time.Second, time.Minute, 15 * time.Minute, 6 * time.Hour, 7 * 24 * time.Hour} {
		n := BucketCount(window(d), AutoStep(window(d)))
		assert.LessOrEqual(t, n, 2*HistogramTargetBuckets, "window %s", d)
		assert.GreaterOrEqual(t, n, HistogramTargetBuckets/2, "window %s", d)
	}
}

func TestValidateStep(t *testing.T) {
	r := TimeRange{From: time.Unix(0, 0), To: time.Unix(1000, 0)}
	assert.Empty(t, ValidateStep(r, time.Second))
	assert.NotEmpty(t, ValidateStep(r, 0))
	assert.NotEmpty(t, ValidateStep(r, -time.Second))
	assert.NotEmpty(t, ValidateStep(r, 1500*time.Microsecond), "not whole milliseconds")
	assert.Contains(t, ValidateStep(r, 999*time.Millisecond), "1002 intervals")
}

func TestBucketsCoverTheWindow(t *testing.T) {
	r := TimeRange{
		From: time.Date(2026, 11, 25, 12, 0, 7, 0, time.UTC),
		To:   time.Date(2026, 11, 25, 12, 0, 30, 0, time.UTC),
	}
	times := BucketTimes(r, 10*time.Second)
	require.Len(t, times, 3)
	assert.Equal(t, time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC), times[0], "the first interval starts before the window")
	assert.Equal(t, time.Date(2026, 11, 25, 12, 0, 20, 0, time.UTC), times[2], "the end is not included")

	r.To = r.To.Add(time.Nanosecond)
	assert.Equal(t, 4, BucketCount(r, 10*time.Second))
	assert.Equal(t, 0, BucketCount(TimeRange{From: r.To, To: r.To}, time.Second))
}

func TestGroupLabel(t *testing.T) {
	var none *string
	text := "api"
	empty := ""
	assert.Nil(t, GroupLabel(nil))
	assert.Nil(t, GroupLabel(none), "a SQL NULL is no group, not \"<nil>\"")
	assert.Nil(t, GroupLabel(&empty))
	assert.Nil(t, GroupLabel(""))
	assert.Equal(t, "api", *GroupLabel(&text))
	assert.Equal(t, "200", *GroupLabel(200))
}

func TestHistogramCounter(t *testing.T) {
	base := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	info := "info"
	c := NewHistogramCounter(ReadInput{Step: time.Second}, true)
	c.Add(base.Add(1500*time.Millisecond), &info)
	c.Add(base.Add(1200*time.Millisecond), nil)
	c.Add(base.Add(1900*time.Millisecond), &info)
	c.Add(base, &info)
	h := c.Histogram(StreamFailures{Attempted: 1})

	assert.True(t, h.Grouped)
	assert.Equal(t, int64(4), h.Total)
	require.Len(t, h.Buckets, 3)
	assert.Equal(t, Bucket{Time: base, Group: &info, Count: 1}, h.Buckets[0])
	assert.Equal(t, Bucket{Time: base.Add(time.Second), Count: 1}, h.Buckets[1], "no group sorts first")
	assert.Equal(t, Bucket{Time: base.Add(time.Second), Group: &info, Count: 2}, h.Buckets[2])
	assert.Equal(t, 1, h.Failures.Attempted)

	plain := NewHistogramCounter(ReadInput{Step: time.Second}, false)
	plain.Add(base, &info)
	assert.Nil(t, plain.Histogram(StreamFailures{}).Buckets[0].Group, "an ungrouped count drops the group")
}

func TestHistogramCounter_WholeWindow(t *testing.T) {
	from := time.Date(2026, 11, 25, 12, 0, 7, 0, time.UTC)
	c := NewHistogramCounter(ReadInput{Range: TimeRange{From: from, To: from.Add(time.Hour)}, WholeWindow: true}, false)
	c.Add(from.Add(time.Second), nil)
	c.Add(from.Add(59*time.Minute), nil)
	h := c.Histogram(StreamFailures{})

	require.Len(t, h.Buckets, 1)
	assert.Equal(t, Bucket{Time: from, Count: 2}, h.Buckets[0])
}

func TestHistogramCounter_GroupLimit(t *testing.T) {
	base := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	a, b, c, d := "a", "b", "c", "d"
	counter := NewHistogramCounter(ReadInput{Step: time.Second, MaxGroups: 2}, true)
	for range 3 {
		counter.Add(base, nil)
	}
	counter.Add(base, &a)
	counter.Add(base.Add(time.Second), &a)
	counter.Add(base, &b)
	counter.Add(base.Add(time.Second), &b)
	counter.Add(base, &c)
	counter.Add(base.Add(time.Second), &d)
	h := counter.Histogram(StreamFailures{})

	assert.Equal(t, int64(9), h.Total)
	assert.Equal(t, []Bucket{
		{Time: base, Count: 3},
		{Time: base, Group: &a, Count: 1},
		{Time: base, Other: true, Count: 2},
		{Time: base.Add(time.Second), Group: &a, Count: 1},
		{Time: base.Add(time.Second), Other: true, Count: 2},
	}, h.Buckets, "no value is a group like any other; a beats b on a tie by its name, and b, c and d go to others")
}

func TestReadInput_GroupLimit(t *testing.T) {
	assert.Equal(t, DefaultHistogramGroups, ReadInput{}.GroupLimit())
	assert.Equal(t, 5, ReadInput{MaxGroups: 5}.GroupLimit())
	assert.Equal(t, MaxHistogramGroups, ReadInput{MaxGroups: 5000}.GroupLimit())
}
