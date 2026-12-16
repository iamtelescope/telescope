package datasources

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stoppedFake struct {
	DataSource
	res   ReadResult
	reads int
}

func (f *stoppedFake) FetchData(context.Context, SourceContext, json.RawMessage, ReadInput) (ReadResult, FieldErrors, error) {
	f.reads++
	return f.res, nil, nil
}

func TestReadPage_GoesOnFromWhereTheTimeRanOut(t *testing.T) {
	window := TimeRange{From: time.Unix(1000, 0).UTC(), To: time.Unix(9000, 0).UTC()}
	stopped := time.Unix(5000, 0).UTC()
	ds := &stoppedFake{res: ReadResult{
		Columns:      []Column{{Name: "id", Type: "String"}},
		QueryColumns: []ParsedColumn{{Name: "id", RootName: "id", Type: "String", Segments: []string{"id"}}},
		Rows:         []Row{{Time: time.Unix(8000, 0).UTC(), Values: []any{"a"}}},
		StoppedAt:    stopped,
	}}
	page, fe, err := ReadPage(context.Background(), ds, SourceContext{}, nil, ReadInput{Columns: "id", Range: window}, 10)
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Len(t, page.Rows, 1)
	require.NotNil(t, page.Next)
	assert.Equal(t, stopped, page.Next.Before)
	assert.Equal(t, stopped, page.StoppedAt)
	assert.Equal(t, 1, ds.reads, "every window above is whole, so no row is read again")
}
