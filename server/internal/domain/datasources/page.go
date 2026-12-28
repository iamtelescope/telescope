package datasources

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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
	Read      ReadResult
}

type WholeWindowReader interface {
	ReadsWholeWindow() bool
}

func readsWholeWindow(ds DataSource) bool {
	w, ok := ds.(WholeWindowReader)
	return ok && w.ReadsWholeWindow()
}

type readFunc func(ctx context.Context, in ReadInput) (ReadResult, FieldErrors, error)

type groupedRead struct {
	res       ReadResult
	next      *Position
	truncated bool
}

func (g groupedRead) position(from time.Time) *Position {
	if g.next == nil || !g.next.Before.After(from) {
		return nil
	}
	return g.next
}

func (g groupedRead) warnings() []Warning {
	var out []Warning
	if g.res.Failures.Failed > 0 {
		out = append(out, Warning{Code: WarningStreamsFailed, Message: g.res.Failures.Message()})
	}
	if g.truncated {
		out = append(out, Warning{Code: WarningTimeGroupTruncated, Message: truncatedMessage})
	}
	return out
}

func readGroups(ctx context.Context, ds DataSource, in ReadInput, size int, first, group readFunc) (groupedRead, FieldErrors, error) {
	whole := readsWholeWindow(ds)
	firstIn := in
	firstIn.Limit = size
	if whole {
		firstIn.Limit = size + MaxPageSize
	}
	res, fieldErrs, err := first(ctx, firstIn)
	if err != nil || fieldErrs != nil {
		return groupedRead{res: ReadResult{Windows: res.Windows}}, fieldErrs, err
	}

	out := groupedRead{res: res}
	rows := res.Rows
	full := len(rows) > size || (!whole && len(rows) == size) || (res.Cut && len(rows) > 0)
	if !res.StoppedAt.IsZero() {
		out.next = &Position{Before: res.StoppedAt}
		return out, nil, nil
	}
	if !full {
		return out, nil, nil
	}

	last := min(size, len(rows))
	t := rows[last-1].Time
	k := last - 1
	for k > 0 && rows[k-1].Time.Equal(t) {
		k--
	}
	var same []Row
	room := MaxPageSize - k
	if whole {
		end := k
		for end < len(rows) && rows[end].Time.Equal(t) {
			end++
		}
		same = rows[k:end]
	} else {
		groupIn := in
		groupIn.Range = TimeRange{From: t, To: t.Add(time.Nanosecond)}
		groupIn.Limit = room + 1
		g, fe, err := group(ctx, groupIn)
		windows := slices.Concat(res.Windows, g.Windows)
		if err != nil || fe != nil {
			return groupedRead{res: ReadResult{Windows: windows}}, fe, err
		}
		out.res.Windows = windows
		same = g.Rows
		out.truncated = g.Cut
		out.res.Failures = mergeFailures(res.Failures, g.Failures)
	}
	if len(same) > room {
		same = same[:room]
		out.truncated = true
	}
	out.res.Rows = append(append([]Row{}, rows[:k]...), same...)
	out.next = &Position{Before: t}
	return out, nil, nil
}

func ReadFirstPage(ctx context.Context, ds DataSource, src SourceContext, connData json.RawMessage, in ReadInput) (ReadResult, FieldErrors, error) {
	read := func(ctx context.Context, in ReadInput) (ReadResult, FieldErrors, error) {
		return ds.FetchData(ctx, src, connData, in)
	}
	return firstPage(ctx, ds, in, read, read)
}

func ReadWholeRows(ctx context.Context, ds DataSource, src SourceContext, connData json.RawMessage, in ReadInput, size int) (Page, FieldErrors, error) {
	in.Limit, in.MaxBytes = size, MaxReadBytes
	res, fe, err := ReadFirstPage(ctx, ds, src, connData, in)
	if err != nil || len(fe) > 0 {
		return Page{}, fe, err
	}
	return Page{Next: res.Next, Warnings: res.Warnings, StoppedAt: res.StoppedAt, Read: res}, nil, nil
}

func ReadFirstPageAndGraph(ctx context.Context, ds DataSource, src SourceContext, connData json.RawMessage, in ReadInput) (DataAndGraph, FieldErrors, error) {
	var out DataAndGraph
	first := func(ctx context.Context, in ReadInput) (ReadResult, FieldErrors, error) {
		res, fe, err := ds.FetchDataAndGraph(ctx, src, connData, in)
		out = res
		return res.Read, fe, err
	}
	group := func(ctx context.Context, in ReadInput) (ReadResult, FieldErrors, error) {
		return ds.FetchData(ctx, src, connData, in)
	}
	res, fe, err := firstPage(ctx, ds, in, first, group)
	out.Read = res
	return out, fe, err
}

func firstPage(ctx context.Context, ds DataSource, in ReadInput, first, group readFunc) (ReadResult, FieldErrors, error) {
	read, fe, err := readGroups(ctx, ds, in, in.Limit, first, group)
	if err != nil || len(fe) > 0 {
		return read.res, fe, err
	}
	res := read.res
	res.Next = read.position(in.Range.From)
	res.Warnings = read.warnings()
	return res, nil, nil
}

func ReadPage(ctx context.Context, ds DataSource, src SourceContext, connData json.RawMessage, in ReadInput, size int) (Page, FieldErrors, error) {
	if len(in.Columns) > MaxColumnsBytes {
		return Page{}, FieldErrors{"columns": fmt.Sprintf("must be at most %d bytes", MaxColumnsBytes)}, nil
	}
	in.MaxBytes = MaxPageReadBytes
	fetch := func(ctx context.Context, in ReadInput) (ReadResult, FieldErrors, error) {
		return ds.FetchData(ctx, src, connData, in)
	}
	read, fieldErrs, err := readGroups(ctx, ds, in, size, fetch, fetch)
	if err != nil || fieldErrs != nil {
		return Page{}, fieldErrs, err
	}

	proj, err := Project(read.res, in.Columns)
	if err != nil {
		return Page{}, FieldErrors{"columns": err.Error()}, nil
	}

	budget := MaxPageBytes - ColumnsSize(proj.Columns) - 8 - ValidUTF8Len(read.res.Failures.Message()) - 8 - len(truncatedMessage)
	if budget <= 0 {
		return Page{}, FieldErrors{"columns": "the columns take the whole page; choose fewer or shorter ones"}, nil
	}
	kept, cutNext, cutTruncated := cutByBytes(proj.Rows, budget)
	if cutNext != nil {
		read.next = cutNext
	}
	read.truncated = read.truncated || cutTruncated
	return Page{
		Columns:   proj.Columns,
		Rows:      kept,
		Next:      read.position(in.Range.From),
		Warnings:  read.warnings(),
		StoppedAt: read.res.StoppedAt,
	}, nil, nil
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
