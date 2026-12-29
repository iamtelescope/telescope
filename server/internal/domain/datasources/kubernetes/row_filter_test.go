package kubernetes

import (
	"testing"
	"time"

	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

func TestRowFilter_NarrowsTheStreams(t *testing.T) {
	streams := []store.K8sPodContainer{{Namespace: "team-a", Pod: "api"}, {Namespace: "team-b", Pod: "api"}}
	root, _, err := datasources.RowCondition("namespace = 'team-a'", "namespace = 'team-b' or body = 'x'")
	require.NoError(t, err)
	got := narrowStreams(streams, streamCondition(root))
	require.Len(t, got, 1)
	assert.Equal(t, "team-a", got[0].Namespace)
}

func TestRowFilter_LiveStream(t *testing.T) {
	keeps := func(query, message string) bool {
		root, _, err := datasources.RowCondition("body ~ '^a'", query)
		require.NoError(t, err)
		start := datasources.StreamCursor{Time: time.Unix(1, 0)}
		tracker := datasources.CursorTracker{Cursor: start}
		_, ok := (&follow{root: root}).row("2026-01-01T00:00:00Z "+message, store.K8sPodContainer{Pod: "api"}, nil, nil,
			datasources.NewCursorFilter(start), &tracker, flymatcher.NewEvaluator())
		return ok
	}
	assert.True(t, keeps("", "a one"))
	assert.False(t, keeps("", "b one"))
	assert.True(t, keeps("body ~ 'one'", "a one"))
	assert.False(t, keeps("body ~ 'one'", "b one"))
	assert.False(t, keeps("body ~ 'two'", "a one"))
}
