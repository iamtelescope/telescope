package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type windowsFake struct {
	DataSource
	groupErr error
}

func (f *windowsFake) read(ctx context.Context, in ReadInput) (ReadResult, error) {
	var res ReadResult
	err := RecordWindow(ctx, in, &res, in.Range, func(context.Context, TimeRange) error {
		group := in.Range.To.Sub(in.Range.From) == time.Nanosecond
		if group && f.groupErr != nil {
			return f.groupErr
		}
		at := time.Unix(8000, 0).UTC()
		res.Rows = append(res.Rows, Row{Time: at}, Row{Time: at})
		if group {
			res.Rows = append(res.Rows, Row{Time: at})
		}
		return nil
	})
	return res, err
}

func (f *windowsFake) FetchData(ctx context.Context, _ SourceContext, _ json.RawMessage, in ReadInput) (ReadResult, FieldErrors, error) {
	res, err := f.read(ctx, in)
	return res, nil, err
}

func (f *windowsFake) FetchDataAndGraph(ctx context.Context, _ SourceContext, _ json.RawMessage, in ReadInput) (DataAndGraph, FieldErrors, error) {
	res, err := f.read(ctx, in)
	return DataAndGraph{Read: res}, nil, err
}

func TestFirstPage_ReportsTheReadOfTheLastTime(t *testing.T) {
	in := ReadInput{Range: TimeRange{From: time.Unix(1000, 0).UTC(), To: time.Unix(9000, 0).UTC()}, Limit: 2}
	reads := map[string]func(DataSource) (ReadResult, error){
		"rows": func(ds DataSource) (ReadResult, error) {
			res, _, err := ReadFirstPage(context.Background(), ds, SourceContext{}, nil, in)
			return res, err
		},
		"rows and graph": func(ds DataSource) (ReadResult, error) {
			res, _, err := ReadFirstPageAndGraph(context.Background(), ds, SourceContext{}, nil, in)
			return res.Read, err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			res, err := read(&windowsFake{})
			require.NoError(t, err)
			assert.Len(t, res.Rows, 3)
			require.Len(t, res.Windows, 2)
			assert.Equal(t, in.Range, res.Windows[0].Range)
			assert.Equal(t, time.Unix(8000, 0).UTC(), res.Windows[1].Range.From)
			assert.Equal(t, 3, res.Windows[1].Rows)

			failure := errors.New("too slow")
			res, err = read(&windowsFake{groupErr: failure})
			require.ErrorIs(t, err, failure)
			require.Len(t, res.Windows, 2)
			assert.False(t, res.Windows[0].Failed)
			assert.True(t, res.Windows[1].Failed)
		})
	}
}
