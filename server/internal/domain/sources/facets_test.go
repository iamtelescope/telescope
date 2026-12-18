package sources

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

func clickhouseFacetInput(cols ...Column) Input {
	sev := ""
	return Input{
		Kind:                 "clickhouse",
		Slug:                 "c1",
		Name:                 "C",
		TimeColumn:           "ts",
		SeverityColumn:       &sev,
		Columns:              append([]Column{{Name: "ts", Type: "DateTime64(3)"}}, cols...),
		Connection:           "ch",
		Data:                 &ClickhouseData{Database: "d", Table: "t"},
		DefaultChosenColumns: []string{"ts"},
	}
}

func TestValidateCreate_FacetOnAScalarColumn(t *testing.T) {
	for _, typ := range []string{"String", "LowCardinality(String)", "Nullable(Int32)", "Enum8('a' = 1)", "Bool"} {
		_, errs := ValidateCreate("clickhouse", clickhouseFacetInput(Column{Name: "c", Type: typ, Facet: true}))
		assert.NotContains(t, errs, "columns", "%s can be a facet", typ)
	}
}

func TestValidateCreate_FacetRefused(t *testing.T) {
	in := clickhouseFacetInput()
	in.Columns[0].Facet = true
	_, errs := ValidateCreate("clickhouse", in)
	assert.Equal(t, `column "ts": the time column cannot be a facet`, errs["columns"])

	for _, c := range []Column{
		{Name: "c", Type: "JSON"},
		{Name: "c", Type: "Map(String, Array(String))"},
		{Name: "c", Type: "Array(String)"},
		{Name: "c", Type: "Object('json')"},
		{Name: "c", Type: "MAP<VARCHAR, JSON>"},
		{Name: "c", Type: "ARRAY<INT>"},
		{Name: "c", Type: "STRUCT<a INT>"},
		{Name: "c", Type: "String", JSONString: true},
	} {
		c.Facet = true
		_, errs := ValidateCreate("clickhouse", clickhouseFacetInput(c))
		assert.Equal(t, `column "c": a column that holds JSON, an array or a struct cannot be a facet`, errs["columns"],
			"%s (jsonstring %v)", c.Type, c.JSONString)
	}
}

func TestColumns_FacetRoundTripsAndDefaultsToOff(t *testing.T) {
	encoded, err := encodeColumns([]Column{{Name: "level", Type: "String", Facet: true}, {Name: "body", Type: "String"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"level":{"display_name":"","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false,"facet":true},
		"body":{"display_name":"","type":"String","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false}
	}`, string(encoded), "facet is left out when it is off")

	cols, err := decodeStoredColumns(json.RawMessage(`{"level":{"type":"String","group_by":true}}`))
	require.NoError(t, err)
	require.Len(t, cols, 1)
	assert.False(t, cols[0].Facet, "a column stored before facets is not a facet, even when it can group")
}

func facetsOf(cols []Column) []string {
	out := []string{}
	for _, c := range cols {
		if c.Facet {
			out = append(out, c.Name)
		}
	}
	return out
}

func TestFixedColumns_NewSourcesGetTheDefaultFacets(t *testing.T) {
	in, errs := fitFixedSchema(Input{Kind: "docker"})
	require.Empty(t, errs)
	assert.ElementsMatch(t, []string{"severity", "container_name", "stream", "status"}, facetsOf(in.Columns))

	in, errs = fitFixedSchema(Input{Kind: "kubernetes"})
	require.Empty(t, errs)
	assert.ElementsMatch(t, []string{"severity", "context", "namespace", "container", "node", "status"}, facetsOf(in.Columns))
}

func TestFixedColumns_TheGivenFacetFlagWins(t *testing.T) {
	in, errs := fitFixedSchema(Input{Kind: "docker", Columns: []Column{
		{Name: "stream", Type: "string"},
		{Name: "container_id", Type: "string", Facet: true},
	}})
	require.Empty(t, errs)
	got := facetsOf(in.Columns)
	assert.Contains(t, got, "container_id")
	assert.NotContains(t, got, "stream", "a column the caller sent keeps its own flag")
	assert.Contains(t, got, "severity", "a column the caller left out comes from the schema")
}

func TestFixedColumns_ASourceSavedBeforeFacetsHasNone(t *testing.T) {
	src, err := sourceFromStore(store.Source{
		Kind:    "docker",
		Columns: []byte(`{"severity":{"type":"string","group_by":true},"stream":{"type":"string","group_by":true}}`),
	}, nil)
	require.NoError(t, err)
	got := facetsOf(src.Columns)
	assert.NotContains(t, got, "severity")
	assert.NotContains(t, got, "stream")
}

func TestSourceFacetColumns_OnlyFlaggedColumnsThatCanBeOne(t *testing.T) {
	cols, err := encodeColumns([]Column{
		{Name: "ts", Type: "DateTime", Facet: true},
		{Name: "level", Type: "String", Facet: true},
		{Name: "attrs", Type: "Map(String, String)", Facet: true},
		{Name: "tags", Type: "Array(String)", Facet: true},
		{Name: "body", Type: "String"},
	})
	require.NoError(t, err)
	got, byKey, err := sourceFacetColumns(fetchTarget{src: datasources.SourceContext{Kind: "clickhouse", TimeColumn: "ts", Columns: cols}})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"level", "attrs"}, got, "a flag stored before the rule, on the time column or an array, is not used")
	assert.Equal(t, map[string]bool{"level": false, "attrs": true}, byKey)
}

func TestPickFacetColumns(t *testing.T) {
	allowed := []string{"level", "service"}
	got, msg := pickFacetColumns(allowed, nil)
	assert.Empty(t, msg)
	assert.Equal(t, allowed, got, "nothing asked: every facet")

	got, msg = pickFacetColumns(allowed, []string{"service", "service"})
	assert.Empty(t, msg)
	assert.Equal(t, []string{"service"}, got)

	_, msg = pickFacetColumns(allowed, []string{"body"})
	assert.Equal(t, `column "body" is not a facet of the source`, msg)
}

func TestValidateFacetLimit(t *testing.T) {
	assert.Empty(t, validateFacetLimit(0), "0 means the default")
	assert.Empty(t, validateFacetLimit(datasources.MaxFacetLimit))
	assert.NotEmpty(t, validateFacetLimit(-1))
	assert.NotEmpty(t, validateFacetLimit(datasources.MaxFacetLimit+1))
}

func TestValidateFacetKey(t *testing.T) {
	byKey := map[string]bool{"level": false, "attrs": true}
	key := "http.method"
	field := func(key *string, limit int, picked ...string) string {
		f, _ := validateFacetKey(key, limit, picked, byKey)
		return f
	}
	assert.Empty(t, field(nil, 1000, "level", "attrs"))
	assert.Empty(t, field(nil, datasources.MaxFacetLimit, "level"))
	assert.Empty(t, field(&key, datasources.MaxFacetLimit, "attrs"))
	assert.Equal(t, "facet_key", field(&key, 0, "level"), "not a Map")
	assert.Equal(t, "facet_key", field(&key, 0, "attrs", "level"))
	assert.Equal(t, "facet_limit", field(nil, 1001, "level", "attrs"))
	assert.Equal(t, "facet_limit", field(nil, 1001, "attrs"), "every key of a Map would have that many")
}
