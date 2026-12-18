package datasources

import (
	"fmt"
	"sort"
	"time"
)

const (
	HistogramTargetBuckets = 150
	MaxHistogramBuckets    = 1000
	MaxHistogramGroups     = 1000
	DefaultHistogramGroups = 100
)

type Histogram struct {
	Buckets  []Bucket
	Grouped  bool
	Total    int64
	Failures StreamFailures

	GroupType string
	Queries   []SentQuery
}

type Bucket struct {
	Time  time.Time
	Group *string
	Other bool
	Count int64
}

var stepTable = []struct {
	below time.Duration
	step  time.Duration
}{
	{10 * time.Millisecond, time.Millisecond},
	{15 * time.Millisecond, 10 * time.Millisecond},
	{35 * time.Millisecond, 20 * time.Millisecond},
	{75 * time.Millisecond, 50 * time.Millisecond},
	{150 * time.Millisecond, 100 * time.Millisecond},
	{350 * time.Millisecond, 200 * time.Millisecond},
	{750 * time.Millisecond, 500 * time.Millisecond},
	{1500 * time.Millisecond, time.Second},
	{3500 * time.Millisecond, 2 * time.Second},
	{7500 * time.Millisecond, 5 * time.Second},
	{12500 * time.Millisecond, 10 * time.Second},
	{17500 * time.Millisecond, 15 * time.Second},
	{25 * time.Second, 20 * time.Second},
	{45 * time.Second, 30 * time.Second},
	{90 * time.Second, time.Minute},
	{210 * time.Second, 2 * time.Minute},
	{450 * time.Second, 5 * time.Minute},
	{750 * time.Second, 10 * time.Minute},
	{1050 * time.Second, 15 * time.Minute},
	{1500 * time.Second, 20 * time.Minute},
	{2700 * time.Second, 30 * time.Minute},
	{5400 * time.Second, time.Hour},
	{9000 * time.Second, 2 * time.Hour},
	{16200 * time.Second, 3 * time.Hour},
	{32400 * time.Second, 6 * time.Hour},
	{24 * time.Hour, 12 * time.Hour},
	{7 * 24 * time.Hour, 24 * time.Hour},
	{21 * 24 * time.Hour, 7 * 24 * time.Hour},
	{42 * 24 * time.Hour, 30 * 24 * time.Hour},
}

const longestStep = 365 * 24 * time.Hour

func RoundStep(raw time.Duration) time.Duration {
	for _, s := range stepTable {
		if raw < s.below {
			return s.step
		}
	}
	return longestStep
}

func AutoStep(r TimeRange) time.Duration {
	step := RoundStep(r.To.Sub(r.From) / HistogramTargetBuckets)
	for BucketCount(r, step) > MaxHistogramBuckets && step < longestStep {
		step = nextStep(step)
	}
	return step
}

func FitStep(r TimeRange, step time.Duration, maxBuckets int) time.Duration {
	if step <= 0 || step%time.Millisecond != 0 {
		return step
	}
	for BucketCount(r, step) > maxBuckets && step < longestStep {
		step = nextStep(step)
	}
	return step
}

func nextStep(step time.Duration) time.Duration {
	for _, s := range stepTable {
		if s.step > step {
			return s.step
		}
	}
	return longestStep
}

func ValidateStep(r TimeRange, step time.Duration) string {
	if step <= 0 {
		return "The step must be positive."
	}
	if step%time.Millisecond != 0 {
		return "The step must be a whole number of milliseconds."
	}
	if n := BucketCount(r, step); n > MaxHistogramBuckets {
		return fmt.Sprintf("This step gives %d intervals; at most %d are allowed.", n, MaxHistogramBuckets)
	}
	return ""
}

func BucketStart(t time.Time, step time.Duration) time.Time {
	ms := step.Milliseconds()
	return time.UnixMilli(floorDiv(t.UnixMilli(), ms) * ms).UTC()
}

func BucketCount(r TimeRange, step time.Duration) int {
	if !r.From.Before(r.To) {
		return 0
	}
	first := BucketStart(r.From, step)
	last := BucketStart(r.To.Add(-time.Nanosecond), step)
	return int(last.Sub(first)/step) + 1
}

