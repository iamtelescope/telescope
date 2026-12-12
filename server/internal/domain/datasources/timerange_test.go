package datasources

import (
	"encoding/json"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTimeRangeContains(t *testing.T) {
	r := TimeRange{From: time.Unix(10, 0), To: time.Unix(20, 0)}
	assert.True(t, r.Contains(time.Unix(10, 0)), "the start is in the window")
	assert.True(t, r.Contains(time.Unix(19, 999999999)))
	assert.False(t, r.Contains(time.Unix(20, 0)), "the end is not in the window")
	assert.False(t, r.Contains(time.Unix(9, 999999999)))
}

func TestTimeRangeRounding(t *testing.T) {
	r := TimeRange{From: time.Unix(1, 500), To: time.Unix(2, 1)}
	assert.Equal(t, int64(1000001), r.FromMicroCeil())
	assert.Equal(t, int64(2000001), r.ToMicroCeil())
	assert.Equal(t, int64(1), r.FromSecondFloor())
	assert.Equal(t, int64(3), r.ToSecondCeil())

	exact := TimeRange{From: time.Unix(1, 0), To: time.Unix(2, 0)}
	assert.Equal(t, int64(1000000), exact.FromMicroCeil())
	assert.Equal(t, int64(2000000), exact.ToMicroCeil())
	assert.Equal(t, int64(2), exact.ToSecondCeil())
}

func TestParseTimeValue(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		raw  string
		want time.Time
	}{
		{`1795600800123`, time.UnixMilli(1795600800123).UTC()},
		{`1795600800123.9`, time.UnixMilli(1795600800123).UTC()},
		{`"1795600800123"`, time.UnixMilli(1795600800123).UTC()},
		{`"now"`, now},
		{`"now-15m"`, now.Add(-15 * time.Minute)},
		{`"now-2d"`, now.Add(-48 * time.Hour)},
		{`" now-1h "`, now.Add(-time.Hour)},
	}
	for _, c := range cases {
		got, err := ParseTimeValue(json.RawMessage(c.raw), now)
		require.NoError(t, err, c.raw)
		assert.Equal(t, c.want, got, c.raw)
	}
	for _, bad := range []string{`"yesterday"`, `"now-5w"`, `true`, `{}`, ``} {
		_, err := ParseTimeValue(json.RawMessage(bad), now)
		assert.Error(t, err, bad)
	}
}

func TestParseRangeFields(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	r, errs := ParseRangeFields(json.RawMessage(`"now-1h"`), json.RawMessage(`"now"`), now)
	require.Nil(t, errs)
	assert.Equal(t, TimeRange{From: now.Add(-time.Hour), To: now}, r)

	_, errs = ParseRangeFields(nil, json.RawMessage(`"later"`), now)
	assert.Equal(t, FieldErrors{
		"from": "This field may not be blank.",
		"to":   "Invalid value given. Expect int timestamp or related str",
	}, errs)
}

func TestParseRangeFields_Order(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		from, to string
		ok       bool
	}{
		{"before", `1795600000000`, `1795600800000`, true},
		{"equal", `1795600800000`, `1795600800000`, false},
		{"after", `1795600800000`, `1795600000000`, false},
		{"relative before", `"now-1h"`, `"now"`, true},
		{"relative after", `"now"`, `"now-1h"`, false},
		{"relative equal", `"now"`, `"now"`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errs := ParseRangeFields(json.RawMessage(c.from), json.RawMessage(c.to), now)
			if c.ok {
				assert.Nil(t, errs)
				return
			}
			assert.Equal(t, FieldErrors{"from": ErrRangeOrder}, errs)
		})
	}
}

func TestParseTimeValue_Bounds(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	lo := time.Unix(0, 0).UTC().UnixMilli()
	hi := time.Date(2262, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	wrapping := now.Add(-2*time.Hour).UnixMilli() + int64(math.Floor(math.Pow(2, 64)/1e6))

	for _, ok := range []string{
		strconv.FormatInt(lo, 10),
		strconv.FormatInt(hi, 10),
		`"` + strconv.FormatInt(hi, 10) + `"`,
		`0.5`,
	} {
		_, err := ParseTimeValue(json.RawMessage(ok), now)
		assert.NoError(t, err, ok)
	}
	for _, bad := range []string{
		strconv.FormatInt(lo-1, 10),
		strconv.FormatInt(hi+1, 10),
		`"` + strconv.FormatInt(hi+1, 10) + `"`,
		`"-1"`,
		strconv.FormatInt(wrapping, 10),
		`"` + strconv.FormatInt(wrapping, 10) + `"`,
		`9223372036854775807`,
		`1e300`,
		`-1e300`,
		`-0.5e3`,
		`"now-9223372036854775807d"`,
		`"now-200000d"`,
	} {
		_, err := ParseTimeValue(json.RawMessage(bad), now)
		assert.EqualError(t, err, errTimeValue.Error(), bad)
	}
}

func TestParseRangeFields_PoCWrapIsRefused(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	wrapping := now.Add(-2*time.Hour).UnixMilli() + int64(math.Floor(math.Pow(2, 64)/1e6))
	_, errs := ParseRangeFields(json.RawMessage(strconv.FormatInt(wrapping, 10)), json.RawMessage(`"now"`), now)
	assert.Equal(t, FieldErrors{"from": errTimeValue.Error()}, errs)
}
