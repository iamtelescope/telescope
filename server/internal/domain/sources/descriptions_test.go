package sources

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/iamtelescope/telescope/internal/domain/datasources/docker"
	_ "github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
	"github.com/iamtelescope/telescope/internal/store"
)

func describedAs(cols []Column) map[string]string {
	out := map[string]string{}
	for _, c := range cols {
		out[c.Name] = c.Description
	}
	return out
}

func TestColumnDescriptions_KubernetesTakesItsOwnAndKeepsTheDefaults(t *testing.T) {
	in, errs := fitFixedSchema((Input{Kind: "kubernetes", ColumnDescriptions: map[string]string{"pod": " The checkout pod "}}))
	require.Empty(t, errs)
	got := describedAs(in.Columns)
	assert.Equal(t, "The checkout pod", got["pod"])
	assert.Equal(t, "Namespace of the pod", got["namespace"])
	for name, text := range got {
		assert.NotEmpty(t, text, "%s has a description", name)
	}
}

func TestColumnDescriptions_Refused(t *testing.T) {
	_, errs := fitFixedSchema((Input{Kind: "docker", ColumnDescriptions: map[string]string{"pod": "x"}}))
	assert.Equal(t, `a docker source has no column "pod"`, errs["column_descriptions"])

	_, errs = fitFixedSchema(Input{Kind: "clickhouse", ColumnDescriptions: map[string]string{"body": "x"}})
	assert.Contains(t, errs["column_descriptions"], "only Docker and Kubernetes sources")
}

func TestColumnDescriptions_ASourceSavedBeforeThemReadsTheDefaults(t *testing.T) {
	src, err := sourceFromStore(store.Source{
		Kind:    "docker",
		Columns: []byte(`{"body":{"type":"json"},"stream":{"type":"string","description":"Mine"}}`),
	}, nil)
	require.NoError(t, err)
	got := describedAs(src.Columns)
	assert.Equal(t, "The log line", got["body"])
	assert.Equal(t, "Mine", got["stream"])
}

func TestFixedColumns_AlwaysTheWholeSet(t *testing.T) {
	in, errs := fitFixedSchema(Input{Kind: "docker", Columns: []Column{
		{Name: "body", Type: "String", DisplayName: "Message", Suggest: false},
	}})
	require.Empty(t, errs)
	names := []string{}
	for _, c := range in.Columns {
		names = append(names, c.Name)
		if c.Name == "body" {
			assert.Equal(t, "json", c.Type, "the type is the kind's own")
			assert.Equal(t, "Message", c.DisplayName, "the settings sent are kept")
		}
	}
	assert.Equal(t, []string{"time", "severity", "container_id", "container_name", "container_short_id", "body", "status", "stream", "labels"}, names,
		"a column left out is added back")

	_, errs = fitFixedSchema(Input{Kind: "kubernetes", Columns: []Column{{Name: "ts", Type: "DateTime"}, {Name: "pod", Type: "string"}}})
	assert.Equal(t, `a kubernetes source has no column "ts": its columns are fixed`, errs["columns"])
}

func TestFixedColumns_AStoredSourceIsAligned(t *testing.T) {
	src, err := sourceFromStore(store.Source{
		Kind:    "docker",
		Columns: []byte(`{"ts":{"type":"DateTime64(3)"},"body":{"type":"String","display_name":"Message"}}`),
	}, nil)
	require.NoError(t, err)
	byName := map[string]Column{}
	for _, c := range src.Columns {
		byName[c.Name] = c
	}
	assert.NotContains(t, byName, "ts", "a column the kind has not is dropped")
	assert.Equal(t, "json", byName["body"].Type)
	assert.Equal(t, "Message", byName["body"].DisplayName)
	assert.Contains(t, byName, "container_name", "a missing one is added")
}
