package starrocks

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNativeValue(t *testing.T) {
	ts := time.Date(2026, 11, 24, 10, 0, 0, 0, time.FixedZone("x", 3600))
	cases := []struct {
		in   any
		want any
	}{
		{sql.NullString{String: "a", Valid: true}, "a"},
		{sql.NullString{}, nil},
		{sql.NullInt64{Int64: 42, Valid: true}, int64(42)},
		{sql.NullInt64{}, nil},
		{sql.NullFloat64{Float64: 1.5, Valid: true}, 1.5},
		{sql.NullTime{Time: ts, Valid: true}, ts.UTC()},
		{sql.NullTime{}, nil},
		{[]byte("raw"), "raw"},
		{int8(-1), int8(-1)},
		{uint64(18446744073709551615), uint64(18446744073709551615)},
		{"12.50", "12.50"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, nativeValue(c.in), "%#v", c.in)
	}
}
