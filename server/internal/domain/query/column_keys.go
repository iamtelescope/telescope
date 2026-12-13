package query

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

const (
	MaxColumnKeys  = 1000
	maxTrackedKeys = 10 * MaxColumnKeys
	maxKeyDepth    = 32
)

type ColumnKeysRequest struct {
	Source         string
	Column         string
	Query          string
	ContextColumns map[string]string
	Start          string
	End            string
	SampleSize     int
}

type ColumnKey struct {
	Path     []string
	FlyQLKey string
	Types    []ValueType
	Rows     int
}

type ColumnKeys struct {
	Keys         []ColumnKey
	SampledRows  int
	Truncated    bool
	FromMetadata bool
	Warnings     []Warning
}

func (svc *service) ReadColumnKeys(ctx context.Context, u model.Principal, req ColumnKeysRequest) (ColumnKeys, map[string]string, error) {
	window, inputErrs := svc.firstWindow(spec{start: req.Start, end: req.End})
	size := req.SampleSize
	if size == 0 {
		size = sourcesdomain.DefaultKeySample
	}
	sample, fe, err := svc.sources.SampleColumn(ctx, u, req.Source, sourcesdomain.ColumnSampleRequest{
		Column: req.Column,
		Input: datasources.ReadInput{
			Query:          req.Query,
			Range:          window,
			Limit:          size,
			ContextColumns: contextColumns(req.ContextColumns),
		},
		InputErrs: inputErrs,
	})
	if err != nil || fe != nil {
		return ColumnKeys{}, fe, err
	}
	if sample.FromMetadata {
		out := ColumnKeys{Keys: make([]ColumnKey, 0, len(sample.MetadataKeys)), Truncated: sample.MetadataTruncated, FromMetadata: true}
		for _, k := range sample.MetadataKeys {
			path := []string{k}
			out.Keys = append(out.Keys, ColumnKey{Path: path, FlyQLKey: FlyQLKey(req.Column, path), Types: []ValueType{TypeString}})
		}
		return out, nil, nil
	}
	out := CollectKeys(req.Column, sample.Values)
	if msg := sample.Failures.Message(); msg != "" {
		out.Warnings = []Warning{{Code: WarningStreamsFailed, Message: msg}}
	}
	return out, nil, nil
}

type keyStat struct {
	path    []string
	types   map[ValueType]bool
	rows    int
	lastRow int
}

type keyCollector struct {
	stats    map[string]*keyStat
	row      int
	overflow bool
}

func CollectKeys(column string, values []any) ColumnKeys {
	c := &keyCollector{stats: map[string]*keyStat{}}
	for _, v := range values {
		c.row++
		v = normalize(v)
		if s, ok := v.(string); ok {
			v = datasources.ParseJSONExact(s)
		}
		if obj, ok := asObject(v); ok {
			c.walk(obj, nil, 1)
		}
	}
	keys := make([]ColumnKey, 0, len(c.stats))
	for _, s := range c.stats {
		types := make([]ValueType, 0, len(s.types))
		for t := range s.types {
			types = append(types, t)
		}
		slices.Sort(types)
		keys = append(keys, ColumnKey{Path: s.path, FlyQLKey: FlyQLKey(column, s.path), Types: types, Rows: s.rows})
	}
	slices.SortFunc(keys, func(a, b ColumnKey) int {
		if a.Rows != b.Rows {
			return b.Rows - a.Rows
		}
		return slices.Compare(a.Path, b.Path)
	})
	out := ColumnKeys{SampledRows: len(values), Truncated: c.overflow}
	if len(keys) > MaxColumnKeys {
		keys = keys[:MaxColumnKeys]
		out.Truncated = true
	}
	out.Keys = keys
	return out
}

func (c *keyCollector) walk(obj map[string]any, prefix []string, depth int) {
	for k, v := range obj {
		path := append(slices.Clip(prefix), k)
		v = normalize(v)
		if child, ok := asObject(v); ok && len(child) > 0 && depth < maxKeyDepth {
			c.walk(child, path, depth+1)
			continue
		}
		c.record(path, v)
	}
}

func (c *keyCollector) record(path []string, v any) {
	id := strings.Join(path, "\x00")
	s, ok := c.stats[id]
	if !ok {
		if len(c.stats) >= maxTrackedKeys {
			c.overflow = true
			return
		}
		s = &keyStat{path: path, types: map[ValueType]bool{}}
		c.stats[id] = s
	}
	if s.lastRow != c.row {
		s.rows++
		s.lastRow = c.row
	}
	if t := typeOfValue(v); t != TypeUnspecified {
		s.types[t] = true
	}
}

func normalize(v any) any {
	for {
		rv := reflect.ValueOf(v)
		if rv.Kind() != reflect.Pointer {
			break
		}
		if rv.IsNil() {
			return nil
		}
		v = rv.Elem().Interface()
	}
	switch v.(type) {
	case nil, string, bool, json.Number, time.Time, []byte, map[string]any, []any:
		return v
	}
	if m, ok := v.(json.Marshaler); ok {
		raw, err := m.MarshalJSON()
		if err != nil {
			return v
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		var parsed any
		if dec.Decode(&parsed) == nil {
			return parsed
		}
	}
	return v
}

func asObject(v any) (map[string]any, bool) {
	if m, ok := v.(map[string]any); ok {
		return m, true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	out := make(map[string]any, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		out[iter.Key().String()] = iter.Value().Interface()
	}
	return out, true
}

func typeOfValue(v any) ValueType {
	switch x := v.(type) {
	case nil:
		return TypeUnspecified
	case string:
		return TypeString
	case bool:
		return TypeBool
	case int, int8, int16, int32, int64:
		return TypeInt
	case uint, uint8, uint16, uint32, uint64:
		return TypeUint
	case float32, float64:
		return TypeDouble
	case json.Number:
		if strings.ContainsAny(x.String(), ".eE") {
			return TypeDouble
		}
		return TypeInt
	case time.Time:
		return TypeTime
	case []byte:
		return TypeBytes
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Slice, reflect.Array:
		return TypeList
	case reflect.Map:
		return TypeMap
	}
	return TypeUnspecified
}

func FlyQLKey(column string, path []string) string {
	return flyql.FormatKey(append([]string{column}, path...))
}
