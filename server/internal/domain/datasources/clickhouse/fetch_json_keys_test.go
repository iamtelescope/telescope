package clickhouse

import (
	"testing"

	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
)

func TestClickhouseJSONTypeToFlyql_EmitsCanonicalTokens(t *testing.T) {
	valid := map[string]struct{}{
		string(flyqltype.String):     {},
		string(flyqltype.Int):        {},
		string(flyqltype.Float):      {},
		string(flyqltype.Bool):       {},
		string(flyqltype.Date):       {},
		string(flyqltype.DateTime):   {},
		string(flyqltype.Duration):   {},
		string(flyqltype.Array):      {},
		string(flyqltype.Map):        {},
		string(flyqltype.Struct):     {},
		string(flyqltype.JSON):       {},
		string(flyqltype.JSONString): {},
		string(flyqltype.Unknown):    {},
	}

	inputs := [][]string{
		nil,
		{},
		{"Object"},
		{"Array"},
		{"String"},
		{"Bool"},
		{"Int64"},
		{"UInt64"},
		{"Double"},
		{"Null"},
		{"Null", "String"},
		{"String", "Int64"},
		{"SomethingClickHouseInventedYesterday"},
	}
	for _, in := range inputs {
		got := clickhouseJSONTypeToFlyql(in)
		if _, ok := valid[got]; !ok {
			t.Errorf("clickhouseJSONTypeToFlyql(%v) = %q, which is not a canonical flyql type", in, got)
		}
	}
}

func TestClickhouseJSONTypeToFlyql_Mappings(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"nested object is flyql json", []string{"Object"}, string(flyqltype.JSON)},
		{"array", []string{"Array"}, string(flyqltype.Array)},
		{"string", []string{"String"}, string(flyqltype.String)},
		{"bool", []string{"Bool"}, string(flyqltype.Bool)},
		{"int64", []string{"Int64"}, string(flyqltype.Int)},
		{"uint64", []string{"UInt64"}, string(flyqltype.Int)},
		{"double is float", []string{"Double"}, string(flyqltype.Float)},
		{"empty", nil, string(flyqltype.Unknown)},
		{"only null", []string{"Null"}, string(flyqltype.Unknown)},
		{"null is ignored beside a real type", []string{"Null", "String"}, string(flyqltype.String)},
		{"mixed types collapse to unknown", []string{"String", "Int64"}, string(flyqltype.Unknown)},
		{"unrecognised is unknown", []string{"Nope"}, string(flyqltype.Unknown)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clickhouseJSONTypeToFlyql(tc.in); got != tc.want {
				t.Errorf("clickhouseJSONTypeToFlyql(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
