package grpcapi

import (
	"encoding/json"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type namedString string

func valueJSON(t *testing.T, v *telescopev1.Value) string {
	t.Helper()
	b, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(b, &out))
	norm, _ := json.Marshal(out)
	return string(norm)
}

func TestToValue(t *testing.T) {
	ts := time.Date(2026, 11, 25, 12, 0, 0, 123456789, time.UTC)
	var nilTime *time.Time
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"nil", nil, `{"null_value":null}`},
		{"string", "a", `{"string_value":"a"}`},
		{"bytes", []byte{0xff, 0x00}, `{"bytes_value":"/wA="}`},
		{"bool", true, `{"bool_value":true}`},
		{"int8", int8(-3), `{"int_value":"-3"}`},
		{"int64", int64(-9223372036854775808), `{"int_value":"-9223372036854775808"}`},
		{"uint64 max", uint64(18446744073709551615), `{"uint_value":"18446744073709551615"}`},
		{"float32", float32(1.5), `{"double_value":1.5}`},
		{"time", ts, `{"time_value":"2026-11-25T12:00:00.123456789Z"}`},
		{"nil pointer", nilTime, `{"null_value":null}`},
		{"pointer", &ts, `{"time_value":"2026-11-25T12:00:00.123456789Z"}`},
		{"json int", json.Number("-12"), `{"int_value":"-12"}`},
		{"json uint", json.Number("12345678901234567890"), `{"uint_value":"12345678901234567890"}`},
		{"json beyond 64 bits", json.Number("123456789012345678901234567890"), `{"string_value":"123456789012345678901234567890"}`},
		{"json float", json.Number("1.25"), `{"double_value":1.25}`},
		{"big int", big.NewInt(42), `{"int_value":"42"}`},
		{"stringer", net.ParseIP("10.0.0.1"), `{"string_value":"10.0.0.1"}`},
		{"named string", namedString("x"), `{"string_value":"x"}`},
		{"list", []any{"a", nil}, `{"list_value":{"values":[{"string_value":"a"},{"null_value":null}]}}`},
		{"typed list", []string{"a"}, `{"list_value":{"values":[{"string_value":"a"}]}}`},
		{"map", map[string]any{"k": json.Number("1")}, `{"map_value":{"values":{"k":{"int_value":"1"}}}}`},
		{"typed map", map[string]string{"k": "v"}, `{"map_value":{"values":{"k":{"string_value":"v"}}}}`},
		{"map with int keys", map[uint64]string{7: "v"}, `{"map_value":{"values":{"7":{"string_value":"v"}}}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.JSONEq(t, c.want, valueJSON(t, toValue(c.in)))
		})
	}
}

func TestToValueKeepsUint64Exact(t *testing.T) {
	v := toValue(uint64(18446744073709551615))
	raw, err := proto.Marshal(v)
	require.NoError(t, err)
	var back telescopev1.Value
	require.NoError(t, proto.Unmarshal(raw, &back))
	assert.Equal(t, uint64(18446744073709551615), back.GetUintValue())
}

func TestToValue_InvalidUTF8BecomesTheReplacementCharacter(t *testing.T) {
	bad := "ok\xffok"
	v := toValue(map[string]any{
		"k\xff": []any{bad, map[string]any{"nested": bad}},
		"plain": "fine",
	})
	raw, err := proto.Marshal(v)
	require.NoError(t, err, "the whole value marshals")
	require.NotEmpty(t, raw)

	entries := v.GetMapValue().GetValues()
	require.Contains(t, entries, "k�")
	list := entries["k�"].GetListValue().GetValues()
	assert.Equal(t, "ok�ok", list[0].GetStringValue())
	assert.Equal(t, "ok�ok", list[1].GetMapValue().GetValues()["nested"].GetStringValue())
	assert.Equal(t, "fine", entries["plain"].GetStringValue(), "valid strings are untouched")
	assert.Equal(t, "�", toValue(stringer("\xff")).GetStringValue())
}

type stringer string

func (s stringer) String() string { return string(s) }

func TestToValue_CollidingKeysKeepEveryValue(t *testing.T) {
	v := toValue(map[string]any{"key\xff": "from invalid", "key�": "from valid", "key\xfe": "another invalid"})
	entries := v.GetMapValue().GetValues()
	require.Len(t, entries, 3, "no value is lost when keys meet after replacement")
	assert.Equal(t, "from valid", entries["key�"].GetStringValue(), "a valid key keeps its name")
	assert.Equal(t, "another invalid", entries["key\uFFFD#2"].GetStringValue(), "invalid keys take the next free number, in sorted order")
	assert.Equal(t, "from invalid", entries["key\uFFFD#3"].GetStringValue())
	for i := 0; i < 20; i++ {
		again := toValue(map[string]any{"key\xff": "from invalid", "key�": "from valid", "key\xfe": "another invalid"})
		require.True(t, proto.Equal(v, again), "the names do not depend on map order")
	}
}

func TestGroupValue_InvalidUTF8(t *testing.T) {
	label := "bad\xffgroup"
	_, err := proto.Marshal(groupValue(&label))
	require.NoError(t, err)
	assert.Equal(t, "bad�group", groupValue(&label).GetStringValue())
}

func TestFitsClient_RefusesAResponseOverTheReceiveLimit(t *testing.T) {
	small := &telescopev1.QueryLogsResponse{Columns: []*telescopev1.LogColumn{{Name: "msg"}}}
	require.NoError(t, fitsClient(small, "smaller"))
	big := &telescopev1.QueryLogsResponse{Columns: []*telescopev1.LogColumn{{Name: strings.Repeat("n", maxResponseBytes)}}}
	err := fitsClient(big, "ask for a smaller page_size")
	require.Error(t, err)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	assert.Contains(t, status.Convert(err).Message(), "page_size")
}
