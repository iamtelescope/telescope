package clickhouse

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
)

func semiStructured(chType string) bool {
	return strings.Contains(chType, "JSON") || strings.Contains(chType, "Variant") || strings.Contains(chType, "Dynamic")
}

func plainValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case chcol.JSON:
		return nestPaths(x.ValuesByPath())
	case *chcol.JSON:
		if x == nil {
			return nil
		}
		return nestPaths(x.ValuesByPath())
	case chcol.Variant:
		return plainValue(x.Any())
	case []byte, *big.Int:
		return v
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		return plainValue(rv.Elem().Interface())
	}
	switch v.(type) {
	case fmt.Stringer, json.Marshaler:
		return v
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = plainValue(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[fmt.Sprint(iter.Key().Interface())] = plainValue(iter.Value().Interface())
		}
		return out
	}
	return v
}

func nestPaths(values map[string]any) map[string]any {
	paths := make([]string, 0, len(values))
	for path, v := range values {
		if wrapped, ok := v.(chcol.Variant); ok && wrapped.Nil() {
			continue
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	out := make(map[string]any, len(paths))
	for _, path := range paths {
		parent, key := out, path
		for {
			head, rest, nested := strings.Cut(key, ".")
			if !nested {
				break
			}
			if _, taken := parent[head]; !taken {
				parent[head] = map[string]any{}
			}
			child, ok := parent[head].(map[string]any)
			if !ok {
				break
			}
			parent, key = child, rest
		}
		parent[key] = plainValue(values[path])
	}
	return out
}
