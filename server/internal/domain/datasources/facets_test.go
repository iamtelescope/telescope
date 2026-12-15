package datasources

import (
	"testing"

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

func TestFacetCounter_CountsEveryColumnOfEveryRow(t *testing.T) {
	c := NewFacetCounter([]string{"level", "code"})
	c.Add(map[string]any{"level": "INFO", "code": 200})
	c.Add(map[string]any{"level": "INFO", "code": int64(500)})
	c.Add(map[string]any{"level": "WARN"})
	c.Add(map[string]any{"level": nil, "code": 200})
	f := c.Facets(DefaultFacetLimit)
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
	col := FinishFacet("x", []FacetValue{{Value: &c, Count: 1}, {Value: &a, Count: 5}, {Value: &b, Count: 3}}, 10, 2)
	names, _ := valuesOf(col)
	assert.Equal(t, []string{"a", "b"}, names)
	assert.True(t, col.Truncated)
	assert.Equal(t, int64(2), col.Other, "the total less the rows of the values shown")

	empty := FinishFacet("y", nil, 0, 2)
	assert.NotNil(t, empty.Values)
	assert.False(t, empty.Truncated)
}

func TestFacetValueLimit(t *testing.T) {
	assert.Equal(t, DefaultFacetLimit, ReadInput{}.FacetValueLimit())
	assert.Equal(t, 7, ReadInput{FacetLimit: 7}.FacetValueLimit())
	assert.Equal(t, MaxFacetLimit, ReadInput{FacetLimit: MaxFacetLimit + 5}.FacetValueLimit())
}

func TestFacetable(t *testing.T) {
	for _, typ := range []string{"String", "LowCardinality(Nullable(String))", "UInt8", "Enum8('a' = 1)", "VARCHAR(255)", "string", "DateTime"} {
		assert.True(t, Facetable(typ, false), typ)
	}
	for _, typ := range []string{"JSON", "Map(String, String)", "Array(UInt8)", "Object('json')", "MAP<STRING,INT>", "ARRAY<INT>", "STRUCT<a INT>", "json"} {
		assert.False(t, Facetable(typ, false), typ)
	}
	assert.False(t, Facetable("String", true), "a string that holds JSON")
}
