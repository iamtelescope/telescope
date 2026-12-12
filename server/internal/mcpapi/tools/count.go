package tools

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/model"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	"github.com/iamtelescope/telescope/internal/mcpapi"
)

const (
	defaultCountGroups = 20
	maxCountGroups     = 100
	maxCountIntervals  = 100
)

var countFieldNames = map[string]string{"from": "start", "to": "end", "spec": "query", "step": "interval", "max_groups": "max_groups"}

type countLogsIn struct {
	Source         string            `json:"source" jsonschema:"the slug of the source"`
	Query          string            `json:"query,omitempty" jsonschema:"a FlyQL filter over the columns of the source; every row when it is not given"`
	RawQuery       string            `json:"raw_query,omitempty" jsonschema:"a raw SQL condition in the language of the data source, in place of query"`
	SavedView      string            `json:"saved_view,omitempty" jsonschema:"the slug of a saved view whose query and time range to use, in place of query"`
	Start          string            `json:"start,omitempty" jsonschema:"the start of the time range: now-15m, now-1h, now-7d, or an RFC 3339 time; now-5m by default"`
	End            string            `json:"end,omitempty" jsonschema:"the end of the time range: now, or an RFC 3339 time; now by default"`
	ContextColumns map[string]string `json:"context_columns,omitempty" jsonschema:"what part of the source to read, by the names in context_columns of get_source; a source without them takes none"`
	GroupBy        string            `json:"group_by,omitempty" jsonschema:"a column to count each value of. Only the severity column and the columns that get_source shows with group_by: true are allowed."`
	MaxGroups      int               `json:"max_groups,omitempty" jsonschema:"how many of the most frequent values to return with group_by: 20 by default, 100 at most; the rest are counted together in others"`
	OverTime       bool              `json:"over_time,omitempty" jsonschema:"true to count each interval of time, to see when the rows came"`
	Interval       string            `json:"interval,omitempty" jsonschema:"the length of an interval with over_time, for example 1m or 1h; chosen by the server when it is not given. The answer has at most 100 intervals: a shorter interval is made longer, and the answer says so."`
}

type countGroupOut struct {
	Value  *string `json:"value"`
	Count  int64   `json:"count"`
	Counts []int64 `json:"counts,omitempty"`
}

type countOthersOut struct {
	Count  int64   `json:"count"`
	Counts []int64 `json:"counts,omitempty"`
}

type countLogsOut struct {
	Source      string          `json:"source"`
	TimeRange   windowOut       `json:"time_range"`
	ServerTime  string          `json:"server_time"`
	Total       int64           `json:"total"`
	GroupBy     string          `json:"group_by,omitempty"`
	GroupByType string          `json:"group_by_type,omitempty"`
	Interval    string          `json:"interval,omitempty"`
	Times       []string        `json:"times,omitempty"`
	Counts      []int64         `json:"counts,omitempty"`
	Groups      []countGroupOut `json:"groups,omitempty"`
	Others      *countOthersOut `json:"others,omitempty"`
	EmptyReason string          `json:"empty_reason,omitempty"`
	Notes       []string        `json:"notes,omitempty"`
	Link        string          `json:"link,omitempty"`
}

func sum(counts []int64) int64 {
	var total int64
	for _, c := range counts {
		total += c
	}
	return total
}

func (d Deps) countLink(in countLogsIn, window querydomain.TimeRange) string {
	base := strings.TrimRight(d.PublicURL, "/")
	if base == "" || in.RawQuery != "" {
		return ""
	}
	q := url.Values{}
	if in.SavedView != "" {
		q.Set("view", in.SavedView)
	} else if in.Query != "" {
		q.Set("query", in.Query)
	}
	if in.GroupBy != "" {
		q.Set("graph_group_by", in.GroupBy)
	}
	for k, v := range in.ContextColumns {
		q.Set("ctx_"+k, v)
	}
	q.Set("from", strconv.FormatInt(window.From.UnixMilli(), 10))
	q.Set("to", strconv.FormatInt(window.To.UnixMilli(), 10))
	return shortLink(base + "/explore/logs/" + url.PathEscape(in.Source) + "?" + q.Encode())
}

