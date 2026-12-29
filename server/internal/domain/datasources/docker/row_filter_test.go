package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func fakeDaemon(t *testing.T, at time.Time, lines ...string) json.RawMessage {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.45")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"Id":"c1","Names":["/api"],"State":"running"}]`)
		case strings.HasSuffix(r.URL.Path, "/containers/c1/json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"Id":"c1","Config":{"Tty":true}}`)
		case strings.HasSuffix(r.URL.Path, "/containers/c1/logs"):
			for i, line := range lines {
				_, _ = fmt.Fprintf(w, "%s %s\n", at.Add(time.Duration(i)*time.Millisecond).UTC().Format(time.RFC3339Nano), line)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return json.RawMessage(`{"address":"tcp://` + strings.TrimPrefix(srv.URL, "http://") + `"}`)
}

func bodies(res datasources.ReadResult) []string {
	out := []string{}
	for _, row := range res.Rows {
		for i, col := range res.Columns {
			if col.Name == "body" {
				out = append(out, fmt.Sprint(row.Values[i]))
			}
		}
	}
	return out
}

type sinkRows struct {
	mu   sync.Mutex
	rows []string
	got  chan struct{}
}

func (s *sinkRows) Rows(_ context.Context, stream string, res datasources.ReadResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, bodies(res)...)
	if stream != "" {
		close(s.got)
	}
	return nil
}

func (s *sinkRows) Gap(context.Context, datasources.TailGap) error { return nil }

func TestRowFilter_ReadsAndTheLiveStream(t *testing.T) {
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	conn := fakeDaemon(t, at, "a one", "b one", "a two")
	src := datasources.SourceContext{RowFilter: "body ~ '^a'"}
	in := datasources.ReadInput{Columns: "body", Limit: 10, FacetColumns: []string{"body"},
		Range: datasources.TimeRange{From: at.Add(-time.Second), To: at.Add(time.Second)}}
	for query, want := range map[string][]string{
		"":                            {"a two", "a one"},
		"body ~ 'one'":                {"a one"},
		"body ~ 'one' or body ~ '^b'": {"a one"},
		"body = 'b one'":              {},
	} {
		in.Query = query
		res, fe, err := (&fetcher{}).FetchDataAndGraph(t.Context(), src, conn, in)
		require.NoError(t, err)
		require.Nil(t, fe)
		assert.Equal(t, want, bodies(res.Read), query)
		assert.EqualValues(t, len(want), res.Graph.Total, query)
		assert.EqualValues(t, len(want), res.Facets.Total, query)
	}

	in.Query = ""
	_, fe, err := (&fetcher{}).FetchData(t.Context(), datasources.SourceContext{RowFilter: "body = 'a"}, conn, in)
	assert.Nil(t, fe)
	assert.ErrorContains(t, err, "Row filter")

	sink := &sinkRows{got: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := (&fetcher{}).Follow(ctx, src, conn, datasources.FollowInput{Columns: "body", Start: at.Add(-time.Second)}, sink)
		done <- err
	}()
	select {
	case <-sink.got:
	case <-ctx.Done():
	}
	cancel()
	require.NoError(t, <-done)
	assert.Equal(t, []string{"a one", "a two"}, sink.rows)
}
