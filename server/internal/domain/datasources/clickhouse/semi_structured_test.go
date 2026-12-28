package clickhouse

import (
	"encoding/json"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
)

func jsonOf(values map[string]any) chcol.JSON {
	o := chcol.NewJSON()
	for path, v := range values {
		o.SetValueAtPath(path, v)
	}
	return *o
}

func TestPlainValue(t *testing.T) {
	n := int64(7)
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	object := jsonOf(map[string]any{"a.b": chcol.NewVariant("x")})
	cases := []struct {
		name string
		in   any
		want any
	}{
		{"nested paths", jsonOf(map[string]any{
			"http.status": chcol.NewVariant(int64(500)),
			"http.method": chcol.NewVariant("GET"),
			"at":          chcol.NewVariant(at),
		}), map[string]any{"http": map[string]any{"status": int64(500), "method": "GET"}, "at": at}},
		{"pointer to an object", &object, map[string]any{"a": map[string]any{"b": "x"}}},
		{"nil pointer to an object", (*chcol.JSON)(nil), nil},
		{"empty object", jsonOf(nil), map[string]any{}},
		{"a path of another row is left out", jsonOf(map[string]any{
			"http": chcol.NewVariant("flat"), "http.status": chcol.NewVariant(nil),
		}), map[string]any{"http": "flat"}},
		{"a typed path keeps its null", jsonOf(map[string]any{"m": (*string)(nil)}), map[string]any{"m": nil}},
		{"a value and a path under it", jsonOf(map[string]any{
			"a": int64(1), "a.b": chcol.NewVariant(int64(2)),
		}), map[string]any{"a": int64(1), "a.b": int64(2)}},
		{"array of nullable", chcol.NewVariant([]*int64{&n, nil}), []any{int64(7), nil}},
		{"array of objects", []chcol.JSON{object}, []any{map[string]any{"a": map[string]any{"b": "x"}}}},
		{"array of mixed values", []chcol.Variant{chcol.NewVariant(int64(1)), chcol.NewVariant("a"), chcol.NewVariant(nil)}, []any{int64(1), "a", nil}},
		{"tuple with an object", map[string]any{"x": object, "n": int32(3)}, map[string]any{"x": map[string]any{"a": map[string]any{"b": "x"}}, "n": int32(3)}},
		{"big integer", chcol.NewVariant(big.NewInt(5)), big.NewInt(5)},
		{"null", chcol.NewVariant(nil), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := plainValue(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("plainValue(%v) = %#v, want %#v", tc.in, got, tc.want)
			}
			if _, err := json.Marshal(got); err != nil {
				t.Errorf("the value does not go to JSON: %v", err)
			}
		})
	}
}

func TestSemiStructured(t *testing.T) {
	for chType, want := range map[string]bool{
		"JSON": true, "Array(JSON(a Int64))": true, "Tuple(x JSON, n Int32)": true,
		"Variant(Int64, String)": true, "Dynamic": true,
		"Map(String, String)": false, "String": false, "Array(String)": false,
	} {
		if got := semiStructured(chType); got != want {
			t.Errorf("semiStructured(%q) = %v, want %v", chType, got, want)
		}
	}
}