func (d Deps) countLogs(ctx context.Context, caller model.Principal, in countLogsIn) (string, error) {
	if in.SavedView != "" && (in.Query != "" || in.RawQuery != "") {
		return "", mcpapi.Refuse("Give saved_view or a query, not the two.")
	}
	if in.SavedView != "" && len(in.ContextColumns) > 0 {
		return "", mcpapi.Refuse("A saved view has its own context columns. Give saved_view or context_columns, not the two.")
	}
	if in.Query != "" && in.RawQuery != "" {
		return "", mcpapi.Refuse("Give query or raw_query, not the two.")
	}
	if in.MaxGroups != 0 && in.GroupBy == "" {
		return "", mcpapi.Refuse("The argument max_groups works only with group_by.")
	}
	if in.Interval != "" && !in.OverTime {
		return "", mcpapi.Refuse("The argument interval works only with over_time.")
	}
	groups := in.MaxGroups
	switch {
	case groups < 0:
		return "", mcpapi.Refuse("The argument max_groups must not be negative.")
	case groups == 0:
		groups = defaultCountGroups
	case groups > maxCountGroups:
		return "", mcpapi.Refuse("The argument max_groups must be at most %d.", maxCountGroups)
	}
	var asked time.Duration
	if in.Interval != "" {
		step, err := time.ParseDuration(in.Interval)
		if err != nil || step <= 0 {
			return "", mcpapi.Refuse("The argument interval must be a length of time such as 30s, 5m or 1h.")
		}
		asked = step
	}

	groupBy := in.GroupBy
	req := querydomain.HistogramRequest{
		Source: in.Source, SavedView: in.SavedView, Start: in.Start, End: in.End,
		GroupColumn: &groupBy, Step: asked, WholeWindow: !in.OverTime, MaxBuckets: maxCountIntervals,
	}
	if in.GroupBy != "" {
		req.MaxGroups = &groups
	}
	if in.SavedView == "" {
		req.Query = &querydomain.HistogramQuery{Query: in.Query, RawQuery: in.RawQuery, ContextColumns: in.ContextColumns}
	}
	h, fieldErrs, err := d.Query.ReadHistogram(ctx, caller, req)
	if err != nil {
		return "", refuseQuery(err)
	}
	if len(fieldErrs) > 0 {
		return "", refuseFields(fieldErrs, countFieldNames)
	}

	out := countLogsOut{
		Source:     in.Source,
		TimeRange:  windowOut{Start: timeText(h.Window.From), End: timeText(h.Window.To)},
		ServerTime: timeText(time.Now()),
		Total:      h.Total,
		GroupBy:    in.GroupBy,
		Link:       d.countLink(in, h.Window),
	}
	if in.OverTime {
		out.Interval = durationText(h.Step)
		out.Times = make([]string, len(h.Times))
		for i, t := range h.Times {
			out.Times[i] = t.UTC().Format(time.RFC3339Nano)
		}
		if asked != 0 && h.Step != asked {
			out.Notes = append(out.Notes, fmt.Sprintf(
				"The interval %s gives more than %d intervals in this time range, so the interval is %s.",
				durationText(asked), maxCountIntervals, durationText(h.Step)))
		}
	}
	if in.GroupBy != "" {
		out.GroupByType = h.GroupType
	}
	cutter := &cellCutter{}
	for _, sr := range h.Series {
		counts := sr.Counts
		total := sum(counts)
		if !in.OverTime {
			counts = nil
		}
		switch {
		case !h.Grouped:
			out.Counts = counts
		case sr.Others:
			out.Others = &countOthersOut{Count: total, Counts: counts}
		default:
			value := sr.Group
			if value != nil {
				cut := cutter.text(strings.ToValidUTF8(*value, "\uFFFD"))
				value = &cut
			}
			out.Groups = append(out.Groups, countGroupOut{Value: value, Count: total, Counts: counts})
		}
	}
	sort.SliceStable(out.Groups, func(i, j int) bool { return out.Groups[i].Count > out.Groups[j].Count })
	if h.Grouped && out.Groups == nil {
		out.Groups = []countGroupOut{}
	}
	if out.Others != nil {
		out.Notes = append(out.Notes, fmt.Sprintf(
			"The column has more than %d values in this time range. The %d most frequent are in groups; others counts the rows of the rest.",
			len(out.Groups), len(out.Groups)))
	}
	for _, w := range h.Warnings {
		out.Notes = append(out.Notes, w.Message)
	}
	if h.Total == 0 {
		reason, note := emptyReason(in.SavedView != "" || in.Query != "" || in.RawQuery != "", h.Warnings, func() (probe, map[string]string, error) {
			none := ""
			check := req
			check.NoFilter, check.Window = true, &h.Window
			check.GroupColumn, check.MaxGroups = &none, nil
			check.WholeWindow, check.Step, check.MaxBuckets = true, 0, 0
			res, fieldErrs, err := d.Query.ReadHistogram(ctx, caller, check)
			return probe{found: res.Total > 0, warnings: res.Warnings}, fieldErrs, err
		})
		out.EmptyReason = reason
		out.Notes = append(out.Notes, note)
	}
	mcpapi.Record(ctx,
		slog.String("source", in.Source), slog.Int64("rows", h.Total), slog.String("group_by", in.GroupBy),
		slog.Bool("over_time", in.OverTime), slog.Bool("raw_query", in.RawQuery != ""), slog.Bool("saved_view", in.SavedView != ""))
	return asJSON(out)
}
