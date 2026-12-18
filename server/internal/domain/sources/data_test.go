package sources

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
)

func TestData_RoundTripsThroughStorage(t *testing.T) {
	cases := map[string]Data{
		"clickhouse": &ClickhouseData{Database: "logs", Table: "events", Settings: "max_threads=4"},
		"starrocks":  &StarrocksData{Catalog: "default_catalog", Database: "logs", Table: "events"},
		"docker":     &DockerData{},
		"kubernetes": &KubernetesData{
			NamespaceLabelSelector: "team=a", NamespaceFieldSelector: "status.phase=Active",
			PodLabelSelector: "app=web", PodFieldSelector: "spec.nodeName=n1",
			Namespace: "prod", MaxStreams: 25,
		},
	}
	for kind, d := range cases {
		t.Run(kind, func(t *testing.T) {
			encoded, err := encodeData(kind, d)
			require.NoError(t, err)
			back, err := decodeStoredData(kind, encoded)
			require.NoError(t, err)
			assert.Equal(t, d, back)
		})
	}
}

func TestData_KubernetesKeepsThePodSelectors(t *testing.T) {
	encoded, err := encodeData("kubernetes", &KubernetesData{PodLabelSelector: "app=web", PodFieldSelector: "spec.nodeName=n1"})
	require.NoError(t, err)
	var stored map[string]any
	require.NoError(t, json.Unmarshal(encoded, &stored))
	assert.Equal(t, "app=web", stored["pod_label_selector"],
		"the query path reads the pod selectors, so storing must not drop them")
	assert.Equal(t, "spec.nodeName=n1", stored["pod_field_selector"])
}

func TestData_DockerWithoutDataStoresAnEmptyObject(t *testing.T) {
	encoded, err := encodeData("docker", nil)
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(encoded))
}

func TestColumns_RoundTripInNameOrder(t *testing.T) {
	cols := []Column{
		{Name: "ts", Type: "DateTime64(3)", Values: []string{}},
		{Name: "level", Type: "String", Autocomplete: true, Suggest: true, Values: []string{"INFO", "WARN"}},
		{Name: "body", DisplayName: "Message", Type: "String", JSONString: true, GroupBy: true, Values: []string{}, Description: "The log line"},
	}
	encoded, err := encodeColumns(cols)
	require.NoError(t, err)
	back, err := decodeStoredColumns(encoded)
	require.NoError(t, err)
	require.Len(t, back, 3)
	assert.Equal(t, []string{"body", "level", "ts"}, []string{back[0].Name, back[1].Name, back[2].Name},
		"an object has no order, so the list comes back sorted by name")
	assert.Equal(t, cols[1], back[1])
	assert.Equal(t, cols[2], back[0])
}

func TestColumns_ReadRowsWrittenBeforeTheTypes(t *testing.T) {
	raw := `{"level":{"display_name":"","type":"String","values":"INFO, WARN,,ERROR","autocomplete":true,` +
		`"suggest":false,"jsonstring":false,"group_by":false},` +
		`"ts":{"display_name":"","type":"DateTime","values":"","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false}}`
	cols, err := decodeStoredColumns(json.RawMessage(raw))
	require.NoError(t, err)
	require.Len(t, cols, 2)
	assert.Equal(t, []string{"INFO", "WARN", "ERROR"}, cols[0].Values,
		"values stored as the comma-separated text the wizard used to send still read as a list")
	assert.Equal(t, []string{}, cols[1].Values)
}

func TestColumns_StoreValuesAsAList(t *testing.T) {
	encoded, err := encodeColumns([]Column{{Name: "level", Type: "String", Values: []string{"INFO", "WARN"}}, {Name: "ts", Type: "DateTime"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"level":{"display_name":"","type":"String","values":["INFO","WARN"],"autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false},
		"ts":{"display_name":"","type":"DateTime","autocomplete":false,"suggest":false,"jsonstring":false,"group_by":false}
	}`, string(encoded), "the query path reads both a list and a string; empty values are left out")
}

func TestSeverityRules_RoundTrip(t *testing.T) {
	rules := &SeverityRules{
		Extract: []SeverityExtractRule{{Type: "json", Path: []string{"level"}}, {Type: "regex", Pattern: `lvl=(\w+)`, Group: 1, CaseInsensitive: true}},
		Remap:   []SeverityRemapRule{{Pattern: "warning", Value: "WARN", CaseInsensitive: true}},
	}
	encoded, err := encodeSeverityRules(rules)
	require.NoError(t, err)
	back, err := decodeStoredSeverityRules(encoded)
	require.NoError(t, err)
	assert.Equal(t, rules, back)

	encoded, err = encodeSeverityRules(nil)
	require.NoError(t, err)
	assert.Nil(t, encoded, "no rules is stored as SQL NULL")
}

func TestSourceFromStore_ReadsEveryTypedField(t *testing.T) {
	src, err := sourceFromStore(store.Source{
		Kind:                 "kubernetes",
		Columns:              json.RawMessage(`{"body":{"type":"String"}}`),
		SeverityRules:        json.RawMessage(`{"extract":[{"type":"json","path":["level"]}]}`),
		DefaultChosenColumns: json.RawMessage(`["pod","body"]`),
		Data:                 json.RawMessage(`{"namespace":"prod","max_streams":5}`),
	}, nil)
	require.NoError(t, err)
	require.Len(t, src.Columns, 11, "a kubernetes source reads every column of its kind")
	for _, c := range src.Columns {
		if c.Name == "body" {
			assert.Equal(t, Column{Name: "body", DisplayName: "Body", Type: "json", Values: []string{}, Description: "The log line"}, c)
		}
	}
	assert.Equal(t, []SeverityRemapRule{}, src.SeverityRules.Remap)
	assert.Equal(t, []string{"pod", "body"}, src.DefaultChosenColumns)
	assert.Equal(t, &KubernetesData{Namespace: "prod", MaxStreams: 5}, src.Data)
	assert.Equal(t, []string{}, src.Permissions)
}
