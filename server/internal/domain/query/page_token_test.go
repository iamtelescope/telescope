package query

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resumeAt(from, to, before int64) *Resume {
	return &Resume{
		Window: TimeRange{From: time.Unix(0, from).UTC(), To: time.Unix(0, to).UTC()},
		Before: time.Unix(0, before).UTC(), ViewVersion: 2,
	}
}

func TestPageToken_RoundTrip(t *testing.T) {
	in := resumeAt(10, 100, 50)
	got, err := DecodePageToken(EncodePageToken(in, "abc"), "abc")
	require.NoError(t, err)
	assert.Equal(t, in, got)

	assert.Empty(t, EncodePageToken(nil, "abc"), "no next page, no token")

	for _, bad := range []string{
		"", "!!!", EncodePageToken(in, ""),
		EncodePageToken(resumeAt(10, 100, 101), "abc"),
		EncodePageToken(resumeAt(10, 100, 10), "abc"),
		EncodePageToken(resumeAt(100, 10, 50), "abc"),
	} {
		_, err := DecodePageToken(bad, "abc")
		assert.ErrorIs(t, err, ErrBadPageToken, bad)
	}

	_, err = DecodePageToken(EncodePageToken(in, "abc"), "other")
	assert.ErrorIs(t, err, ErrForeignPageToken)
}

func TestFingerprint(t *testing.T) {
	columns := "body"
	base := func() PageRequest {
		return PageRequest{Source: "s", Start: "now-1h", Query: &LogQuery{
			Query: "a=1", Columns: &columns, ContextColumns: map[string]string{"x": "1", "y": "2"},
		}}
	}
	fp := Fingerprint(base())
	assert.Equal(t, "501bd9b9ac3280fe", fp, "a token made before an upgrade stays valid")
	assert.Equal(t, fp, Fingerprint(base()))

	for name, change := range map[string]func(r *PageRequest){
		"source":  func(r *PageRequest) { r.Source = "t" },
		"start":   func(r *PageRequest) { r.Start = "now-2h" },
		"end":     func(r *PageRequest) { r.End = "now" },
		"query":   func(r *PageRequest) { r.Query.Query = "a=2" },
		"raw":     func(r *PageRequest) { r.Query.RawQuery = "1=1" },
		"columns": func(r *PageRequest) { r.Query.Columns = nil },
		"context": func(r *PageRequest) { r.Query.ContextColumns["x"] = "3" },
		"view":    func(r *PageRequest) { r.Query, r.SavedView = nil, "v" },
		"none":    func(r *PageRequest) { r.Query = nil },
	} {
		r := base()
		change(&r)
		assert.NotEqual(t, fp, Fingerprint(r), name)
	}
}

func TestFingerprint_ContextValuesOfTheExplorer(t *testing.T) {
	of := func(v map[string]any) string {
		return Fingerprint(PageRequest{Source: "s", Query: &LogQuery{ContextValues: v}})
	}
	text := Fingerprint(PageRequest{Source: "s", Query: &LogQuery{ContextColumns: map[string]string{"container": "a"}}})
	assert.Equal(t, text, of(map[string]any{"container": "a"}))
	assert.Equal(t, of(map[string]any{"container": []any{"a", "b"}}), of(map[string]any{"container": []any{"a", "b"}}))
	assert.NotEqual(t, of(map[string]any{"container": []any{"a", "b"}}), of(map[string]any{"container": []any{"a"}}))
}
