package datasources

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	flycols "github.com/iamtelescope/flyql/golang/v2/columns"

	"github.com/iamtelescope/telescope/internal/domain/datasources/transformers"
)

type ProjectedColumn struct {
	Name       string
	Source     Column
	Segmented  bool
	OutputType string
}

type ProjectedRow struct {
	Time   time.Time
	Values []any
}

type Projection struct {
	Columns []ProjectedColumn
	Rows    []ProjectedRow
}

type projector struct {
	column      flycols.ParsedColumn
	sourceIndex int
	path        []string
}

func Project(r ReadResult, columns string) (Projection, error) {
	parsed, err := flycols.Parse(columns, flycols.Capabilities{Transformers: true, Renderers: true})
	if err != nil {
		return Projection{}, err
	}
	projectors := make([]projector, len(parsed))
	out := Projection{Columns: make([]ProjectedColumn, len(parsed)), Rows: make([]ProjectedRow, len(r.Rows))}
	for i, fc := range parsed {
		idx, path := resolveColumn(r, fc)
		if idx < 0 {
			return Projection{}, fmt.Errorf("source has no %q column", fc.Name)
		}
		projectors[i] = projector{column: fc, sourceIndex: idx, path: path}
		name := fc.Name
		if fc.Alias != nil && *fc.Alias != "" {
			name = *fc.Alias
		}
		col := ProjectedColumn{Name: name, Source: r.Columns[idx], Segmented: len(path) > 0}
		if n := len(fc.Transformers); n > 0 {
			if t := transformers.Get(fc.Transformers[n-1].Name); t != nil {
				col.OutputType = string(t.OutputType())
			} else {
				col.OutputType = "unknown"
			}
		}
		out.Columns[i] = col
	}
	for i, row := range r.Rows {
		values := make([]any, len(projectors))
		for j, p := range projectors {
			var v any
			if p.sourceIndex < len(row.Values) {
				v = row.Values[p.sourceIndex]
			}
			if r.Columns[p.sourceIndex].JSONString {
				v = ParseJSONExact(v)
			}
			if len(p.path) > 0 {
				v = walkPath(v, p.path)
			}
			values[j] = transformers.ApplyChain(p.column.Transformers, v)
		}
		out.Rows[i] = ProjectedRow{Time: row.Time, Values: values}
	}
	return out, nil
}

func resolveColumn(r ReadResult, fc flycols.ParsedColumn) (int, []string) {
	segments := fc.Segments
	if len(segments) == 0 {
		segments = []string{fc.Name}
	}
	if idx := r.ColumnIndex(segments[0]); idx >= 0 {
		return idx, segments[1:]
	}
	if idx := r.ColumnIndex(strings.Join(segments, ".")); idx >= 0 {
		return idx, nil
	}
	return -1, nil
}

func walkPath(v any, path []string) any {
	cur := v
	for _, seg := range path {
		if cur == nil {
			return nil
		}
		rv := reflect.ValueOf(cur)
		switch rv.Kind() {
		case reflect.Map:
			if rv.Type().Key().Kind() != reflect.String {
				return nil
			}
			next := rv.MapIndex(reflect.ValueOf(seg).Convert(rv.Type().Key()))
			if !next.IsValid() {
				return nil
			}
			cur = next.Interface()
		case reflect.Slice, reflect.Array:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= rv.Len() {
				return nil
			}
			cur = rv.Index(idx).Interface()
		default:
			return nil
		}
	}
	return cur
}
