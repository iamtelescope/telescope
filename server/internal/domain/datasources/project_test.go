package datasources

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func projectionFixture() ReadResult {
	return ReadResult{
		Columns: []Column{
			{Name: "body", Type: "String", JSONString: true},
			{Name: "labels", Type: "Map(String, String)"},
			{Name: "http.status", Type: "UInt16"},
			{Name: "tags", Type: "Array(String)"},
			{Name: "message", Type: "String"},
		},
		Rows: []Row{{
			Time: time.Date(2026, 11, 24, 10, 0, 0, 1, time.UTC),
			Values: []any{
				`{"user": {"id": 12345678901234567890, "name": "Ann"}, "items": [{"sku": "a"}, {"sku": "b"}]}`,
				map[string]string{"app.kubernetes.io/name": "api", "team": "core"},
				uint16(503),
				[]string{"x", "y"},
				"first line\nsecond line",
			},
		}},
	}
}

func TestProject(t *testing.T) {
	cases := []struct {
		name    string
		columns string
		want    []any
		names   []string
	}{
		{"plain column", "message", []any{"first line\nsecond line"}, []string{"message"}},
		{"transformer and alias", "message|firstline|upper as head", []any{"FIRST LINE"}, []string{"head"}},
		{"segment into jsonstring", "body.user.name", []any{"Ann"}, []string{"body.user.name"}},
		{"big number kept exact", "body.user.id", []any{json.Number("12345678901234567890")}, []string{"body.user.id"}},
		{"array index", "body.items.1.sku", []any{"b"}, []string{"body.items.1.sku"}},
		{"quoted key with dots in a map", `labels."app.kubernetes.io/name"`, []any{"api"}, []string{`labels."app.kubernetes.io/name"`}},
		{"dotted real column name", "http.status", []any{uint16(503)}, []string{"http.status"}},
		{"missing key is null", "body.user.missing", []any{nil}, []string{"body.user.missing"}},
		{"typed array index", "tags.0|upper", []any{"X"}, []string{"tags.0"}},
		{"several columns", "message|chars(5), labels.team", []any{"first", "core"}, []string{"message", "labels.team"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := Project(projectionFixture(), c.columns)
			require.NoError(t, err)
			require.Len(t, p.Rows, 1)
			assert.Equal(t, c.want, p.Rows[0].Values)
			names := make([]string, len(p.Columns))
			for i, col := range p.Columns {
				names[i] = col.Name
			}
			assert.Equal(t, c.names, names)
			assert.Equal(t, time.Date(2026, 11, 24, 10, 0, 0, 1, time.UTC), p.Rows[0].Time)
		})
	}
}

func TestProjectSourceColumn(t *testing.T) {
	p, err := Project(projectionFixture(), "body.user.name as who")
	require.NoError(t, err)
	assert.Equal(t, Column{Name: "body", Type: "String", JSONString: true}, p.Columns[0].Source)
}

func TestProjectUnknownColumn(t *testing.T) {
	_, err := Project(projectionFixture(), "nope")
	assert.ErrorContains(t, err, `source has no "nope" column`)
}

func TestProjectSyntaxError(t *testing.T) {
	_, err := Project(projectionFixture(), "message|")
	assert.Error(t, err)
}

func TestProjectColumnShape(t *testing.T) {
	p, err := Project(projectionFixture(), "message, message|split, body.user.name, message|nope")
	require.NoError(t, err)
	require.Len(t, p.Columns, 4)
	assert.Equal(t, ProjectedColumn{Name: "message", Source: Column{Name: "message", Type: "String"}}, p.Columns[0])
	assert.Equal(t, "array", p.Columns[1].OutputType)
	assert.True(t, p.Columns[2].Segmented)
	assert.Equal(t, "", p.Columns[2].OutputType)
	assert.Equal(t, "unknown", p.Columns[3].OutputType)
}
