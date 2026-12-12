package audit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type sourceProjection struct {
	Name     string   `json:"name"`
	Timeout  int      `json:"timeout_ms"`
	Columns  []column `json:"columns" audit:"key=name"`
	Tags     []string `json:"tags"`
	Password Secret   `json:"password"`
	Hidden   string   `json:"-"`
}

func diffMap(t *testing.T, old, new any) map[string]any {
	t.Helper()
	raw, err := Diff(old, new)
	require.NoError(t, err)
	if raw == nil {
		return nil
	}
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func TestDiff_UpdateKeepsOnlyChangedFields(t *testing.T) {
	old := sourceProjection{Name: "nginx", Timeout: 60000, Columns: []column{{"level", "String"}, {"msg", "String"}}, Tags: []string{"a"}}
	new := old
	new.Timeout = 120000
	new.Columns = []column{{"level", "LowCardinality(String)"}, {"msg", "String"}, {"host", "String"}}

	got := diffMap(t, old, new)
	assert.Equal(t, map[string]any{"old": 60000.0, "new": 120000.0}, got["timeout_ms"])
	assert.Equal(t, map[string]any{"old": "String", "new": "LowCardinality(String)"}, got["columns"].(map[string]any)["level"].(map[string]any)["type"])
	assert.Equal(t, map[string]any{"new": map[string]any{"name": "host", "type": "String"}}, got["columns"].(map[string]any)["host"])
	assert.NotContains(t, got["columns"], "msg", "an unchanged list element is left out")
	assert.NotContains(t, got, "name")
	assert.NotContains(t, got, "Hidden")
}

func TestDiff_UnkeyedListIsWholeOldAndNew(t *testing.T) {
	old := sourceProjection{Tags: []string{"a", "b"}}
	new := sourceProjection{Tags: []string{"a", "c"}}
	got := diffMap(t, old, new)
	assert.Equal(t, map[string]any{"old": []any{"a", "b"}, "new": []any{"a", "c"}}, got["tags"])
}

func TestDiff_NothingChangedIsNil(t *testing.T) {
	v := sourceProjection{Name: "nginx", Password: SecretOf("fp1")}
	raw, err := Diff(v, v)
	require.NoError(t, err)
	assert.Nil(t, raw)
}

func TestDiff_SecretsNeverShowTheirValue(t *testing.T) {
	old := sourceProjection{Password: SecretOf("fingerprint-one")}
	new := sourceProjection{Password: SecretOf("fingerprint-two")}
	raw, err := Diff(old, new)
	require.NoError(t, err)
	assert.JSONEq(t, `{"password": {"changed": true}}`, string(raw))
	assert.NotContains(t, string(raw), "fingerprint")

	created, err := Diff(nil, old)
	require.NoError(t, err)
	assert.Contains(t, string(created), `"password":{"new":{"set":true}}`)
	assert.NotContains(t, string(created), "fingerprint")
}

func TestDiff_CreateIsAllNewAndDeleteIsAllOld(t *testing.T) {
	v := sourceProjection{Name: "nginx", Timeout: 60000}
	created := diffMap(t, nil, v)
	assert.Equal(t, map[string]any{"new": "nginx"}, created["name"])
	assert.Equal(t, map[string]any{"new": 60000.0}, created["timeout_ms"])

	deleted := diffMap(t, &v, nil)
	assert.Equal(t, map[string]any{"old": "nginx"}, deleted["name"])
}

func TestDiff_LongValuesAreTruncatedWithAFingerprint(t *testing.T) {
	old := sourceProjection{Name: "a"}
	new := sourceProjection{Name: strings.Repeat("x", MaxValueBytes+10)}
	got := diffMap(t, old, new)
	name := got["name"].(map[string]any)
	assert.Equal(t, "a", name["old"])
	cut := name["new"].(map[string]any)
	assert.Equal(t, true, cut["truncated"])
	assert.Len(t, cut["sha256"], 64)
}

func TestDiff_WholeRecordStaysUnderTheCap(t *testing.T) {
	old := map[string]string{}
	new := map[string]string{}
	for i := range 40 {
		key := strings.Repeat("k", 3) + string(rune('a'+i%26)) + string(rune('a'+i/26))
		old[key] = "v"
		new[key] = strings.Repeat("y", MaxValueBytes-100)
	}
	raw, err := Diff(old, new)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), MaxChangesBytes)
	assert.Contains(t, string(raw), `"truncated":true`)
}
