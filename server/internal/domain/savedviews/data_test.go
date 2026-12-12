package savedviews

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestValidateData(t *testing.T) {
	str := func(s string) *string { return &s }

	errs := FieldErrors{}
	validateData(Data{
		Columns:  str(`time, body|split(",") as parts`),
		Query:    "level=error",
		TimeZone: "Europe/Berlin",
	}, errs)
	assert.Empty(t, errs)

	errs = FieldErrors{}
	validateData(Data{Columns: str(""), Query: " "}, errs)
	assert.Empty(t, errs, "empty columns and query are allowed")

	errs = FieldErrors{}
	validateData(Data{
		Columns:  str(`body|split(`),
		Query:    "(level=error",
		TimeZone: "Mars/Olympus",
	}, errs)
	assert.Contains(t, errs, "data.columns")
	assert.Contains(t, errs, "data.query")
	assert.Contains(t, errs, "data.timeZone")
}

func TestValidateData_TimeBounds(t *testing.T) {
	errs := FieldErrors{}
	validateData(Data{
		From: At(time.Date(2611, 6, 23, 0, 0, 0, 0, time.UTC)),
		To:   At(time.Date(1969, 1, 1, 0, 0, 0, 0, time.UTC)),
	}, errs)
	assert.Equal(t, "Expected a time between 1970-01-01 and 2262-01-01.", errs["data.from"])
	assert.Equal(t, "Expected a time between 1970-01-01 and 2262-01-01.", errs["data.to"])

	errs = FieldErrors{}
	validateData(Data{From: TimePoint{Relative: "now-1h"}, To: At(time.Unix(60, 0))}, errs)
	assert.Empty(t, errs)
}

func TestDataKeepsEmptyAndUnsetApart(t *testing.T) {
	none := ""
	raw, err := encodeData(Data{Columns: &none, GraphGroupBy: &none})
	assert.NoError(t, err)
	assert.JSONEq(t, `{"columns":"","graph_group_by":""}`, string(raw))
	got, err := decodeData(raw)
	assert.NoError(t, err)
	assert.Equal(t, &none, got.Columns)
	assert.Equal(t, &none, got.GraphGroupBy)

	got, err = decodeData([]byte(`{}`))
	assert.NoError(t, err)
	assert.Nil(t, got.Columns)
	assert.Nil(t, got.GraphGroupBy)
}

func TestTimePoint_YearOneIsNotUnset(t *testing.T) {
	p, err := DecodeTimePoint([]byte("-62135596800000"))
	assert.NoError(t, err)
	if assert.NotNil(t, p.Absolute, "an explicit time stays a time, even Go's zero one") {
		assert.True(t, p.Absolute.IsZero())
	}
	assert.JSONEq(t, "-62135596800000", string(EncodeTimePoint(p)))

	p, err = DecodeTimePoint(nil)
	assert.NoError(t, err)
	assert.Nil(t, p.Absolute)
	assert.Nil(t, EncodeTimePoint(p))
}
