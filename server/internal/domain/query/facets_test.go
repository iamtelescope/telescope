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

func TestReadFacets_PassesTheQueryColumnsAndLimit(t *testing.T) {
	src := &fakeSources{facets: datasources.Facets{Total: 3, Columns: []datasources.FacetColumn{{Name: "level"}}}}
	svc := newTestService(src, &fakeViews{})
	limit := 5
	f, fe, err := svc.ReadFacets(context.Background(), model.Principal{}, FacetsRequest{
		Source:  "s",
		Query:   &HistogramQuery{Query: "service='api'", ContextColumns: map[string]string{"scope": "a"}},
		Columns: []string{"level"},
		Limit:   &limit,
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Equal(t, int64(3), f.Total)
	assert.Equal(t, datasources.TimeRange{From: now.Add(-5 * time.Minute), To: now}, f.Window)
	assert.Equal(t, "service='api'", src.gotIn.Query)
	assert.Equal(t, []string{"level"}, src.gotIn.FacetColumns)
	assert.Equal(t, 5, src.gotIn.FacetLimit)
	assert.Equal(t, map[string]any{"scope": "a"}, src.gotIn.ContextColumns)
}

func TestReadFacets_LimitOutOfRange(t *testing.T) {
	for _, n := range []int{0, datasources.MaxFacetLimit + 1} {
		limit := n
		_, fe, err := newTestService(&fakeSources{}, &fakeViews{}).ReadFacets(context.Background(), model.Principal{}, FacetsRequest{Source: "s", Query: &HistogramQuery{}, Limit: &limit})
		require.NoError(t, err)
		assert.Contains(t, fe, "facet_limit", "limit %d", n)
	}
	src := &fakeSources{}
	_, fe, err := newTestService(src, &fakeViews{}).ReadFacets(context.Background(), model.Principal{}, FacetsRequest{Source: "s", Query: &HistogramQuery{}})
	require.NoError(t, err)
	assert.Nil(t, fe)
	assert.Zero(t, src.gotIn.FacetLimit, "not set: the default of the source layer")
}

func TestReadFacets_SavedViewGivesTheFilter(t *testing.T) {
	src := &fakeSources{}
	views := &fakeViews{view: svdomain.SavedView{Data: svdomain.Data{Query: "level='error'"}}}
	_, fe, err := newTestService(src, views).ReadFacets(context.Background(), model.Principal{}, FacetsRequest{Source: "s", SavedView: "v"})
	require.NoError(t, err)
	assert.Nil(t, fe)
	assert.Equal(t, "level='error'", src.gotIn.Query)
}
