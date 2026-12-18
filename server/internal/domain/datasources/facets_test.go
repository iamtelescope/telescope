package datasources

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func text(v *string) string {
	if v == nil {
		return "<null>"
	}
	return *v
}

func valuesOf(c FacetColumn) ([]string, []int64) {
	names, counts := []string{}, []int64{}
	for _, v := range c.Values {
		names = append(names, text(v.Value))
		counts = append(counts, v.Count)
	}
	return names, counts
}

func TestFacetable_SharedCases(t *testing.T) {
	_, filename, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(filename), "..", "..", "..", "..", "tests-data", "facets", "facetable.json"))
	require.NoError(t, err)
	var cases []struct {
		Type       string `json:"type"`
		JSONString bool   `json:"jsonstring"`
		Facetable  bool   `json:"facetable"`
	}
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.NotEmpty(t, cases)
	for _, c := range cases {
		assert.Equal(t, c.Facetable, Facetable(c.Type, c.JSONString), "%s (jsonstring %v)", c.Type, c.JSONString)
	}
}

func TestFacetCounter_CountsEveryColumnOfEveryRow(t *testing.T) {
	c := NewFacetCounter([]string{"level", "code"})
	c.Add(map[string]any{"level": "INFO", "code": 200})
	c.Add(map[string]any{"level": "INFO", "code": int64(500)})
	c.Add(map[string]any{"level": "WARN"})
	c.Add(map[string]any{"level": nil, "code": 200})
	f := c.Facets(ReadInput{})
	require.Len(t, f.Columns, 2)
	assert.Equal(t, int64(4), f.Total)

	names, counts := valuesOf(f.Columns[0])
	assert.Equal(t, []string{"INFO", "WARN", "<null>"}, names, "most rows first, a tie by value, no value last")
	assert.Equal(t, []int64{2, 1, 1}, counts)

	names, counts = valuesOf(f.Columns[1])
	assert.Equal(t, []string{"200", "500", "<null>"}, names, "a missing key counts as no value")
	assert.Equal(t, []int64{2, 1, 1}, counts)
	assert.Zero(t, f.Columns[1].Other)
	assert.False(t, f.Columns[1].Truncated)
}

func TestFinishFacet_CutsAtTheLimitAndCountsTheRest(t *testing.T) {
	a, b, c := "a", "b", "c"
	col := FinishFacet("x", []FacetValue{{Value: &c, Count: 1}, {Value: &a, Count: 5}, {Value: &b, Count: 3}}, 10, 0, 2)
	names, _ := valuesOf(col)
	assert.Equal(t, []string{"a", "b"}, names)
	assert.True(t, col.Truncated)
	assert.Equal(t, int64(2), col.Other, "the total less the rows of the values shown")

	empty := FinishFacet("y", nil, 0, 0, 2)
	assert.NotNil(t, empty.Values)
	assert.False(t, empty.Truncated)
}

func TestFinishFacet_OrderKeepsTheWholeCountsAndNarrowedOnesFollow(t *testing.T) {
	a, b, c := "a", "b", "c"
	col := FinishFacet("x", []FacetValue{{Value: &a, Count: 5}, {Value: &b, Count: 3, Narrowed: 3}, {Value: &c, Count: 1, Narrowed: 1}}, 9, 4, 2)
	names, _ := valuesOf(col)
	assert.Equal(t, []string{"a", "b"}, names, "a selection does not move the values")
	assert.Equal(t, int64(0), col.Values[0].Narrowed)
	assert.Equal(t, int64(3), col.Values[1].Narrowed)
	assert.Equal(t, int64(1), col.NarrowedOther)
}

