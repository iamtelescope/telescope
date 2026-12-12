package sources

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestValidateReadInput(t *testing.T) {
	window := TimeRange{From: time.Unix(1, 0), To: time.Unix(2, 0)}

	assert.Nil(t, validateReadInput(ReadInput{Range: window, Columns: "body", Limit: 10}, true, nil))
	assert.Nil(t, validateReadInput(ReadInput{Range: window}, false, nil), "a graph needs no columns or limit")
	assert.Nil(t, validateReadInput(ReadInput{Range: window, Columns: "body", Limit: 10000}, true, nil))
	assert.Equal(t, map[string]string{
		"limit": "Ensure this value is between 1 and 10000.",
	}, validateReadInput(ReadInput{Range: window, Columns: "body", Limit: 10001}, true, nil))

	assert.Equal(t, map[string]string{
		"from":    "This field may not be blank.",
		"to":      "This field may not be blank.",
		"columns": "This field may not be blank.",
		"limit":   "This field is required.",
	}, validateReadInput(ReadInput{Columns: "  "}, true, nil))

	assert.Equal(t, map[string]string{
		"from": "Invalid value given. Expect int timestamp or related str",
	}, validateReadInput(ReadInput{}, false, map[string]string{"from": "Invalid value given. Expect int timestamp or related str"}),
		"a decode error is kept, and the other end of a range the caller refused is not called blank")
}

func TestValidateReadInput_Order(t *testing.T) {
	a, b := time.Unix(1, 0), time.Unix(2, 0)
	order := map[string]string{"from": "The start must be before the end."}

	assert.Nil(t, validateReadInput(ReadInput{Range: TimeRange{From: a, To: b}}, false, nil))
	assert.Equal(t, order, validateReadInput(ReadInput{Range: TimeRange{From: b, To: a}}, false, nil))
	assert.Equal(t, order, validateReadInput(ReadInput{Range: TimeRange{From: a, To: a}}, false, nil))
	assert.Equal(t, map[string]string{
		"from":  "The start must be before the end.",
		"query": "bad",
	}, validateReadInput(ReadInput{Range: TimeRange{From: b, To: a}}, false, map[string]string{"query": "bad"}),
		"an error on another field does not hide the order")
	assert.Equal(t, map[string]string{
		"to": "Invalid value given. Expect int timestamp or related str",
	}, validateReadInput(ReadInput{Range: TimeRange{From: b}}, false,
		map[string]string{"to": "Invalid value given. Expect int timestamp or related str"}),
		"no order message on top of a bad bound")
}

func TestValidateReadInput_Bounds(t *testing.T) {
	bounds := "Expected a time between 1970-01-01 and 2262-01-01."
	far := time.Date(2611, 6, 23, 10, 20, 0, 0, time.UTC)
	early := time.Date(1969, 12, 31, 0, 0, 0, 0, time.UTC)

	assert.Equal(t, map[string]string{"from": bounds, "to": bounds},
		validateReadInput(ReadInput{Range: TimeRange{From: far, To: far.Add(time.Minute)}}, false, nil))
	assert.Equal(t, map[string]string{"from": bounds},
		validateReadInput(ReadInput{Range: TimeRange{From: early, To: time.Unix(60, 0)}}, false, nil))
	assert.Equal(t, map[string]string{"to": "bad"},
		validateReadInput(ReadInput{Range: TimeRange{From: time.Unix(1, 0), To: far}}, false, map[string]string{"to": "bad"}),
		"an error the caller already found is kept")
}

func TestValidatePageInput(t *testing.T) {
	window := TimeRange{From: time.Unix(1, 0), To: time.Unix(2, 0)}

	size, fe := validatePageInput(ReadInput{Range: window, Columns: "body"}, 0, nil)
	assert.Nil(t, fe)
	assert.Equal(t, 100, size, "zero means the default page size")

	size, fe = validatePageInput(ReadInput{Range: window, Columns: "body"}, 10000, nil)
	assert.Nil(t, fe)
	assert.Equal(t, 10000, size)

	_, fe = validatePageInput(ReadInput{Range: window}, 10001, nil)
	assert.Equal(t, map[string]string{
		"columns":   "This field may not be blank.",
		"page_size": "Ensure this value is between 1 and 10000.",
	}, fe)

	_, fe = validatePageInput(ReadInput{Range: window, Columns: "body"}, -1, nil)
	assert.Contains(t, fe, "page_size")
}
