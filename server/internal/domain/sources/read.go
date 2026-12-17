package sources

import (
	"encoding/json"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type (
	ReadResult     = datasources.ReadResult
	DataAndGraph   = datasources.DataAndGraph
	ReadColumn     = datasources.Column
	ReadRow        = datasources.Row
	StreamFailures = datasources.StreamFailures
	ParsedColumn   = datasources.ParsedColumn
	Histogram      = datasources.Histogram
	Bucket         = datasources.Bucket
	SentQuery      = datasources.SentQuery
	ReadWindow     = datasources.ReadWindow
	ReadInput      = datasources.ReadInput
	TimeRange      = datasources.TimeRange
	Page           = datasources.Page
	Position       = datasources.Position
	Warning        = datasources.Warning
	WarningCode    = datasources.WarningCode
)

func StepOf(fromMilli, toMilli int64) time.Duration {
	r := TimeRange{From: time.UnixMilli(fromMilli), To: time.UnixMilli(toMilli)}
	if fromMilli <= 0 || !datasources.WithinTimeBounds(r.To) || !r.From.Before(r.To) {
		return 0
	}
	return datasources.AutoStep(r)
}

func ParseJSONExact(v any) any {
	return datasources.ParseJSONExact(v)
}

func ParseTimeRange(from, to json.RawMessage, now time.Time) (TimeRange, map[string]string) {
	var r TimeRange
	errs := map[string]string{}
	if !datasources.IsBlankJSON(from) {
		t, err := datasources.ParseTimeValue(from, now)
		if err != nil {
			errs["from"] = err.Error()
		}
		r.From = t
	}
	if !datasources.IsBlankJSON(to) {
		t, err := datasources.ParseTimeValue(to, now)
		if err != nil {
			errs["to"] = err.Error()
		}
		r.To = t
	}
	if len(errs) > 0 {
		return r, errs
	}
	return r, nil
}