func TestFacetCollector_AMapColumnGivesOneFacetPerKey(t *testing.T) {
	p := func(s string) *string { return &s }
	c := NewFacetCollector(ReadInput{FacetColumns: []string{"attrs", "level"}, FacetLimit: 1, FacetKeys: 2})
	c.Add(FacetRow{Index: -1, Value: FacetValue{Count: 10, Narrowed: 4}})
	c.Add(FacetRow{Index: 0, Key: p("user"), Value: FacetValue{Value: p("bob"), Count: 2}, KeyRows: 3, KeyNarrowed: 1})
	c.Add(FacetRow{Index: 0, Key: p("method"), Value: FacetValue{Value: p("GET"), Count: 5, Narrowed: 2}, KeyRows: 7, KeyNarrowed: 4})
	c.Add(FacetRow{Index: 0, Key: p("method"), Value: FacetValue{Value: p("PUT"), Count: 2, Narrowed: 2}, KeyRows: 7, KeyNarrowed: 4})
	c.Add(FacetRow{Index: 0, Key: p("rare"), Value: FacetValue{Value: p("x"), Count: 1}, KeyRows: 1})
	c.Add(FacetRow{Index: 1, Value: FacetValue{Value: p("INFO"), Count: 10, Narrowed: 4}})
	f := c.Facets(func(name string) bool { return name == "attrs" }, true)

	require.Len(t, f.Columns, 3)
	assert.Equal(t, int64(10), f.Total)
	assert.Equal(t, int64(4), f.NarrowedTotal)
	assert.Equal(t, []string{"attrs"}, f.MoreKeys, "a third key is there")
	assert.Equal(t, "method", *f.Columns[0].Key, "the key in the most rows first")
	assert.Equal(t, int64(2), f.Columns[0].Other, "of the rows with the key, not of all rows")
	assert.Equal(t, int64(2), f.Columns[0].NarrowedOther)
	assert.True(t, f.Columns[0].Truncated)
	assert.Equal(t, "user", *f.Columns[1].Key)
	assert.Equal(t, int64(1), f.Columns[1].Other)
	assert.Nil(t, f.Columns[2].Key)
}

func TestFacetValueLimit(t *testing.T) {
	assert.Equal(t, DefaultFacetLimit, ReadInput{}.FacetValueLimit())
	assert.Equal(t, 7, ReadInput{FacetLimit: 7}.FacetValueLimit())
	assert.Equal(t, MaxFacetLimit, ReadInput{FacetLimit: MaxFacetLimit + 5}.FacetValueLimit())
}

func TestFacetable(t *testing.T) {
	for _, typ := range []string{"String", "LowCardinality(Nullable(String))", "UInt8", "Enum8('a' = 1)", "VARCHAR(255)", "string", "DateTime", "Map(String, String)", "MAP<STRING,INT>"} {
		assert.True(t, Facetable(typ, false), typ)
	}
	for _, typ := range []string{"JSON", "Map(String, Array(String))", "Array(UInt8)", "Object('json')", "ARRAY<INT>", "STRUCT<a INT>", "json"} {
		assert.False(t, Facetable(typ, false), typ)
	}
	assert.False(t, Facetable("String", true), "a string that holds JSON")
}

func TestFacetByDefault(t *testing.T) {
	for _, typ := range []string{
		"String", "LowCardinality(Nullable(String))", "UInt64", "Bool", "UUID", "Enum8('update' = 1, 'float' = 2)",
		"Map(LowCardinality(String), String)", "varchar(65533)", "bigint", "map<varchar(64), varchar(64)>",
	} {
		assert.True(t, FacetByDefault(typ), typ)
	}
	for _, typ := range []string{
		"DateTime64(9)", "Nullable(DateTime)", "LowCardinality(Nullable(Date))", "Date32", "Float64", "Decimal(10, 2)",
		"JSON", "Array(String)", "Map(String, Array(String))", "AggregateFunction(count)",
		"datetime", "date", "double", "decimal(10,2)", "array<int>", "struct<a int>", "json", "bitmap", "hll", "varbinary(16)",
	} {
		assert.False(t, FacetByDefault(typ), typ)
	}
}

