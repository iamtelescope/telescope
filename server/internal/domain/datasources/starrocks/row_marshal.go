package starrocks

import (
	"database/sql"
	"reflect"
	"time"
)

func scanRowDynamic(rows *sql.Rows) ([]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	n := len(cols)
	holders := make([]any, n)
	ptrs := make([]any, n)
	for i := range holders {
		ptrs[i] = &holders[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	out := make([]any, n)
	for i, v := range holders {
		if b, ok := v.([]byte); ok {
			out[i] = string(b)
		} else {
			out[i] = v
		}
	}
	return out, nil
}

var anyType = reflect.TypeOf((*any)(nil)).Elem()

func scanRowTyped(rows *sql.Rows) ([]any, error) {
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	holders := make([]reflect.Value, len(types))
	ptrs := make([]any, len(types))
	for i, t := range types {
		st := t.ScanType()
		if st == nil || st == reflect.TypeOf(sql.RawBytes{}) || st.Kind() == reflect.Pointer {
			st = anyType
		}
		holders[i] = reflect.New(st)
		ptrs[i] = holders[i].Interface()
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	out := make([]any, len(types))
	for i, h := range holders {
		out[i] = nativeValue(h.Elem().Interface())
	}
	return out, nil
}

func nativeValue(v any) any {
	switch x := v.(type) {
	case sql.NullString:
		if !x.Valid {
			return nil
		}
		return x.String
	case sql.NullInt64:
		if !x.Valid {
			return nil
		}
		return x.Int64
	case sql.NullInt32:
		if !x.Valid {
			return nil
		}
		return x.Int32
	case sql.NullInt16:
		if !x.Valid {
			return nil
		}
		return x.Int16
	case sql.NullFloat64:
		if !x.Valid {
			return nil
		}
		return x.Float64
	case sql.NullBool:
		if !x.Valid {
			return nil
		}
		return x.Bool
	case sql.NullTime:
		if !x.Valid {
			return nil
		}
		return x.Time.UTC()
	case time.Time:
		return x.UTC()
	case []byte:
		return string(x)
	case sql.RawBytes:
		return string(x)
	}
	return v
}
