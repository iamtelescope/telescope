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
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type fakeSources struct {
	sourcesdomain.Service
	hist    datasources.Histogram
	facets  datasources.Facets
	page    datasources.Page
	gotReq  sourcesdomain.PageRequest
	gotIn   datasources.ReadInput
	gotSize int
	readErr error
}

func (f *fakeSources) ReadPage(_ context.Context, _ model.Principal, _ string, req sourcesdomain.PageRequest) (datasources.Page, map[string]string, error) {
	f.gotReq, f.gotIn, f.gotSize = req, req.Input, req.PageSize
	if len(req.InputErrs) > 0 {
		return datasources.Page{}, req.InputErrs, nil
	}
	return f.page, nil, f.readErr
}

func (f *fakeSources) ReadFacets(_ context.Context, _ model.Principal, _ string, req sourcesdomain.FacetsRequest) (datasources.Facets, map[string]string, error) {
	f.gotIn = req.Input
	if len(req.InputErrs) > 0 {
		return datasources.Facets{}, req.InputErrs, nil
	}
	return f.facets, nil, f.readErr
}

func (f *fakeSources) ReadHistogram(_ context.Context, _ model.Principal, _ string, req sourcesdomain.HistogramRequest) (datasources.Histogram, map[string]string, error) {
	f.gotIn = req.Input
	if len(req.InputErrs) > 0 {
		return datasources.Histogram{}, req.InputErrs, nil
	}
	return f.hist, nil, f.readErr
}

type fakeViews struct {
	svdomain.Service
	view svdomain.SavedView
	err  error
}

func (f *fakeViews) Get(context.Context, model.Principal, string, string) (svdomain.SavedView, error) {
	return f.view, f.err
}

var now = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

func newTestService(src *fakeSources, views *fakeViews) *service {
	return &service{sources: src, views: views, now: func() time.Time { return now }}
}

func strp(s string) *string { return &s }

func TestReadLogs_QueryWithDefaults(t *testing.T) {
	src := &fakeSources{}
	svc := newTestService(src, &fakeViews{})

	_, fe, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s",
		Query:  &LogQuery{Query: "level='error'", ContextColumns: map[string]string{"scope": "a"}},
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.True(t, src.gotReq.DefaultColumns, "no columns: the source's default columns")
	assert.Equal(t, "", src.gotIn.Columns)
	assert.Equal(t, "level='error'", src.gotIn.Query)
	assert.Equal(t, map[string]any{"scope": "a"}, src.gotIn.ContextColumns)
	assert.Equal(t, datasources.TimeRange{From: now.Add(-5 * time.Minute), To: now}, src.gotIn.Range)
}

func TestReadLogs_OwnColumnsAndWindow(t *testing.T) {
	src := &fakeSources{}
	svc := newTestService(src, &fakeViews{})
	_, fe, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source:   "s",
		Query:    &LogQuery{Columns: strp("body")},
		Start:    "2026-11-25T10:00:00.5Z",
		End:      "now-1h",
		PageSize: 7,
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Equal(t, "body", src.gotIn.Columns)
	assert.False(t, src.gotReq.DefaultColumns)
	assert.Equal(t, 7, src.gotSize)
	assert.Equal(t, datasources.TimeRange{
		From: time.Date(2026, 11, 25, 10, 0, 0, 500_000_000, time.UTC),
		To:   now.Add(-time.Hour),
	}, src.gotIn.Range)
}

func TestReadLogs_SavedView(t *testing.T) {
	src := &fakeSources{page: datasources.Page{Next: &datasources.Position{Before: now.Add(-time.Minute)}}}
	views := &fakeViews{view: svdomain.SavedView{Version: 3, Data: svdomain.Data{
		Columns:        strp("msg"),
		Query:          "a=1",
		RawQuery:       "1=1",
		From:           svdomain.TimePoint{Relative: "now-1h"},
		To:             svdomain.At(now.Add(-10 * time.Minute)),
		ContextColumns: map[string]string{"k": "v"},
	}}}
	svc := newTestService(src, views)

	page, fe, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{Source: "s", SavedView: "v"})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Equal(t, "msg", src.gotIn.Columns)
	assert.Equal(t, "a=1", src.gotIn.Query)
	assert.Equal(t, "1=1", src.gotIn.RawQuery)
	window := datasources.TimeRange{From: now.Add(-time.Hour), To: now.Add(-10 * time.Minute)}
	assert.Equal(t, window, src.gotIn.Range)
	require.NotNil(t, page.Next)
	assert.Equal(t, Resume{Window: window, Before: now.Add(-time.Minute), ViewVersion: 3}, *page.Next)

	_, _, err = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{Source: "s", SavedView: "v", Start: "now-2h"})
	require.NoError(t, err)
	assert.Equal(t, now.Add(-2*time.Hour), src.gotIn.Range.From, "the request's start wins over the view's")
}

func TestReadLogs_SavedViewOutOfBounds(t *testing.T) {
	far := time.Date(2611, 6, 23, 10, 20, 0, 0, time.UTC)
	src := &fakeSources{}
	views := &fakeViews{view: svdomain.SavedView{Version: 1, Data: svdomain.Data{
		Columns: strp("msg"),
		From:    svdomain.At(far),
		To:      svdomain.At(far.Add(time.Minute)),
	}}}
	svc := newTestService(src, views)

	_, fe, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{Source: "s", SavedView: "v"})
	require.NoError(t, err)
	bounds := "Expected a time between 1970-01-01 and 2262-01-01."
	assert.Equal(t, map[string]string{"from": bounds, "to": bounds}, fe)
	assert.Zero(t, src.gotIn.Range, "nothing reaches the source")
}