func TestFacetCounter_AllValuesAndSearch(t *testing.T) {
	c := NewFacetCounter([]string{"pod"})
	for i := range DefaultFacetLimit + 50 {
		c.Add(map[string]any{"pod": fmt.Sprintf("api-%d", i)})
	}
	c.Add(map[string]any{"pod": "Worker"})
	c.Add(map[string]any{"pod": nil})

	assert.Len(t, c.Facets(ReadInput{}).Columns[0].Values, DefaultFacetLimit)
	all := c.Facets(ReadInput{AllFacetValues: true}).Columns[0]
	assert.Len(t, all.Values, DefaultFacetLimit+52)
	assert.False(t, all.Truncated)

	found := c.Facets(ReadInput{FacetSearch: "wORK"}).Columns[0]
	require.Len(t, found.Values, 1)
	assert.Equal(t, "Worker", *found.Values[0].Value)
	assert.Zero(t, found.Other, "other is of the values that match")
	assert.Equal(t, int64(100), c.Facets(ReadInput{FacetSearch: "api", FacetLimit: 50}).Columns[0].Other)
}

func TestFacetCollector_SearchCountsOtherOfTheMatches(t *testing.T) {
	a, b := "a1", "a2"
	c := NewFacetCollector(ReadInput{FacetColumns: []string{"svc"}, FacetLimit: 1, FacetSearch: "a"})
	c.Add(FacetRow{Index: -1, Value: FacetValue{Count: 100, Narrowed: 50}})
	c.Add(FacetRow{Index: 0, Value: FacetValue{Value: &a, Count: 5, Narrowed: 2}, KeyRows: 8, KeyNarrowed: 3})
	c.Add(FacetRow{Index: 0, Value: FacetValue{Value: &b, Count: 3, Narrowed: 1}, KeyRows: 8, KeyNarrowed: 3})
	col := c.Facets(func(string) bool { return false }, true).Columns[0]
	assert.Equal(t, int64(3), col.Other)
	assert.Equal(t, int64(1), col.NarrowedOther)
	assert.True(t, col.Truncated)
}

func TestMergeFacets_SumsTheValuesAndKeepsTheKeysOfBoth(t *testing.T) {
	a, b, k1, k2 := "a", "b", "k1", "k2"
	left := Facets{Total: 5, Narrowed: true, NarrowedTotal: 2, MoreKeys: []string{"labels"}, Columns: []FacetColumn{
		{Name: "level", Values: []FacetValue{{Value: &a, Count: 3, Narrowed: 1}, {Count: 1}}, Other: 1, NarrowedOther: 1},
		{Name: "labels", Key: &k1, Values: []FacetValue{{Value: &a, Count: 2}}},
	}}
	right := Facets{Total: 7, MoreKeys: []string{"labels", "tags"}, Columns: []FacetColumn{
		{Name: "level", Values: []FacetValue{{Value: &b, Count: 4}, {Value: &a, Count: 2, Narrowed: 2}, {Count: 1}}, Truncated: true},
		{Name: "labels", Key: &k2, Values: []FacetValue{{Value: &b, Count: 1}}},
	}}
	got := MergeFacets(left, right)

	assert.Equal(t, int64(12), got.Total)
	assert.True(t, got.Narrowed)
	assert.Equal(t, []string{"labels", "tags"}, got.MoreKeys)
	require.Len(t, got.Columns, 3)
	assert.Equal(t, []FacetValue{{Value: &a, Count: 5, Narrowed: 3}, {Value: &b, Count: 4}, {Count: 2}}, got.Columns[0].Values)
	assert.Equal(t, int64(1), got.Columns[0].Other)
	assert.True(t, got.Columns[0].Truncated)
	assert.Equal(t, &k1, got.Columns[1].Key)
	assert.Equal(t, &k2, got.Columns[2].Key)
}

