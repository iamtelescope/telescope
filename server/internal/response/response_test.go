package response

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew_ZeroValueInvariants(t *testing.T) {
	r := New()

	require.NotNil(t, r)
	assert.True(t, r.Result, "fresh response is a success")
	assert.Nil(t, r.Data, "fresh response carries no data")
	assert.NotNil(t, r.Messages)
	assert.Empty(t, r.Messages)
	assert.NotNil(t, r.Errors)
	assert.Empty(t, r.Errors)
	assert.True(t, r.Validation.Result)
	assert.NotNil(t, r.Validation.Fields)
	assert.Empty(t, r.Validation.Fields)
	assert.NotNil(t, r.Validation.NonField)
	assert.Empty(t, r.Validation.NonField)
}

func TestNew_JSONShape_EmptyArraysNotNull(t *testing.T) {
	body, err := json.Marshal(New())
	require.NoError(t, err)

	got := string(body)
	assert.Contains(t, got, `"messages":[]`)
	assert.Contains(t, got, `"errors":[]`)
	assert.Contains(t, got, `"fields":{}`)
	assert.Contains(t, got, `"columns":{}`,
		"Validation.Columns mirrors Fields so SPA forms reading either key see the same errors")
	assert.Contains(t, got, `"non_field":[]`)

	assert.Contains(t, got, `"data":null`)
}

func TestWithData(t *testing.T) {
	r := New().WithData(map[string]int{"count": 42})
	got, ok := r.Data.(map[string]int)
	require.True(t, ok)
	assert.Equal(t, 42, got["count"])
}

func TestWithData_Overwrites(t *testing.T) {
	r := New().WithData("first").WithData("second")
	assert.Equal(t, "second", r.Data)
}

func TestAddMessage(t *testing.T) {
	r := New().AddMessage("hello").AddMessage("world")
	assert.Equal(t, []string{"hello", "world"}, r.Messages)
}

func TestAddMessage_EmptyStringSkipped(t *testing.T) {
	r := New().AddMessage("").AddMessage("x").AddMessage("")
	assert.Equal(t, []string{"x"}, r.Messages)
}

func TestAddMessage_DoesNotTouchResult(t *testing.T) {
	r := New()
	r.Result = false
	r.AddMessage("info")
	assert.False(t, r.Result, "AddMessage must not flip Result")
}

func TestAddError(t *testing.T) {
	r := New().AddError("one").AddError("two")
	assert.Equal(t, []string{"one", "two"}, r.Errors)
	assert.True(t, r.Result, "AddError records the error but does NOT flip Result")
}

func TestAddError_EmptyStringSkipped(t *testing.T) {
	r := New().AddError("")
	assert.Empty(t, r.Errors)
}

func TestMarkFailed_WithError(t *testing.T) {
	r := New().MarkFailed(errors.New("boom"))
	assert.False(t, r.Result)
	assert.Equal(t, []string{"boom"}, r.Errors)
}

func TestMarkFailed_NilIsNoOp(t *testing.T) {
	r := New().MarkFailed(nil)
	assert.True(t, r.Result)
	assert.Empty(t, r.Errors)
}

func TestMarkFailed_AppendsAcrossCalls(t *testing.T) {
	r := New().
		MarkFailed(errors.New("first")).
		MarkFailed(errors.New("second"))
	assert.False(t, r.Result)
	assert.Equal(t, []string{"first", "second"}, r.Errors)
}

func TestMarkFailedMessage(t *testing.T) {
	r := New().MarkFailedMessage("authentication required")
	assert.False(t, r.Result)
	assert.Equal(t, []string{"authentication required"}, r.Errors)
}

func TestMarkFailedMessage_EmptyIsNoOp(t *testing.T) {
	r := New().MarkFailedMessage("")
	assert.True(t, r.Result)
	assert.Empty(t, r.Errors)
}

func TestMarkOK(t *testing.T) {
	r := New()
	r.Result = false
	r.MarkOK("recovered")
	assert.True(t, r.Result)
	assert.Equal(t, []string{"recovered"}, r.Messages)
}

func TestMarkInvalid_FieldsOnly(t *testing.T) {
	r := New().MarkInvalid(map[string]string{
		"username": "is required",
	}, nil)
	assert.False(t, r.Validation.Result)
	assert.Equal(t, "is required", r.Validation.Fields["username"])
	assert.Empty(t, r.Validation.NonField)
	assert.True(t, r.Result,
		"validation failure is separate from infrastructure failure — Result stays true")
}

func TestMarkInvalid_NonFieldOnly(t *testing.T) {
	r := New().MarkInvalid(nil, []string{"username + password mismatch"})
	assert.False(t, r.Validation.Result)
	assert.Empty(t, r.Validation.Fields)
	assert.Equal(t, []string{"username + password mismatch"}, r.Validation.NonField)
}

func TestMarkInvalid_BothPopulated(t *testing.T) {
	r := New().MarkInvalid(
		map[string]string{"email": "bad format"},
		[]string{"general error"},
	)
	assert.False(t, r.Validation.Result)
	assert.Equal(t, "bad format", r.Validation.Fields["email"])
	assert.Equal(t, []string{"general error"}, r.Validation.NonField)
}

func TestChain(t *testing.T) {
	r := New().
		WithData(struct{ N int }{N: 7}).
		AddMessage("started").
		AddError("non-fatal warning").
		MarkOK("done")

	assert.True(t, r.Result, "MarkOK at the end leaves Result=true")
	assert.NotNil(t, r.Data)
	assert.Equal(t, []string{"started", "done"}, r.Messages)
	assert.Equal(t, []string{"non-fatal warning"}, r.Errors,
		"AddError records but doesn't fail; MarkOK doesn't clear errors")
}

func TestChain_FailedFlow(t *testing.T) {
	r := New().
		WithData(nil).
		MarkFailed(errors.New("upstream timeout"))

	assert.False(t, r.Result)
	assert.Nil(t, r.Data)
	assert.Equal(t, []string{"upstream timeout"}, r.Errors)
	assert.Empty(t, r.Messages)
	assert.True(t, r.Validation.Result,
		"infrastructure failure leaves Validation untouched")
}

func TestMarshalRoundTrip(t *testing.T) {
	r := New().
		WithData(map[string]any{"username": "alice"}).
		AddMessage("found").
		MarkInvalid(map[string]string{"x": "y"}, []string{"z"})

	body, err := json.Marshal(r)
	require.NoError(t, err)

	for _, needle := range []string{
		`"result":true`,
		`"data":`,
		`"messages":["found"]`,
		`"errors":[]`,
		`"validation":`,
		`"fields":{"x":"y"}`,
		`"columns":{"x":"y"}`,
		`"non_field":["z"]`,
	} {
		assert.Contains(t, string(body), needle,
			"marshaled envelope must contain %s", needle)
	}
}
