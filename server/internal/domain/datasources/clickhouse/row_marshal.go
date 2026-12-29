package clickhouse

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2/lib/column"
	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type rowScanner interface {
	Scan(dest ...any) error
	ColumnTypes() []chdriver.ColumnType
}

func scanRowDynamic(rows rowScanner, n int) (out []any, err error) {
	types := rows.ColumnTypes()
	if len(types) != n {
		return nil, fmt.Errorf("scanRowDynamic: expected %d columns, driver reports %d", n, len(types))
	}
	defer func() {
		if p := recover(); p != nil {
			out, err = nil, fmt.Errorf("The ClickHouse driver cannot read the value of %s: %v", suspectColumns(types), p)
		}
	}()
	holders := make([]any, n)
	for i, t := range types {
		if isMap(t) {
			holders[i] = &mapHolder{typ: t.ScanType()}
			continue
		}
		holders[i] = reflect.New(t.ScanType()).Interface()
	}
	if err := rows.Scan(holders...); err != nil {
		return nil, err
	}
	out = make([]any, n)
	for i, h := range holders {
		var val any
		if m, ok := h.(*mapHolder); ok {
			val = m.value()
		} else {
			val = reflect.ValueOf(h).Elem().Interface()
		}
		if semiStructured(types[i].DatabaseTypeName()) {
			val = plainValue(val)
		}
		out[i] = val
	}
	return out, nil
}

func isMap(t chdriver.ColumnType) bool {
	return strings.HasPrefix(t.DatabaseTypeName(), "Map(") && t.ScanType().Kind() == reflect.Map
}

func suspectColumns(types []chdriver.ColumnType) string {
	var all, nested []string
	for _, t := range types {
		text := t.Name() + " " + t.DatabaseTypeName()
		all = append(all, text)
		if strings.LastIndex(t.DatabaseTypeName(), "Map(") > 0 {
			nested = append(nested, text)
		}
	}
	if len(nested) > 0 {
		return strings.Join(nested, ", ")
	}
	return strings.Join(all, ", ")
}

// Works around a panic of the driver, remove it when both are fixed.
// Reference: https://github.com/ClickHouse/clickhouse-go/issues/2209 (JSON)
// Reference: https://github.com/ClickHouse/clickhouse-go/issues/2287 (Int128)
type mapHolder struct {
	typ          reflect.Type
	keys, values []any
}

func (m *mapHolder) Put(key, value any) {
	m.keys, m.values = append(m.keys, key), append(m.values, value)
}

func (m *mapHolder) Iterator() column.MapIterator {
	return &mapHolderIterator{m: m, i: -1}
}

func (m *mapHolder) value() any {
	out := reflect.MakeMapWithSize(m.typ, len(m.keys))
	for i := range m.keys {
		out.SetMapIndex(fitTo(m.typ.Key(), m.keys[i]), fitTo(m.typ.Elem(), m.values[i]))
	}
	return out.Interface()
}

type mapHolderIterator struct {
	m *mapHolder
	i int
}

func (it *mapHolderIterator) Next() bool {
	it.i++
	return it.i < len(it.m.keys)
}

func (it *mapHolderIterator) Key() any   { return it.m.keys[it.i] }
func (it *mapHolderIterator) Value() any { return it.m.values[it.i] }

func fitTo(want reflect.Type, v any) reflect.Value {
	if v == nil {
		return reflect.Zero(want)
	}
	rv := reflect.ValueOf(v)
	switch {
	case rv.Type().AssignableTo(want):
		return rv
	case rv.Kind() == reflect.Pointer && rv.Type().Elem().AssignableTo(want):
		if rv.IsNil() {
			return reflect.Zero(want)
		}
		return rv.Elem()
	case want.Kind() == reflect.Pointer && rv.Type().AssignableTo(want.Elem()):
		ptr := reflect.New(want.Elem())
		ptr.Elem().Set(rv)
		return ptr
	}
	return rv
}