func TestRowFacets_CountsWhatTheRowsHoldAndLeavesOutWhatItCannotName(t *testing.T) {
	info := "INFO"
	var none *string
	res := ReadResult{
		Columns: []Column{{Name: "level"}, {Name: "code"}, {Name: "at"}, {Name: "labels"}},
		Rows: []Row{
			{Values: []any{"INFO", uint16(200), time.Unix(1, 0), map[string]string{"env": "prod", "zone": "a"}}},
			{Values: []any{&info, uint16(500), time.Unix(2, 0), map[string]string{"env": "dev"}}},
			{Values: []any{none, uint16(200), time.Unix(3, 0), map[string]string{}}},
		},
	}
	got := RowFacets(res, []string{"level", "code", "at", "labels", "gone"}, map[string]bool{"labels": true}, ReadInput{})

	assert.Equal(t, int64(3), got.Total)
	require.Len(t, got.Columns, 4)
	assert.Equal(t, "level", got.Columns[0].Name)
	assert.Equal(t, []FacetValue{{Value: &info, Count: 2}, {Count: 1}}, got.Columns[0].Values)
	ok, failed := "200", "500"
	assert.Equal(t, []FacetValue{{Value: &ok, Count: 2}, {Value: &failed, Count: 1}}, got.Columns[1].Values)
	env, zone, prod, dev := "env", "zone", "prod", "dev"
	assert.Equal(t, &env, got.Columns[2].Key)
	assert.Equal(t, []FacetValue{{Value: &dev, Count: 1}, {Value: &prod, Count: 1}}, got.Columns[2].Values)
	assert.Equal(t, &zone, got.Columns[3].Key)
}

func TestNextFacetWindow(t *testing.T) {
	to := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	whole := TimeRange{From: to.Add(-time.Hour), To: to}

	first := NextFacetWindow(whole, time.Time{}, nil)
	assert.Equal(t, TimeRange{From: to.Add(-5 * time.Minute), To: to}, first)
	second := NextFacetWindow(whole, time.Time{}, &first)
	assert.Equal(t, TimeRange{From: to.Add(-20 * time.Minute), To: to.Add(-5 * time.Minute)}, second)
	third := NextFacetWindow(whole, time.Time{}, &second)
	assert.Equal(t, TimeRange{From: whole.From, To: to.Add(-20 * time.Minute)}, third)

	assert.Equal(t, TimeRange{From: to.Add(-time.Second), To: to}, NextFacetWindow(whole, to.Add(-time.Second), nil))
	assert.Equal(t, whole, NextFacetWindow(whole, whole.From, nil))
	assert.Equal(t, whole, NextFacetWindow(whole, whole.From.Add(-time.Minute), nil))
	assert.Equal(t, first, NextFacetWindow(whole, to, nil))
}

func TestFacetSearchMatcher(t *testing.T) {
	contains := FacetSearchMatcher(ReadInput{FacetSearch: "5%"})
	assert.True(t, contains("at 5% now"))
	assert.False(t, contains("45858"))

	for pattern, cases := range map[string]map[string]bool{
		"45%58":    {"45858": true, "4558": true, "x45858": false, "45859": false},
		"prod-_":   {"PROD-a": true, "prod-ab": false},
		"45858":    {"45858": true, "458580": false},
		`100\%`:    {"100%": true, "1000": false},
		`a\_b`:     {"a_b": true, "axb": false},
		"a.b(c)%":  {"a.b(c)d": true, "axb(c)": false},
		`back\\%`:  {`back\%`: true, `back\slash`: false},
		`trail\`:   {`trail\`: true},
		`a\b`:      {`a\b`: true},
		"%":        {"": true, "any": true},
		"%line%":   {"two\nlines": true},
		"_":        {"я": true, "яя": false},
		"[a-z]{2}": {"[a-z]{2}": true, "ab": false},
	} {
		like := FacetSearchMatcher(ReadInput{FacetSearch: pattern, FacetSearchLike: true})
		for value, want := range cases {
			assert.Equal(t, want, like(value), "%q like %q", value, pattern)
		}
	}
}

func TestFacetCounter_SearchByAPattern(t *testing.T) {
	c := NewFacetCounter([]string{"id"})
	for _, id := range []string{"45858", "45958", "145858"} {
		c.Add(map[string]any{"id": id})
	}
	got := c.Facets(ReadInput{FacetSearch: "45_58", FacetSearchLike: true})
	require.Len(t, got.Columns, 1)
	assert.Len(t, got.Columns[0].Values, 2)
}
