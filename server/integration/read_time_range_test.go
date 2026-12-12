package integration

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
)

func TestReads_ReversedRangeIsRefusedOnEveryEndpoint(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000) })

	now := time.Now()
	ranges := []struct {
		name     string
		from, to any
	}{
		{"absolute", now.UnixMilli(), now.Add(-time.Hour).UnixMilli()},
		{"relative", "now", "now-1h"},
		{"empty", now.UnixMilli(), now.UnixMilli()},
	}
	endpoints := []struct {
		path string
		body map[string]any
	}{
		{"data", map[string]any{"columns": "n", "limit": 10}},
		{"graph-data", map[string]any{"group_by": ""}},
		{"data-and-graph", map[string]any{"columns": "n", "limit": 10, "group_by": ""}},
		{"autocomplete", map[string]any{"column": "n", "value": ""}},
		{"json-keys", map[string]any{"column": "n", "segments": []string{"a"}}},
	}
	for _, rg := range ranges {
		for _, ep := range endpoints {
			t.Run(rg.name+"/"+ep.path, func(t *testing.T) {
				body := map[string]any{"from": rg.from, "to": rg.to}
				for k, v := range ep.body {
					body[k] = v
				}
				env := r.ui(t, ep.path, body)
				assert.False(t, env.Validation.Result, "%+v", env)
				assert.Equal(t, "The start must be before the end.", env.Validation.Columns["from"])
				assert.Equal(t, "null", string(env.Data), "no rows come back")
			})
		}
	}

	assert.Equal(t, 0, r.count(t, `SELECT count(*) FROM guardrail_rate_state WHERE source_id = $1`, r.sourceID),
		"a refused range spends no rate")
	assert.True(t, r.uiData(t, "", "now-30m").Result)
}

func TestReads_WrappingStartIsRefusedUnderAWindowLimit(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.MaxTimeRangeMS = i64ptr(60000) })

	wrapping := time.Now().Add(-2*time.Hour).UnixMilli() + int64(math.Floor(math.Pow(2, 64)/1e6))
	env := r.ui(t, "data", map[string]any{"columns": "n", "limit": 10, "from": wrapping, "to": "now"})
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "Invalid value given. Expect int timestamp or related str", env.Validation.Columns["from"])

	env = r.ui(t, "data", map[string]any{"columns": "n", "limit": 10, "from": strconv.FormatInt(wrapping, 10), "to": "now"})
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "Invalid value given. Expect int timestamp or related str", env.Validation.Columns["from"])

	env = r.uiData(t, "", "now-2h")
	assert.False(t, env.Validation.Result)
	require.Contains(t, env.Validation.Columns, "from")
	assert.Contains(t, env.Validation.Columns["from"], "longer than the 1m allowed")
}

func TestReads_JSONKeysWindowIsLimited(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.MaxTimeRangeMS = i64ptr(60000) })

	env := r.ui(t, "json-keys", map[string]any{"column": "n", "segments": []string{"a"}, "from": "now-2h", "to": "now"})
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "The time range is longer than the 1m allowed on source "+r.sourceSlug+".", env.Validation.Columns["from"])

	assert.True(t, r.ui(t, "json-keys", map[string]any{"column": "n", "segments": []string{"a"}, "from": "now-30s", "to": "now"}).Result)
}

func TestReads_UnreadableWindowSpendsNothing(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000) })

	for _, path := range []string{"autocomplete", "json-keys"} {
		env := r.ui(t, path, map[string]any{"column": "n", "value": "", "segments": []string{"a"}, "from": "yesterday", "to": "now"})
		assert.False(t, env.Validation.Result, path)
		assert.Equal(t, "Invalid value given. Expect int timestamp or related str", env.Validation.Columns["from"], path)
	}
	assert.Equal(t, 0, r.count(t, `SELECT count(*) FROM guardrail_rate_state WHERE source_id = $1`, r.sourceID))
	assert.True(t, r.ui(t, "autocomplete", map[string]any{"column": "n", "value": "", "from": "now-1h", "to": "now"}).Result)
}
