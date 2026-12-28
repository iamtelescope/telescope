package clickhouse

import (
	"fmt"
	"reflect"

	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type rowScanner interface {
	Scan(dest ...any) error
	ColumnTypes() []chdriver.ColumnType
}

func scanRowDynamic(rows rowScanner, n int) ([]any, error) {
	types := rows.ColumnTypes()
	if len(types) != n {
		return nil, fmt.Errorf("scanRowDynamic: expected %d columns, driver reports %d", n, len(types))
	}
	holders := make([]reflect.Value, n)
	ifaces := make([]any, n)
	for i, t := range types {
		holders[i] = reflect.New(t.ScanType())
		ifaces[i] = holders[i].Interface()
	}
	if err := rows.Scan(ifaces...); err != nil {
		return nil, err
	}
	out := make([]any, n)
	for i, h := range holders {
		val := h.Elem().Interface()
		if semiStructured(types[i].DatabaseTypeName()) {
			val = plainValue(val)
		}
		out[i] = val
	}
	return out, nil
}
