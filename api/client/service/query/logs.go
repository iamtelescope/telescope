package query

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type LogRow struct {
	Time    time.Time
	Columns []*telescopev1.LogColumn
	Values  []any
	Raw     *telescopev1.LogRow
}

func (r LogRow) Get(name string) (any, bool) {
	for i, c := range r.Columns {
		if c.GetName() == name && i < len(r.Values) {
			return r.Values[i], true
		}
	}
	return nil, false
}

func (r LogRow) Map() map[string]any {
	out := make(map[string]any, len(r.Columns))
	for i, c := range r.Columns {
		if i < len(r.Values) {
			out[c.GetName()] = r.Values[i]
		}
	}
	return out
}

type IncompleteError struct {
	Warnings []*telescopev1.QueryWarning
}

func (e *IncompleteError) Error() string {
	parts := make([]string, len(e.Warnings))
	for i, w := range e.Warnings {
		parts[i] = w.GetCode().String() + ": " + w.GetMessage()
	}
	return fmt.Sprintf("telescope: the rows are incomplete (%d warnings): %s", len(e.Warnings), strings.Join(parts, "; "))
}

type LogsOption func(*logsConfig)

type logsConfig struct {
	onWarning func(*telescopev1.QueryWarning)
}

func OnWarning(fn func(*telescopev1.QueryWarning)) LogsOption {
	return func(c *logsConfig) { c.onWarning = fn }
}

func (s *Service) LogsAll(ctx context.Context, req *telescopev1.QueryLogsRequest, opts ...LogsOption) iter.Seq2[LogRow, error] {
	var cfg logsConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	return func(yield func(LogRow, error) bool) {
		r := pager.Request(req)
		var warnings []*telescopev1.QueryWarning
		for {
			page, err := s.Logs(ctx, r)
			if err != nil {
				yield(LogRow{}, err)
				return
			}
			for _, w := range page.GetWarnings() {
				if cfg.onWarning != nil {
					cfg.onWarning(w)
					continue
				}
				warnings = append(warnings, w)
			}
			columns := page.GetColumns()
			for _, raw := range page.GetRows() {
				if !yield(rowOf(columns, raw), nil) {
					return
				}
			}
			next := page.GetNextPageToken()
			if next == "" {
				break
			}
			if next == r.GetPageToken() {
				yield(LogRow{}, pager.ErrStuck)
				return
			}
			r.PageToken = next
		}
		if len(warnings) > 0 {
			yield(LogRow{}, &IncompleteError{Warnings: warnings})
		}
	}
}

func rowOf(columns []*telescopev1.LogColumn, raw *telescopev1.LogRow) LogRow {
	values := make([]any, len(raw.GetValues()))
	for i, v := range raw.GetValues() {
		values[i] = ValueOf(v)
	}
	return LogRow{Time: raw.GetLogTime().AsTime(), Columns: columns, Values: values, Raw: raw}
}

func ValueOf(v *telescopev1.Value) any {
	switch k := v.GetKind().(type) {
	case *telescopev1.Value_StringValue:
		return k.StringValue
	case *telescopev1.Value_BoolValue:
		return k.BoolValue
	case *telescopev1.Value_IntValue:
		return k.IntValue
	case *telescopev1.Value_UintValue:
		return k.UintValue
	case *telescopev1.Value_DoubleValue:
		return k.DoubleValue
	case *telescopev1.Value_BytesValue:
		return k.BytesValue
	case *telescopev1.Value_TimeValue:
		return k.TimeValue.AsTime()
	case *telescopev1.Value_ListValue:
		items := k.ListValue.GetValues()
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = ValueOf(item)
		}
		return out
	case *telescopev1.Value_MapValue:
		entries := k.MapValue.GetValues()
		out := make(map[string]any, len(entries))
		for key, item := range entries {
			out[key] = ValueOf(item)
		}
		return out
	}
	return nil
}
