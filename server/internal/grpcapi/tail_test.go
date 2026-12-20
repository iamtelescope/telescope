package grpcapi

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
)

func TestTailTokenRoundTrip(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	in := tailToken{
		Cursor: querydomain.TailCursor{
			Start:   base,
			Poll:    &datasources.StreamCursor{Time: base, Seen: 3},
			Streams: map[string]datasources.StreamCursor{"ctx/ns/pod/app": {Time: base.Add(time.Second), Seen: 1}},
		},
		Fingerprint: "fp",
	}
	out, ok := decodeTailToken(encodeTailToken(in))
	require.True(t, ok)
	assert.True(t, out.Cursor.Start.Equal(base))
	assert.Equal(t, 3, out.Cursor.Poll.Seen)
	assert.True(t, out.Cursor.Poll.Time.Equal(base))
	assert.Equal(t, 1, out.Cursor.Streams["ctx/ns/pod/app"].Seen)
}

func TestTailTokenRefusesBadInput(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := map[string]string{
		"not base64":     "!!!",
		"no fingerprint": encodeTailToken(tailToken{Cursor: querydomain.TailCursor{Start: base}}),
		"negative seen":  encodeTailToken(tailToken{Cursor: querydomain.TailCursor{Start: base, Poll: &datasources.StreamCursor{Time: base, Seen: -1}}, Fingerprint: "fp"}),
		"zero start":     encodeTailToken(tailToken{Fingerprint: "fp"}),
		"too long":       strings.Repeat("a", maxTailTokenBytes+1),
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			_, ok := decodeTailToken(token)
			assert.False(t, ok)
		})
	}
}

func TestTailFingerprintIgnoresStart(t *testing.T) {
	a := &telescopev1.TailLogsRequest{Source: "logs", Start: "now-1h", Spec: &telescopev1.TailLogsRequest_SavedView{SavedView: "v"}}
	b := &telescopev1.TailLogsRequest{Source: "logs", Spec: &telescopev1.TailLogsRequest_SavedView{SavedView: "v"}}
	c := &telescopev1.TailLogsRequest{Source: "logs", Spec: &telescopev1.TailLogsRequest_SavedView{SavedView: "w"}}
	assert.Equal(t, tailFingerprint(a), tailFingerprint(b))
	assert.NotEqual(t, tailFingerprint(a), tailFingerprint(c))
}

func TestTailMessagesSplitLargeRows(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	ev := querydomain.TailEvent{Columns: []querydomain.Column{{Name: "message"}}}
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := range 8 {
		ev.Rows = append(ev.Rows, datasources.ProjectedRow{Time: base.Add(time.Duration(i) * time.Second), Values: []any{big}})
	}
	out := tailMessages(ev, "new", "old")
	require.Greater(t, len(out), 1)
	total := 0
	for i, m := range out {
		rows := m.GetRows()
		require.NotNil(t, rows)
		assert.Equal(t, i == 0, len(rows.GetColumns()) == 1)
		total += len(rows.GetRows())
		want := "old"
		if i == len(out)-1 {
			want = "new"
		}
		assert.Equal(t, want, m.GetResumeToken())
	}
	assert.Equal(t, 8, total)
}

func TestTailMessagesSkipARowTooLargeForAClient(t *testing.T) {
	ev := querydomain.TailEvent{
		Columns: []querydomain.Column{{Name: "message"}},
		Rows:    []datasources.ProjectedRow{{Time: time.Unix(1, 0).UTC(), Values: []any{strings.Repeat("x", 5<<20)}}},
	}
	out := tailMessages(ev, "new", "")
	require.Len(t, out, 2)
	assert.Len(t, out[0].GetRows().GetColumns(), 1)
	assert.Equal(t, telescopev1.TailGapReason_TAIL_GAP_REASON_BYTES_LIMIT, out[1].GetGap().GetReason())
	assert.Equal(t, int64(1), out[1].GetGap().GetDroppedRows())
	assert.Equal(t, "new", out[1].GetResumeToken())
}

func TestTailMessagesGapAndHeartbeat(t *testing.T) {
	gap := tailMessages(querydomain.TailEvent{Gap: &datasources.TailGap{Reason: datasources.GapBacklog, Dropped: 4}}, "t", "")
	require.Len(t, gap, 1)
	assert.Equal(t, telescopev1.TailGapReason_TAIL_GAP_REASON_BACKLOG, gap[0].GetGap().GetReason())
	assert.Nil(t, gap[0].GetGap().GetStartTime())
	hb := tailMessages(querydomain.TailEvent{Heartbeat: time.Unix(5, 0)}, "t", "")
	require.Len(t, hb, 1)
	assert.NotNil(t, hb[0].GetHeartbeat())
	assert.Equal(t, "t", hb[0].GetResumeToken())
}
