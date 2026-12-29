package clickhouse

import (
	"encoding/json"
	"math/big"
	"reflect"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
	"github.com/ClickHouse/clickhouse-go/v2/lib/column"
	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type driverRow struct{ columns []column.Interface }

type driverType struct{ column.Interface }

func (t driverType) Nullable() bool           { return false }
func (t driverType) DatabaseTypeName() string { return string(t.Type()) }

func (r driverRow) ColumnTypes() []chdriver.ColumnType {
	out := make([]chdriver.ColumnType, len(r.columns))
	for i, c := range r.columns {
		out[i] = driverType{c}
	}
	return out
}

func (r driverRow) Scan(dest ...any) error {
	for i, c := range r.columns {
		if err := c.ScanRow(dest[i], 0); err != nil {
			return err
		}
	}
	return nil
}

func driverColumn(t *testing.T, chType string, value any) column.Interface {
	t.Helper()
	c, err := column.Type(chType).Column("Labels", &column.ServerContext{})
	require.NoError(t, err)
	require.NoError(t, c.AppendRow(value))
	return c
}

func TestScanRowDynamic_Maps(t *testing.T) {
	object := jsonOf(map[string]any{"http.status": int64(500)})
	text := "x"
	cases := map[string]struct {
		in   any
		want string
		kind any
	}{
		"Map(String, JSON(http.status Int64))": {map[string]chcol.JSON{"a": object}, `{"a":{"http":{"status":500}}}`, map[string]any{}},
		"Map(String, Int128)":                  {map[string]*big.Int{"a": big.NewInt(5)}, `{"a":5}`, map[string]*big.Int{}},
		"Map(Int128, String)":                  {map[*big.Int]string{big.NewInt(5): "a"}, `{"5":"a"}`, map[*big.Int]string{}},
		"Map(String, String)":                  {map[string]string{"a": "b"}, `{"a":"b"}`, map[string]string{}},
		"Map(String, Nullable(String))":        {map[string]*string{"a": &text, "b": nil}, `{"a":"x","b":null}`, map[string]*string{}},
	}
	for chType, tc := range cases {
		t.Run(chType, func(t *testing.T) {
			row, err := scanRowDynamic(driverRow{[]column.Interface{driverColumn(t, chType, tc.in)}}, 1)
			require.NoError(t, err)
			assert.Equal(t, reflect.TypeOf(tc.kind), reflect.TypeOf(row[0]))
			raw, err := json.Marshal(row[0])
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(raw))
		})
	}
}

func TestScanRowDynamic_APanicOfTheDriverIsAnError(t *testing.T) {
	const chType = "Map(String, Map(String, JSON(x Int64)))"
	object := jsonOf(map[string]any{"x": int64(1)})
	row := driverRow{[]column.Interface{
		driverColumn(t, "String", "fine"),
		driverColumn(t, chType, map[string]map[string]chcol.JSON{"a": {"b": object}}),
	}}
	_, err := scanRowDynamic(row, 2)
	require.ErrorContains(t, err, "Labels "+chType)
	assert.ErrorContains(t, err, "not assignable")
	assert.NotContains(t, err.Error(), "Labels String")
}
