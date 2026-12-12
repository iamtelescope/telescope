package savedviews

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flycols "github.com/iamtelescope/flyql/golang/v2/columns"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type storedData struct {
	Columns        *string           `json:"columns,omitempty"`
	Query          string            `json:"query,omitempty"`
	RawQuery       string            `json:"raw_query,omitempty"`
	From           json.RawMessage   `json:"from,omitempty"`
	To             json.RawMessage   `json:"to,omitempty"`
	TimeZone       string            `json:"timeZone,omitempty"`
	Limit          int               `json:"limit,omitempty"`
	GraphGroupBy   *string           `json:"graph_group_by,omitempty"`
	ShowGraph      *bool             `json:"show_graph,omitempty"`
	ContextColumns map[string]string `json:"context_columns,omitempty"`
}

func encodeData(d Data) (json.RawMessage, error) {
	return json.Marshal(storedData{
		Columns:        d.Columns,
		Query:          d.Query,
		RawQuery:       d.RawQuery,
		From:           EncodeTimePoint(d.From),
		To:             EncodeTimePoint(d.To),
		TimeZone:       d.TimeZone,
		Limit:          d.Limit,
		GraphGroupBy:   d.GraphGroupBy,
		ShowGraph:      d.ShowGraph,
		ContextColumns: d.ContextColumns,
	})
}

func decodeData(raw json.RawMessage) (Data, error) {
	if len(raw) == 0 {
		return Data{}, nil
	}
	var s storedData
	if err := json.Unmarshal(raw, &s); err != nil {
		return Data{}, fmt.Errorf("savedviews: decode data: %w", err)
	}
	from, err := DecodeTimePoint(s.From)
	if err != nil {
		return Data{}, err
	}
	to, err := DecodeTimePoint(s.To)
	if err != nil {
		return Data{}, err
	}
	return Data{
		Columns:        s.Columns,
		Query:          s.Query,
		RawQuery:       s.RawQuery,
		From:           from,
		To:             to,
		TimeZone:       s.TimeZone,
		Limit:          s.Limit,
		GraphGroupBy:   s.GraphGroupBy,
		ShowGraph:      s.ShowGraph,
		ContextColumns: s.ContextColumns,
	}, nil
}

func EncodeTimePoint(p TimePoint) json.RawMessage {
	switch {
	case p.Relative != "":
		raw, _ := json.Marshal(p.Relative)
		return raw
	case p.Absolute != nil:
		raw, _ := json.Marshal(p.Absolute.UnixMilli())
		return raw
	}
	return nil
}

func DecodeTimePoint(raw json.RawMessage) (TimePoint, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return TimePoint{}, nil
	}
	var ms int64
	if err := json.Unmarshal(raw, &ms); err == nil {
		return At(time.UnixMilli(ms)), nil
	}
	var rel string
	if err := json.Unmarshal(raw, &rel); err != nil {
		return TimePoint{}, fmt.Errorf("savedviews: time must be a number of milliseconds or a string")
	}
	return TimePoint{Relative: rel}, nil
}

func validateData(d Data, errs FieldErrors) {
	if d.Columns != nil && strings.TrimSpace(*d.Columns) != "" {
		if _, err := flycols.Parse(*d.Columns, flycols.Capabilities{Transformers: true, Renderers: true}); err != nil {
			errs["data.columns"] = err.Error()
		}
	}
	if strings.TrimSpace(d.Query) != "" {
		if _, err := flyql.Parse(d.Query); err != nil {
			errs["data.query"] = err.Error()
		}
	}
	if d.TimeZone != "" {
		if _, err := time.LoadLocation(d.TimeZone); err != nil {
			errs["data.timeZone"] = fmt.Sprintf("Unknown time zone %q.", d.TimeZone)
		}
	}
	for field, p := range map[string]TimePoint{"data.from": d.From, "data.to": d.To} {
		switch {
		case p.Relative != "" && !datasources.RelativeTimeRe.MatchString(p.Relative):
			errs[field] = relativeTimeMessage
		case p.Absolute != nil && !datasources.WithinTimeBounds(*p.Absolute):
			errs[field] = datasources.ErrTimeBounds
		}
	}
	if d.Limit < 0 {
		errs["data.limit"] = "Ensure this value is greater than or equal to 0."
	}
}

const relativeTimeMessage = `Expected an absolute time, "now", or "now-N" with a unit of d, h, m or s, for example "now-15m".`

var viewCheckFields = map[string]string{
	datasources.FieldQuery:   "data.query",
	datasources.FieldColumns: "data.columns",
	datasources.FieldGroupBy: "data.graph_group_by",
}

func checkAgainstSource(kind string, columns json.RawMessage, d Data, before *Data) FieldErrors {
	ds, err := datasources.Get(kind)
	if err != nil {
		return nil
	}
	in := datasources.QueryCheck{}
	if before == nil || d.Query != before.Query {
		in.Query = d.Query
	}
	if d.Columns != nil && (before == nil || before.Columns == nil || *d.Columns != *before.Columns) {
		in.Columns = *d.Columns
	}
	if d.GraphGroupBy != nil && (before == nil || before.GraphGroupBy == nil || *d.GraphGroupBy != *before.GraphGroupBy) {
		in.GroupBy = strings.TrimSpace(*d.GraphGroupBy)
	}
	errs := FieldErrors{}
	for _, diag := range datasources.Errors(datasources.Diagnose(ds, datasources.SourceContext{Kind: kind, Columns: columns}, in)) {
		field, ok := viewCheckFields[diag.Field]
		if !ok {
			field = "data"
		}
		if prev := errs[field]; prev != "" {
			errs[field] = prev + " " + diag.Message
		} else {
			errs[field] = diag.Message
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}