func TestReadLogs_Resume(t *testing.T) {
	src := &fakeSources{}
	views := &fakeViews{view: svdomain.SavedView{Version: 4}}
	svc := newTestService(src, views)
	window := datasources.TimeRange{From: now.Add(-time.Hour), To: now}
	before := now.Add(-30 * time.Minute)

	_, _, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", Query: &LogQuery{Columns: strp("a")},
		Resume: &Resume{Window: window, Before: before},
	})
	require.NoError(t, err)
	assert.Equal(t, datasources.TimeRange{From: window.From, To: before}, src.gotIn.Range)

	_, _, err = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", SavedView: "v",
		Resume: &Resume{Window: window, Before: before, ViewVersion: 3},
	})
	assert.ErrorIs(t, err, ErrViewChanged)
}

func TestReadLogs_FieldErrors(t *testing.T) {
	svc := newTestService(&fakeSources{}, &fakeViews{})
	src := &fakeSources{}
	svc = newTestService(src, &fakeViews{})
	_, fe, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{Source: "s"})
	require.NoError(t, err)
	assert.Contains(t, fe, "spec")
	assert.Contains(t, src.gotReq.InputErrs, "spec", "the error goes to ReadPage, which checks rights first")

	_, fe, _ = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{Source: "s", Query: &LogQuery{}, SavedView: "v"})
	assert.Contains(t, fe, "spec")

	_, fe, _ = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", Query: &LogQuery{Columns: strp("a")}, Start: "yesterday", End: "now-1h",
	})
	assert.Contains(t, fe["from"], "RFC 3339")

	_, fe, _ = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", Query: &LogQuery{Columns: strp("a")}, Start: "now", End: "now-1h",
	})
	assert.Equal(t, "The start must be before the end.", fe["from"])

	_, fe, _ = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", Query: &LogQuery{Columns: strp("a")}, Start: "2026-11-25T12:00:00Z", End: "2026-11-25T12:00:00Z",
	})
	assert.Equal(t, "The start must be before the end.", fe["from"], "an empty window is refused too")

	_, fe, _ = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", Query: &LogQuery{Columns: strp("a")}, Start: "9999-01-01T00:00:00Z", End: "now",
	})
	assert.Equal(t, "Expected a time between 1970-01-01 and 2262-01-01.", fe["from"])

	_, fe, _ = svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{
		Source: "s", Query: &LogQuery{Columns: strp("a")}, Start: "1795600800000",
	})
	assert.Contains(t, fe, "from", "milliseconds are a /ui/v1 form, not an API one")
}

func TestReadLogs_ColumnTypes(t *testing.T) {
	src := &fakeSources{page: datasources.Page{Columns: []datasources.ProjectedColumn{
		{Name: "n", Source: datasources.Column{Name: "n", Type: "Nullable(UInt64)"}},
		{Name: "parts", Source: datasources.Column{Name: "body", Type: "String"}, OutputType: "array"},
		{Name: "body.user", Source: datasources.Column{Name: "body", Type: "String", JSONString: true}, Segmented: true},
		{Name: "body", Source: datasources.Column{Name: "body", Type: "String", JSONString: true}},
	}}}
	svc := newTestService(src, &fakeViews{})
	page, _, err := svc.ReadLogs(context.Background(), model.Principal{}, LogsRequest{Source: "s", Query: &LogQuery{Columns: strp("x")}})
	require.NoError(t, err)
	assert.Equal(t, []Column{
		{Name: "n", Type: TypeUint, SourceType: "Nullable(UInt64)"},
		{Name: "parts", Type: TypeList},
		{Name: "body.user", Type: TypeUnspecified},
		{Name: "body", Type: TypeUnspecified, SourceType: "String"},
	}, page.Columns)
}

func TestTypeOfSource(t *testing.T) {
	cases := map[string]ValueType{
		"String":                           TypeString,
		"LowCardinality(String)":           TypeString,
		"LowCardinality(Nullable(String))": TypeString,
		"UInt8":                            TypeUint,
		"Int64":                            TypeInt,
		"Float64":                          TypeDouble,
		"Decimal(18, 4)":                   TypeString,
		"Bool":                             TypeBool,
		"DateTime64(9, 'UTC')":             TypeTime,
		"Date32":                           TypeTime,
		"Array(String)":                    TypeList,
		"Map(String, String)":              TypeMap,
		"UUID":                             TypeString,
		"Enum8('a' = 1)":                   TypeString,
		"JSON":                             TypeUnspecified,
		"bigint":                           TypeInt,
		"largeint":                         TypeInt,
		"varchar(65533)":                   TypeString,
		"datetime":                         TypeTime,
		"boolean":                          TypeBool,
		"double":                           TypeDouble,
		"json":                             TypeUnspecified,
		"string":                           TypeString,
	}
	for in, want := range cases {
		assert.Equal(t, want, TypeOfSource(in), in)
	}
}

func TestParseTimePoint(t *testing.T) {
	got, err := ParseTimePoint("now-15m", now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(-15*time.Minute), got)

	got, err = ParseTimePoint("2026-11-25T13:00:00+01:00", now)
	require.NoError(t, err)
	assert.Equal(t, now, got)

	for _, bad := range []string{"", "now-1w", "1795600800000", "2026-11-25"} {
		_, err := ParseTimePoint(bad, now)
		assert.Error(t, err, bad)
	}
}
