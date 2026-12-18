package datasources

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"
	"unicode/utf8"
)

const (
	DefaultPageSize = 100
	MaxPageSize     = 10000
	MaxPageBytes    = 3_500_000
	MaxColumnsBytes = 16 * 1024
)

const truncatedMessage = "More rows share one timestamp than fit in a page; the rest of that timestamp was skipped."

type WarningCode string

const (
	WarningStreamsFailed      WarningCode = "STREAMS_FAILED"
	WarningTimeGroupTruncated WarningCode = "TIME_GROUP_TRUNCATED"
)

type Warning struct {
	Code    WarningCode
	Message string
}

type Position struct {
	Before time.Time
}

type Page struct {
	Columns   []ProjectedColumn
	Rows      []ProjectedRow
	Next      *Position
	Warnings  []Warning
	StoppedAt time.Time
}

type WholeWindowReader interface {
	ReadsWholeWindow() bool
}

func readsWholeWindow(ds DataSource) bool {
	w, ok := ds.(WholeWindowReader)
	return ok && w.ReadsWholeWindow()
}

func ReadPage(ctx context.Context, ds DataSource, src SourceContext, connData json.RawMessage, in ReadInput, size int) (Page, FieldErrors, error) {
	if len(in.Columns) > MaxColumnsBytes {
		return Page{}, FieldErrors{"columns": fmt.Sprintf("must be at most %d bytes", MaxColumnsBytes)}, nil
	}
	whole := readsWholeWindow(ds)
	first := in
	first.Limit = size
	first.MaxBytes = MaxPageReadBytes
	if whole {
		first.Limit = size + MaxPageSize
	}
	res, fieldErrs, err := ds.FetchData(ctx, src, connData, first)
	if err != nil || fieldErrs != nil {
		return Page{}, fieldErrs, err
	}

	var warnings []Warning
	failures := res.Failures
	rows := res.Rows
	var next *Position
	truncated := false

	full := len(rows) > size || (!whole && len(rows) == size) || (res.Cut && len(rows) > 0)
	if !res.StoppedAt.IsZero() {
		next = &Position{Before: res.StoppedAt}
	} else if full {
		last := min(size, len(rows))
		t := rows[last-1].Time
		k := last - 1
		for k > 0 && rows[k-1].Time.Equal(t) {
			k--
		}
		var group []Row
		room := MaxPageSize - k
		if whole {
			end := k
			for end < len(rows) && rows[end].Time.Equal(t) {
				end++
			}
			group = rows[k:end]
		} else {
			groupIn := in
			groupIn.Range = TimeRange{From: t, To: t.Add(time.Nanosecond)}
			groupIn.Limit = room + 1
			groupIn.MaxBytes = MaxPageReadBytes
			g, fe, err := ds.FetchData(ctx, src, connData, groupIn)
			if err != nil || fe != nil {
				return Page{}, fe, err
			}
			group = g.Rows
			truncated = truncated || g.Cut
			failures = mergeFailures(failures, g.Failures)
		}
		if len(group) > room {
			group = group[:room]
			truncated = true
		}
		rows = append(append([]Row{}, rows[:k]...), group...)
		next = &Position{Before: t}
	}

	res.Rows = rows
	proj, err := Project(res, in.Columns)
	if err != nil {
		return Page{}, FieldErrors{"columns": err.Error()}, nil
	}

	budget := MaxPageBytes - ColumnsSize(proj.Columns) - 8 - ValidUTF8Len(failures.Message()) - 8 - len(truncatedMessage)
	if budget <= 0 {
		return Page{}, FieldErrors{"columns": "the columns take the whole page; choose fewer or shorter ones"}, nil
	}
	kept, cutNext, cutTruncated := cutByBytes(proj.Rows, budget)
	if cutNext != nil {
		next = cutNext
	}
	proj.Rows = kept
	truncated = truncated || cutTruncated
	if next != nil && !next.Before.After(in.Range.From) {
		next = nil
	}

	if failures.Failed > 0 {
		warnings = append(warnings, Warning{Code: WarningStreamsFailed, Message: failures.Message()})
	}
	if truncated {
		warnings = append(warnings, Warning{
			Code:    WarningTimeGroupTruncated,
			Message: truncatedMessage,
		})
	}
	return Page{Columns: proj.Columns, Rows: proj.Rows, Next: next, Warnings: warnings, StoppedAt: res.StoppedAt}, nil, nil
}

func mergeFailures(a, b StreamFailures) StreamFailures {
	out := StreamFailures{Attempted: a.Attempted + b.Attempted, Failed: a.Failed + b.Failed, FirstError: a.FirstError}
	if out.FirstError == "" {
		out.FirstError = b.FirstError
	}
	return out
}

func cutByBytes(rows []ProjectedRow, limit int) ([]ProjectedRow, *Position, bool) {
	total := 0
	for i := 0; i < len(rows); {
		end := i + 1
		for end < len(rows) && rows[end].Time.Equal(rows[i].Time) {
			end++
		}
		groupSize := 0
		for _, r := range rows[i:end] {
			groupSize += RowSize(r)
		}
		if total+groupSize <= limit {
			total += groupSize
			i = end
			continue
		}
		if i > 0 {
			return rows[:i], &Position{Before: rows[i-1].Time}, false
		}
		n := 0
		for n < end && total+RowSize(rows[n]) <= limit {
			total += RowSize(rows[n])
			n++
		}
		return rows[:n], &Position{Before: rows[0].Time}, true
	}
	return rows, nil, false
}

func ColumnsSize(cols []ProjectedColumn) int {
	size := 0
	for _, c := range cols {
		size += 12 + ValidUTF8Len(c.Name) + ValidUTF8Len(c.Source.Type)
	}
	return size
}

func RowSize(r ProjectedRow) int {
	size := 16
	for _, v := range r.Values {
		size += 4 + ValueSize(v)
	}
	return size
}

func ValueSize(v any) int {
	switch x := v.(type) {
	case nil:
		return 2
	case string:
		return ValidUTF8Len(x) + 4
	case []byte:
		return len(x) + 4
	case json.Number:
		return len(x) + 4
	case bool:
		return 2
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return 10
	case time.Time:
		return 14
	case []any:
		size := 4
		for _, item := range x {
			size += 4 + ValueSize(item)
		}
		return size
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		names := ValidKeys(keys)
		size := 4
		for k, item := range x {
			size += 8 + len(names[k]) + ValueSize(item)
		}
		return size
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		size := 4
		for i := 0; i < rv.Len(); i++ {
			size += 4 + ValueSize(rv.Index(i).Interface())
		}
		return size
	case reflect.Map:
		keys, values := make([]string, 0, rv.Len()), make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			k := fmt.Sprint(iter.Key().Interface())
			keys = append(keys, k)
			values[k] = iter.Value().Interface()
		}
		names := ValidKeys(keys)
		size := 4
		for k, item := range values {
			size += 8 + len(names[k]) + ValueSize(item)
		}
		return size
	case reflect.Pointer:
		if rv.IsNil() {
			return 2
		}
		return ValueSize(rv.Elem().Interface())
	}
	return ValidUTF8Len(fmt.Sprint(v)) + 4
}

func ValidUTF8Len(s string) int {
	n, invalid := 0, false
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			if !invalid {
				n += utf8.RuneLen(utf8.RuneError)
			}
			invalid = true
			continue
		}
		invalid = false
		n += size
	}
	return n
}
