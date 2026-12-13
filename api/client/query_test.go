package client_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/iamtelescope/telescope/api/client/service/query"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type queryServer struct {
	telescopev1.UnimplementedQueryServiceServer
	tokens []string
}

var logTime = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

func str(s string) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_StringValue{StringValue: s}}
}

func (s *queryServer) QueryLogs(_ context.Context, req *telescopev1.QueryLogsRequest) (*telescopev1.QueryLogsResponse, error) {
	s.tokens = append(s.tokens, req.GetPageToken())
	columns := []*telescopev1.LogColumn{{Name: "n"}, {Name: "level"}}
	row := func(n uint64, level string, sec int) *telescopev1.LogRow {
		return &telescopev1.LogRow{
			LogTime: timestamppb.New(logTime.Add(-time.Duration(sec) * time.Second)),
			Values:  []*telescopev1.Value{{Kind: &telescopev1.Value_UintValue{UintValue: n}}, str(level)},
		}
	}
	switch req.GetPageToken() {
	case "":
		return &telescopev1.QueryLogsResponse{Columns: columns, Rows: []*telescopev1.LogRow{row(math.MaxUint64, "info", 0), row(2, "warn", 1)}, NextPageToken: "t2"}, nil
	case "t2":
		return &telescopev1.QueryLogsResponse{Columns: columns, NextPageToken: "t3", Warnings: []*telescopev1.QueryWarning{
			{Code: telescopev1.QueryWarningCode_QUERY_WARNING_CODE_STREAMS_FAILED, Message: "1 of 2 log streams could not be read"},
		}}, nil
	}
	return &telescopev1.QueryLogsResponse{Columns: columns, Rows: []*telescopev1.LogRow{row(3, "error", 2)}}, nil
}

func TestLogsAll(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	req := &telescopev1.QueryLogsRequest{Source: "app", PageSize: 2}

	var rows []query.LogRow
	var incomplete *query.IncompleteError
	for row, err := range c.Query.LogsAll(context.Background(), req) {
		if err != nil {
			if !errors.As(err, &incomplete) {
				t.Fatal(err)
			}
			continue
		}
		rows = append(rows, row)
	}
	if len(rows) != 3 {
		t.Fatalf("%d rows, want 3 over 3 pages, one of them empty", len(rows))
	}
	if v, ok := rows[0].Get("n"); !ok || v != uint64(math.MaxUint64) {
		t.Errorf("n = %v, a UInt64 stays whole", v)
	}
	if !rows[0].Time.Equal(logTime) {
		t.Errorf("time = %v", rows[0].Time)
	}
	if got := rows[2].Map(); !reflect.DeepEqual(got, map[string]any{"n": uint64(3), "level": "error"}) {
		t.Errorf("Map() = %v", got)
	}
	if _, ok := rows[1].Get("missing"); ok {
		t.Error("Get of an unknown column")
	}
	if incomplete == nil || len(incomplete.Warnings) != 1 {
		t.Fatalf("the warning of page 2 must end the loop as an error: %v", incomplete)
	}
	if want := []string{"", "t2", "t3"}; !reflect.DeepEqual(h.query.tokens, want) {
		t.Errorf("tokens = %v", h.query.tokens)
	}
}

func TestLogsAllWithWarningHandler(t *testing.T) {
	h := newHarness(t)
	c := h.client(t)
	var seen []*telescopev1.QueryWarning
	n := 0
	for _, err := range c.Query.LogsAll(context.Background(), &telescopev1.QueryLogsRequest{}, query.OnWarning(func(w *telescopev1.QueryWarning) {
		seen = append(seen, w)
	})) {
		if err != nil {
			t.Fatalf("with a handler there is no error: %v", err)
		}
		n++
	}
	if n != 3 || len(seen) != 1 {
		t.Errorf("rows %d, warnings %d", n, len(seen))
	}
}

func TestValueOf(t *testing.T) {
	when := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	cases := []struct {
		in   *telescopev1.Value
		want any
	}{
		{nil, nil},
		{&telescopev1.Value{Kind: &telescopev1.Value_NullValue{NullValue: structpb.NullValue_NULL_VALUE}}, nil},
		{str("x"), "x"},
		{&telescopev1.Value{Kind: &telescopev1.Value_BoolValue{BoolValue: true}}, true},
		{&telescopev1.Value{Kind: &telescopev1.Value_IntValue{IntValue: -5}}, int64(-5)},
		{&telescopev1.Value{Kind: &telescopev1.Value_UintValue{UintValue: math.MaxUint64}}, uint64(math.MaxUint64)},
		{&telescopev1.Value{Kind: &telescopev1.Value_DoubleValue{DoubleValue: 1.5}}, 1.5},
		{&telescopev1.Value{Kind: &telescopev1.Value_BytesValue{BytesValue: []byte{1, 2}}}, []byte{1, 2}},
		{&telescopev1.Value{Kind: &telescopev1.Value_TimeValue{TimeValue: timestamppb.New(when)}}, when},
		{&telescopev1.Value{Kind: &telescopev1.Value_ListValue{ListValue: &telescopev1.ValueList{Values: []*telescopev1.Value{str("a"), nil}}}}, []any{"a", nil}},
		{&telescopev1.Value{Kind: &telescopev1.Value_MapValue{MapValue: &telescopev1.ValueMap{Values: map[string]*telescopev1.Value{
			"user": {Kind: &telescopev1.Value_MapValue{MapValue: &telescopev1.ValueMap{Values: map[string]*telescopev1.Value{"id": {Kind: &telescopev1.Value_IntValue{IntValue: 7}}}}}},
		}}}}, map[string]any{"user": map[string]any{"id": int64(7)}}},
	}
	for _, c := range cases {
		if got := query.ValueOf(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ValueOf(%v) = %#v, want %#v", c.in, got, c.want)
		}
	}
}
