package sources

import (
	"fmt"
	"sort"
	"time"

	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type explorerData struct {
	Columns []sourcesdomain.ParsedColumn `json:"columns"`
	Rows    []map[string]any             `json:"rows"`
	Message *string                      `json:"message"`
}

type explorerDataAndGraph struct {
	explorerData
	Graph  explorerGraph   `json:"graph"`
	Facets *explorerFacets `json:"facets,omitempty"`
}

type explorerGraph struct {
	Timestamps []int64            `json:"timestamps"`
	Data       map[string][]int64 `json:"data"`
	Total      int64              `json:"total"`
}

func explorerGraphView(h sourcesdomain.Histogram, r sourcesdomain.TimeRange) explorerGraph {
	unique := map[int64]struct{}{r.From.UnixMilli(): {}, r.To.UnixMilli(): {}}
	byGroup := map[string]map[int64]int64{}
	for _, b := range h.Buckets {
		name := "Rows"
		if h.Grouped {
			switch {
			case b.Other:
				name = "__others__"
			case b.Group != nil:
				name = *b.Group
			default:
				name = "__none__"
			}
		}
		ms := b.Time.UnixMilli()
		unique[ms] = struct{}{}
		if byGroup[name] == nil {
			byGroup[name] = map[int64]int64{}
		}
		byGroup[name][ms] += b.Count
	}
	timestamps := make([]int64, 0, len(unique))
	for ms := range unique {
		timestamps = append(timestamps, ms)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	data := make(map[string][]int64, len(byGroup))
	for name, counts := range byGroup {
		series := make([]int64, len(timestamps))
		for i, ms := range timestamps {
			series[i] = counts[ms]
		}
		data[name] = series
	}
	return explorerGraph{Timestamps: timestamps, Data: data, Total: h.Total}
}

func explorerView(r sourcesdomain.ReadResult) explorerData {
	columns := r.QueryColumns
	if columns == nil {
		columns = []sourcesdomain.ParsedColumn{}
	}
	severityIdx := -1
	if r.SeverityColumn != "" {
		severityIdx = r.ColumnIndex(r.SeverityColumn)
	}
	rows := make([]map[string]any, len(r.Rows))
	for i, row := range r.Rows {
		severity := ""
		if severityIdx >= 0 && severityIdx < len(row.Values) && row.Values[severityIdx] != nil {
			severity = fmt.Sprintf("%v", row.Values[severityIdx])
		}
		data := make(map[string]any, len(r.Columns))
		for j, col := range r.Columns {
			var v any
			if j < len(row.Values) {
				v = row.Values[j]
			}
			if col.JSONString {
				v = sourcesdomain.ParseJSONExact(v)
			}
			data[col.Name] = v
		}
		rows[i] = map[string]any{
			"time":     timeBlock(row.Time),
			"severity": severity,
			"data":     data,
		}
	}
	return explorerData{Columns: columns, Rows: rows, Message: explorerMessage(r)}
}

func timeBlock(t time.Time) map[string]any {
	if t.IsZero() {
		return map[string]any{
			"unixtime":     int64(0),
			"datetime":     "",
			"microseconds": "000000",
		}
	}
	utc := t.UTC()
	return map[string]any{
		"unixtime":     utc.UnixMilli(),
		"datetime":     utc.Format("2006-01-02 15:04:05"),
		"microseconds": fmt.Sprintf("%06d", utc.Nanosecond()/1000),
	}
}

func explorerMessage(r sourcesdomain.ReadResult) *string {
	msg := r.Failures.Message()
	if r.Matched > len(r.Rows) {
		limited := fmt.Sprintf("Displaying limited results: Only %d out of %d matching entries are shown.", len(r.Rows), r.Matched)
		if msg == "" {
			msg = limited
		} else {
			msg += " " + limited
		}
	}
	if r.Cut {
		cut := fmt.Sprintf("Only %d rows are shown: the answer reached the size limit of %d MB. Narrow the time range or choose fewer columns.", len(r.Rows), sourcesdomain.MaxReadBytes>>20)
		if msg == "" {
			msg = cut
		} else {
			msg += " " + cut
		}
	}
	if msg == "" {
		return nil
	}
	return &msg
}
