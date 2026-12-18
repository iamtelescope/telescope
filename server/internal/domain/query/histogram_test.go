package query

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
)

func TestReadHistogram_AutoStepAndDenseSeries(t *testing.T) {
	info, warn := "info", "warn"
	src := &fakeSources{hist: datasources.Histogram{Grouped: true, Total: 6, Buckets: []datasources.Bucket{
		{Time: now.Add(-4 * time.Minute), Group: &warn, Count: 1},
		{Time: now.Add(-4 * time.Minute), Group: &info, Count: 2},
		{Time: now.Add(-2 * time.Second), Count: 3},
	}}}
	svc := newTestService(src, &fakeViews{})

	h, fe, err := svc.ReadHistogram(context.Background(), model.Principal{}, HistogramRequest{
		Source:      "s",
		Query:       &HistogramQuery{Query: "a=1"},
		GroupColumn: strp("level"),
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Equal(t, "level", src.gotIn.GroupBy)
	assert.Equal(t, "a=1", src.gotIn.Query)
	assert.Equal(t, 2*time.Second, src.gotIn.Step, "5 minutes: about 150 intervals of 2s")
	assert.Equal(t, 2*time.Second, h.Step)
	require.Len(t, h.Times, 150)
	assert.Equal(t, now.Add(-5*time.Minute), h.Times[0])
	assert.Equal(t, now.Add(-2*time.Second), h.Times[149])

	require.Len(t, h.Series, 3)
	assert.Nil(t, h.Series[0].Group, "no value first")
	assert.Equal(t, "info", *h.Series[1].Group)
	assert.Equal(t, "warn", *h.Series[2].Group)
	assert.Equal(t, int64(3), h.Series[0].Counts[149])
	assert.Equal(t, int64(2), h.Series[1].Counts[30])
	assert.Equal(t, int64(6), h.Total)
	assert.True(t, h.Grouped)
}

func TestReadHistogram_OneSeries(t *testing.T) {
	src := &fakeSources{hist: datasources.Histogram{
		Total:    2,
		Buckets:  []datasources.Bucket{{Time: now.Add(-time.Minute), Count: 2}},
		Failures: datasources.StreamFailures{Attempted: 2, Failed: 1, FirstError: "gone"},
	}}
	svc := newTestService(src, &fakeViews{})

	h, fe, err := svc.ReadHistogram(context.Background(), model.Principal{}, HistogramRequest{
		Source: "s", Query: &HistogramQuery{}, Step: time.Minute,
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.False(t, h.Grouped)
	require.Len(t, h.Times, 5)
	require.Len(t, h.Series, 1)
	assert.Equal(t, []int64{0, 0, 0, 0, 2}, h.Series[0].Counts)
	require.Len(t, h.Warnings, 1)
	assert.Equal(t, WarningStreamsFailed, h.Warnings[0].Code)
}

func TestReadHistogram_SavedViewGroup(t *testing.T) {
	src := &fakeSources{}
	views := &fakeViews{view: svdomain.SavedView{Data: svdomain.Data{Query: "q", GraphGroupBy: strp("pod")}}}
	svc := newTestService(src, views)

	_, _, err := svc.ReadHistogram(context.Background(), model.Principal{}, HistogramRequest{Source: "s", SavedView: "v"})
	require.NoError(t, err)
	assert.Equal(t, "pod", src.gotIn.GroupBy, "not set: the view's group column")
	assert.Equal(t, "q", src.gotIn.Query)

	_, _, err = svc.ReadHistogram(context.Background(), model.Principal{}, HistogramRequest{Source: "s", SavedView: "v", GroupColumn: strp("")})
	require.NoError(t, err)
	assert.Equal(t, "", src.gotIn.GroupBy, "empty: one series")

	_, _, err = svc.ReadHistogram(context.Background(), model.Principal{}, HistogramRequest{Source: "s", SavedView: "v", GroupColumn: strp("level")})
	require.NoError(t, err)
	assert.Equal(t, "level", src.gotIn.GroupBy)
}

func TestReadHistogram_FieldErrors(t *testing.T) {
	svc := newTestService(&fakeSources{}, &fakeViews{})
	read := func(req HistogramRequest) map[string]string {
		req.Source = "s"
		if req.Query == nil && req.SavedView == "" {
			req.Query = &HistogramQuery{}
		}
		_, fe, err := svc.ReadHistogram(context.Background(), model.Principal{}, req)
		require.NoError(t, err)
		return fe
	}

	assert.Contains(t, read(HistogramRequest{Step: time.Millisecond}), "step", "300000 intervals")
	assert.Contains(t, read(HistogramRequest{Step: 1500 * time.Microsecond}), "step")
	assert.Contains(t, read(HistogramRequest{Start: "yesterday", Step: time.Millisecond}), "from")
	assert.NotContains(t, read(HistogramRequest{Start: "yesterday", Step: time.Millisecond}), "step", "no window, no step check")
	assert.Nil(t, read(HistogramRequest{Step: 10 * time.Second, GroupColumn: strp("labels.app")}))
	assert.Contains(t, read(HistogramRequest{WholeWindow: true, Step: time.Minute}), "step", "one interval has no step to set")
	assert.Contains(t, read(HistogramRequest{MaxGroups: intp(0)}), "max_groups")
	assert.Contains(t, read(HistogramRequest{MaxGroups: intp(1001)}), "max_groups")
	assert.Nil(t, read(HistogramRequest{MaxGroups: intp(1000)}))
}

func intp(n int) *int { return &n }

func TestReadHistogram_WholeWindow(t *testing.T) {
	info := "info"
	src := &fakeSources{hist: datasources.Histogram{Grouped: true, Total: 5, Buckets: []datasources.Bucket{
		{Time: now.Add(-5 * time.Minute), Group: &info, Count: 2},
		{Time: now.Add(-5 * time.Minute), Other: true, Count: 3},
	}}}
	svc := newTestService(src, &fakeViews{})

	h, fe, err := svc.ReadHistogram(context.Background(), model.Principal{}, HistogramRequest{
		Source: "s", Query: &HistogramQuery{}, GroupColumn: strp("level"), WholeWindow: true, MaxGroups: intp(1),
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.True(t, src.gotIn.WholeWindow)
	assert.Equal(t, 1, src.gotIn.MaxGroups)
	assert.Equal(t, 5*time.Minute, src.gotIn.Step)
	assert.Equal(t, 5*time.Minute, h.Step, "the step is the window")
	assert.Equal(t, []time.Time{now.Add(-5 * time.Minute)}, h.Times)
	require.Len(t, h.Series, 2)
	assert.Equal(t, "info", *h.Series[0].Group)
	assert.Equal(t, []int64{2}, h.Series[0].Counts)
	assert.True(t, h.Series[1].Others, "others last")
	assert.Nil(t, h.Series[1].Group)
	assert.Equal(t, []int64{3}, h.Series[1].Counts)
	assert.Equal(t, int64(5), h.Total)
}

func TestDense_OthersSortLast(t *testing.T) {
	a := "a"
	window := datasources.TimeRange{From: now.Add(-2 * time.Second), To: now}
	h := Dense(datasources.Histogram{Grouped: true, Buckets: []datasources.Bucket{
		{Time: now.Add(-time.Second), Other: true, Count: 4},
		{Time: now.Add(-2 * time.Second), Group: &a, Count: 1},
		{Time: now.Add(-2 * time.Second), Count: 2},
	}}, window, time.Second, false)

	require.Len(t, h.Series, 3)
	assert.Nil(t, h.Series[0].Group)
	assert.False(t, h.Series[0].Others)
	assert.Equal(t, "a", *h.Series[1].Group)
	assert.True(t, h.Series[2].Others)
	assert.Equal(t, []int64{0, 4}, h.Series[2].Counts)
}
