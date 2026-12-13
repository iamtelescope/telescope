package query

import (
	"fmt"
	"testing"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type marshalsJSON struct{ raw string }

func (m marshalsJSON) MarshalJSON() ([]byte, error) { return []byte(m.raw), nil }

func keyByPath(t *testing.T, keys ColumnKeys, path ...string) ColumnKey {
	t.Helper()
	for _, k := range keys.Keys {
		if fmt.Sprint(k.Path) == fmt.Sprint(path) {
			return k
		}
	}
	t.Fatalf("no key %v in %v", path, keys.Keys)
	return ColumnKey{}
}

func TestCollectKeys_WalksEveryPathDownToAValue(t *testing.T) {
	keys := CollectKeys("body", []any{
		`{"http": {"status": 200, "path": "/a"}, "items": [{"id": 1}], "empty": {}, "gone": null}`,
		`{"http": {"status": "OK"}, "a.b": 1.5}`,
		"not json",
		`[1, 2]`,
		nil,
	})

	assert.Equal(t, 5, keys.SampledRows)
	assert.False(t, keys.Truncated)

	status := keyByPath(t, keys, "http", "status")
	assert.Equal(t, 2, status.Rows)
	assert.Equal(t, []ValueType{TypeString, TypeInt}, status.Types)
	assert.Equal(t, "body.http.status", status.FlyQLKey)

	items := keyByPath(t, keys, "items")
	assert.Equal(t, []ValueType{TypeList}, items.Types, "a path stops at a list")

	assert.Equal(t, []ValueType{TypeMap}, keyByPath(t, keys, "empty").Types)
	assert.Empty(t, keyByPath(t, keys, "gone").Types, "a null value has no type")

	dotted := keyByPath(t, keys, "a.b")
	assert.Equal(t, []ValueType{TypeDouble}, dotted.Types)
	assert.Equal(t, "body.'a.b'", dotted.FlyQLKey)

	assert.Equal(t, []string{"http", "status"}, keys.Keys[0].Path, "the key in the most rows comes first")
	assert.Len(t, keys.Keys, 6)
}

func TestCollectKeys_ReadsMapsAndValuesThatMarshalToJSON(t *testing.T) {
	keys := CollectKeys("attrs", []any{
		map[string]string{"service": "api"},
		&map[string]any{"user": map[string]any{"id": int64(7), "at": time.Unix(0, 0)}},
		marshalsJSON{raw: `{"trace": {"id": "x"}}`},
	})
	assert.Equal(t, []ValueType{TypeString}, keyByPath(t, keys, "service").Types)
	assert.Equal(t, []ValueType{TypeInt}, keyByPath(t, keys, "user", "id").Types)
	assert.Equal(t, []ValueType{TypeTime}, keyByPath(t, keys, "user", "at").Types)
	assert.Equal(t, []ValueType{TypeString}, keyByPath(t, keys, "trace", "id").Types)
}

func TestCollectKeys_CountsARowOnce(t *testing.T) {
	keys := CollectKeys("body", []any{`{"a": 1}`, `{"a": 2}`, `{"b": 3}`})
	assert.Equal(t, 2, keyByPath(t, keys, "a").Rows)
	assert.Equal(t, 1, keyByPath(t, keys, "b").Rows)
}

func TestCollectKeys_KeepsTheKeysInTheMostRows(t *testing.T) {
	values := make([]any, 0, MaxColumnKeys+2)
	common := map[string]any{"common": 1}
	for i := range MaxColumnKeys + 1 {
		values = append(values, map[string]any{fmt.Sprintf("k%04d", i): 1, "common": 1})
	}
	values = append(values, common)
	keys := CollectKeys("body", values)
	assert.True(t, keys.Truncated)
	assert.Len(t, keys.Keys, MaxColumnKeys)
	assert.Equal(t, []string{"common"}, keys.Keys[0].Path)
	assert.Equal(t, MaxColumnKeys+2, keys.Keys[0].Rows)
}

func TestCollectKeys_StopsTrackingAfterTheLimit(t *testing.T) {
	obj := map[string]any{}
	for i := range maxTrackedKeys + 5 {
		obj[fmt.Sprintf("k%d", i)] = 1
	}
	keys := CollectKeys("body", []any{obj})
	assert.True(t, keys.Truncated)
	assert.Len(t, keys.Keys, MaxColumnKeys)
}

func TestCollectKeys_StopsAtTheDepthLimit(t *testing.T) {
	var v any = "leaf"
	for range maxKeyDepth + 3 {
		v = map[string]any{"x": v}
	}
	keys := CollectKeys("body", []any{v})
	require.Len(t, keys.Keys, 1)
	assert.Len(t, keys.Keys[0].Path, maxKeyDepth)
	assert.Equal(t, []ValueType{TypeMap}, keys.Keys[0].Types)
}

func firstExpression(n *flyql.Node) *flyql.Expression {
	if n == nil {
		return nil
	}
	if n.Expression != nil {
		return n.Expression
	}
	if e := firstExpression(n.Left); e != nil {
		return e
	}
	return firstExpression(n.Right)
}

func TestFlyQLKey_ParsesBackToTheSamePath(t *testing.T) {
	for _, path := range [][]string{
		{"status"},
		{"http", "status_code"},
		{"app.kubernetes.io/name"},
		{"it's"},
		{`back\slash`},
		{"line\nbreak", "tab\there"},
		{"with space", "дата"},
		{"a-b", ""},
	} {
		key := FlyQLKey("body", path)
		parsed, err := flyql.Parse(key + ` = "x"`)
		require.NoError(t, err, key)
		expr := firstExpression(parsed.Root)
		require.NotNil(t, expr, key)
		assert.Equal(t, append([]string{"body"}, path...), expr.Key.Segments, key)
	}
}