func BucketTimes(r TimeRange, step time.Duration) []time.Time {
	n := BucketCount(r, step)
	out := make([]time.Time, n)
	first := BucketStart(r.From, step)
	for i := range out {
		out[i] = first.Add(time.Duration(i) * step)
	}
	return out
}

func GroupLabel(v any) *string {
	switch x := v.(type) {
	case nil:
		return nil
	case *string:
		if x == nil {
			return nil
		}
		return GroupLabel(*x)
	case string:
		if x == "" {
			return nil
		}
		return &x
	}
	s := fmt.Sprintf("%v", v)
	if s == "" {
		return nil
	}
	return &s
}

func (in ReadInput) HistogramStep() time.Duration {
	if in.Step > 0 {
		return in.Step
	}
	return AutoStep(in.Range)
}

func (in ReadInput) GroupLimit() int {
	if in.MaxGroups <= 0 {
		return DefaultHistogramGroups
	}
	return min(in.MaxGroups, MaxHistogramGroups)
}

func (in ReadInput) BucketMillis(t time.Time) int64 {
	if in.WholeWindow {
		return in.Range.From.UnixMilli()
	}
	return BucketStart(t, in.HistogramStep()).UnixMilli()
}

type HistogramCounter struct {
	in      ReadInput
	grouped bool
	counts  map[bucketKey]int64
	total   int64
}

type bucketKey struct {
	ms      int64
	group   string
	present bool
}

type groupKey struct {
	group   string
	present bool
}

func NewHistogramCounter(in ReadInput, grouped bool) *HistogramCounter {
	return &HistogramCounter{in: in, grouped: grouped, counts: map[bucketKey]int64{}}
}

func (c *HistogramCounter) Add(t time.Time, group *string) {
	key := bucketKey{ms: c.in.BucketMillis(t)}
	if c.grouped && group != nil {
		key.group, key.present = *group, true
	}
	c.counts[key]++
	c.total++
}

func (c *HistogramCounter) Histogram(failures StreamFailures) Histogram {
	top := c.topGroups()
	others := map[int64]int64{}
	out := Histogram{Grouped: c.grouped, Total: c.total, Failures: failures, Buckets: make([]Bucket, 0, len(c.counts))}
	for k, n := range c.counts {
		if c.grouped {
			if _, ok := top[groupKey{k.group, k.present}]; !ok {
				others[k.ms] += n
				continue
			}
		}
		b := Bucket{Time: time.UnixMilli(k.ms).UTC(), Count: n}
		if k.present {
			g := k.group
			b.Group = &g
		}
		out.Buckets = append(out.Buckets, b)
	}
	for ms, n := range others {
		out.Buckets = append(out.Buckets, Bucket{Time: time.UnixMilli(ms).UTC(), Other: true, Count: n})
	}
	SortBuckets(out.Buckets)
	return out
}

func (c *HistogramCounter) topGroups() map[groupKey]struct{} {
	if !c.grouped {
		return nil
	}
	totals := map[groupKey]int64{}
	for k, n := range c.counts {
		totals[groupKey{k.group, k.present}] += n
	}
	keys := make([]groupKey, 0, len(totals))
	for k := range totals {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if totals[keys[i]] != totals[keys[j]] {
			return totals[keys[i]] > totals[keys[j]]
		}
		return GroupLess(keys[i].label(), keys[j].label())
	})
	if limit := c.in.GroupLimit(); len(keys) > limit {
		keys = keys[:limit]
	}
	top := make(map[groupKey]struct{}, len(keys))
	for _, k := range keys {
		top[k] = struct{}{}
	}
	return top
}

func (k groupKey) label() *string {
	if !k.present {
		return nil
	}
	g := k.group
	return &g
}

func SortBuckets(b []Bucket) {
	sort.SliceStable(b, func(i, j int) bool {
		if !b[i].Time.Equal(b[j].Time) {
			return b[i].Time.Before(b[j].Time)
		}
		if b[i].Other != b[j].Other {
			return b[j].Other
		}
		return GroupLess(b[i].Group, b[j].Group)
	})
}

func GroupLess(a, b *string) bool {
	switch {
	case a == nil:
		return b != nil
	case b == nil:
		return false
	}
	return *a < *b
}
