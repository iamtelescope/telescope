package sources

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type windowFacets struct {
	datasources.DataSource
	asked []datasources.TimeRange
	slow  time.Duration
	fail  int
	hang  int
}

func (w *windowFacets) FetchFacets(ctx context.Context, _ datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
	w.asked = append(w.asked, in.Range)
	if w.fail == len(w.asked) {
		return datasources.Facets{}, nil, errors.New("boom")
	}
	if w.hang == len(w.asked) {
		<-ctx.Done()
		return datasources.Facets{}, nil, ctx.Err()
	}
	time.Sleep(w.slow)
	info := "INFO"
	return datasources.Facets{Total: 2, Columns: []datasources.FacetColumn{{
		Name: "level", Values: []datasources.FacetValue{{Value: &info, Count: 2}},
	}}}, nil, nil
}

func countWindows(ds *windowFacets, whole datasources.TimeRange, anchor time.Time) (datasources.Facets, error) {
	ctx := context.Background()
	run := &fetchRun{parent: ctx, ctx: ctx, cancel: func() {}, sent: func() int { return 0 }, outcome: outcomeOK}
	out, _, err := windowedFacets(run, fetchTarget{ds: ds}, datasources.ReadInput{Range: whole, FacetAnchor: anchor})
	return out, err
}

func TestWindowedFacets_GoBackFromTheAnchorToTheStartOfTheRange(t *testing.T) {
	to := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	whole := datasources.TimeRange{From: to.Add(-time.Hour), To: to}
	ds := &windowFacets{}
	out, err := countWindows(ds, whole, to.Add(-time.Minute))
	require.NoError(t, err)

	require.Len(t, ds.asked, 3)
	assert.Equal(t, datasources.TimeRange{From: to.Add(-time.Minute), To: to}, ds.asked[0])
	assert.Equal(t, datasources.TimeRange{From: to.Add(-16 * time.Minute), To: to.Add(-time.Minute)}, ds.asked[1])
	assert.Equal(t, datasources.TimeRange{From: whole.From, To: to.Add(-16 * time.Minute)}, ds.asked[2])
	for i := 1; i < len(ds.asked); i++ {
		assert.Equal(t, ds.asked[i-1].From, ds.asked[i].To)
	}
	assert.Equal(t, whole.From, out.From)
	assert.Equal(t, int64(6), out.Total)
	require.Len(t, out.Columns, 1)
	assert.Equal(t, int64(6), out.Columns[0].Values[0].Count)
	assert.Len(t, out.Windows, 3)
	assert.Empty(t, out.Stopped)
}

func TestWindowedFacets_StopWhenTheNextWindowWouldNotFitTheBudget(t *testing.T) {
	old := facetsBudget
	facetsBudget = 100 * time.Millisecond
	t.Cleanup(func() { facetsBudget = old })

	to := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	whole := datasources.TimeRange{From: to.Add(-24 * time.Hour), To: to}
	ds := &windowFacets{slow: 40 * time.Millisecond}
	out, err := countWindows(ds, whole, time.Time{})
	require.NoError(t, err)

	require.Len(t, ds.asked, 1)
	assert.Equal(t, to.Add(-5*time.Minute), out.From)
	assert.Equal(t, int64(2), out.Total)
}

func TestWindowedFacets_AFailureAfterTheFirstWindowKeepsTheCount(t *testing.T) {
	to := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	whole := datasources.TimeRange{From: to.Add(-24 * time.Hour), To: to}
	ds := &windowFacets{fail: 2}
	out, err := countWindows(ds, whole, time.Time{})
	require.NoError(t, err)

	assert.Equal(t, to.Add(-5*time.Minute), out.From)
	assert.Equal(t, int64(2), out.Total)
	assert.NotEmpty(t, out.Stopped)
	require.Len(t, out.Windows, 2)
	assert.True(t, out.Windows[1].Failed)

	_, err = countWindows(&windowFacets{fail: 1}, whole, time.Time{})
	require.Error(t, err)
}

func TestWindowedFacets_AWindowPastTheBudgetIsCutAndLeftOut(t *testing.T) {
	old := facetsBudget
	facetsBudget = 100 * time.Millisecond
	t.Cleanup(func() { facetsBudget = old })

	to := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	whole := datasources.TimeRange{From: to.Add(-24 * time.Hour), To: to}
	ds := &windowFacets{hang: 2}
	began := time.Now()
	out, err := countWindows(ds, whole, to.Add(-time.Second))
	require.NoError(t, err)

	assert.Less(t, time.Since(began), 2*time.Second)
	require.Len(t, ds.asked, 2)
	assert.Equal(t, to.Add(-time.Second), out.From)
	assert.Equal(t, int64(2), out.Total)
	assert.Empty(t, out.Stopped)
	assert.Len(t, out.Windows, 1)
}
