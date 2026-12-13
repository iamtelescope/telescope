package grpcapi

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func toValue(v any) *telescopev1.Value {
	switch v.(type) {
	case *telescopev1.Value, *big.Int:
	default:
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				return nullValue()
			}
			return toValue(rv.Elem().Interface())
		}
	}
	switch x := v.(type) {
	case nil:
		return nullValue()
	case *telescopev1.Value:
		return x
	case string:
		return stringValue(x)
	case []byte:
		return &telescopev1.Value{Kind: &telescopev1.Value_BytesValue{BytesValue: x}}
	case bool:
		return &telescopev1.Value{Kind: &telescopev1.Value_BoolValue{BoolValue: x}}
	case int:
		return intValue(int64(x))
	case int8:
		return intValue(int64(x))
	case int16:
		return intValue(int64(x))
	case int32:
		return intValue(int64(x))
	case int64:
		return intValue(x)
	case uint:
		return uintValue(uint64(x))
	case uint8:
		return uintValue(uint64(x))
	case uint16:
		return uintValue(uint64(x))
	case uint32:
		return uintValue(uint64(x))
	case uint64:
		return uintValue(x)
	case float32:
		return doubleValue(float64(x))
	case float64:
		return doubleValue(x)
	case json.Number:
		return numberValue(x)
	case time.Time:
		return &telescopev1.Value{Kind: &telescopev1.Value_TimeValue{TimeValue: timestamppb.New(x)}}
	case *big.Int:
		if x == nil {
			return nullValue()
		}
		return bigIntValue(x)
	case []any:
		items := make([]*telescopev1.Value, len(x))
		for i, item := range x {
			items[i] = toValue(item)
		}
		return listValue(items)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		names := datasources.ValidKeys(keys)
		entries := make(map[string]*telescopev1.Value, len(x))
		for k, item := range x {
			entries[names[k]] = toValue(item)
		}
		return mapValue(entries)
	case fmt.Stringer:
		return stringValue(x.String())
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		items := make([]*telescopev1.Value, rv.Len())
		for i := range items {
			items[i] = toValue(rv.Index(i).Interface())
		}
		return listValue(items)
	case reflect.Map:
		keys, values := make([]string, 0, rv.Len()), map[string]any{}
		iter := rv.MapRange()
		for iter.Next() {
			k := fmt.Sprint(iter.Key().Interface())
			keys = append(keys, k)
			values[k] = iter.Value().Interface()
		}
		names := datasources.ValidKeys(keys)
		entries := make(map[string]*telescopev1.Value, len(values))
		for k, item := range values {
			entries[names[k]] = toValue(item)
		}
		return mapValue(entries)
	case reflect.String:
		return stringValue(rv.String())
	case reflect.Bool:
		return &telescopev1.Value{Kind: &telescopev1.Value_BoolValue{BoolValue: rv.Bool()}}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return intValue(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return uintValue(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return doubleValue(rv.Float())
	}
	return stringValue(fmt.Sprint(v))
}

func validUTF8(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}

func stringValue(s string) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_StringValue{StringValue: validUTF8(s)}}
}

func nullValue() *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_NullValue{NullValue: structpb.NullValue_NULL_VALUE}}
}

func intValue(n int64) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_IntValue{IntValue: n}}
}

func uintValue(n uint64) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_UintValue{UintValue: n}}
}

func doubleValue(f float64) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_DoubleValue{DoubleValue: f}}
}

func listValue(items []*telescopev1.Value) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_ListValue{ListValue: &telescopev1.ValueList{Values: items}}}
}

func mapValue(entries map[string]*telescopev1.Value) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_MapValue{MapValue: &telescopev1.ValueMap{Values: entries}}}
}

func numberValue(n json.Number) *telescopev1.Value {
	s := string(n)
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return intValue(i)
	}
	if u, err := strconv.ParseUint(s, 10, 64); err == nil {
		return uintValue(u)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if b, ok := new(big.Int).SetString(s, 10); ok {
			return bigIntValue(b)
		}
		return doubleValue(f)
	}
	return stringValue(s)
}

func bigIntValue(b *big.Int) *telescopev1.Value {
	if b.IsInt64() {
		return intValue(b.Int64())
	}
	if b.IsUint64() {
		return uintValue(b.Uint64())
	}
	return stringValue(b.String())
}
