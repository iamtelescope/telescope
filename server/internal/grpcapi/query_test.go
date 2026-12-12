package grpcapi

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func strPtr(s string) *string { return &s }

func TestLogsTokenRoundTrip(t *testing.T) {
	in := logsToken{From: 10, To: 100, Before: 50, ViewVersion: 2, Fingerprint: "abc"}
	got, ok := decodeLogsToken(encodeLogsToken(in))
	require.True(t, ok)
	assert.Equal(t, in, got)

	for _, bad := range []string{
		"", "!!!", encodeLogsToken(logsToken{From: 10, To: 100, Before: 50}),
		encodeLogsToken(logsToken{From: 10, To: 100, Before: 101, Fingerprint: "a"}),
		encodeLogsToken(logsToken{From: 10, To: 100, Before: 10, Fingerprint: "a"}),
		encodeLogsToken(logsToken{From: 100, To: 10, Before: 50, Fingerprint: "a"}),
	} {
		_, ok := decodeLogsToken(bad)
		assert.False(t, ok, bad)
	}
}

func TestLogsFingerprint(t *testing.T) {
	base := func() *telescopev1.QueryLogsRequest {
		return &telescopev1.QueryLogsRequest{
			Source: "s",
			Start:  "now-1h",
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
				Query:          "a=1",
				Columns:        strPtr("body"),
				ContextColumns: map[string]string{"x": "1", "y": "2"},
			}},
			PageSize: 10,
		}
	}
	fp := logsFingerprint(base())
	assert.Equal(t, fp, logsFingerprint(base()))

	other := base()
	other.PageSize = 500
	other.PageToken = "t"
	assert.Equal(t, fp, logsFingerprint(other), "page size and token may change between pages")

	for name, change := range map[string]func(r *telescopev1.QueryLogsRequest){
		"source":  func(r *telescopev1.QueryLogsRequest) { r.Source = "t" },
		"start":   func(r *telescopev1.QueryLogsRequest) { r.Start = "now-2h" },
		"end":     func(r *telescopev1.QueryLogsRequest) { r.End = "now" },
		"query":   func(r *telescopev1.QueryLogsRequest) { r.GetQuery().Query = "a=2" },
		"raw":     func(r *telescopev1.QueryLogsRequest) { r.GetQuery().RawQuery = "1=1" },
		"columns": func(r *telescopev1.QueryLogsRequest) { r.GetQuery().Columns = nil },
		"context": func(r *telescopev1.QueryLogsRequest) { r.GetQuery().ContextColumns["x"] = "3" },
		"view": func(r *telescopev1.QueryLogsRequest) {
			r.Spec = &telescopev1.QueryLogsRequest_SavedView{SavedView: "v"}
		},
	} {
		r := base()
		change(r)
		assert.NotEqual(t, fp, logsFingerprint(r), name)
	}
}
