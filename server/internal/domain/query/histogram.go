package query

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type HistogramQuery struct {
	Query          string
	RawQuery       string
	ContextColumns map[string]string
}

type HistogramRequest struct {
	Source      string
	Query       *HistogramQuery
	SavedView   string
	Start       string
	End         string
	GroupColumn *string
	Step        time.Duration
	WholeWindow bool
	MaxGroups   *int
	Window      *datasources.TimeRange
	NoFilter    bool
	MaxBuckets  int
}

type Histogram struct {
	Window   datasources.TimeRange
	Step     time.Duration
	Times    []time.Time
	Grouped  bool
	Series   []Series
	Total    int64
	Warnings []Warning

	GroupType string
}

type Series struct {
	Group  *string
	Others bool
	Counts []int64
}

func (svc *service) ReadHistogram(ctx context.Context, u model.Principal, req HistogramRequest) (Histogram, map[string]string, error) {
	sr := specRequest{source: req.Source, savedView: req.SavedView, start: req.Start, end: req.End}
	if req.Query != nil {
		sr.query = &LogQuery{Query: req.Query.Query, RawQuery: req.Query.RawQuery, ContextColumns: req.Query.ContextColumns}
	}
	sp, inputErrs, err := svc.resolveSpec(ctx, u, sr)
	if err != nil {
		return Histogram{}, nil, err
	}
	var window datasources.TimeRange
	var windowErrs map[string]string
	if req.Window != nil {
		window = *req.Window
	} else {
		window, windowErrs = svc.firstWindow(sp)
	}
	inputErrs = merge(inputErrs, windowErrs)
	if req.NoFilter {
		sp.query, sp.rawQuery = "", ""
	}

	groupBy := ""
	switch {
	case req.GroupColumn != nil:
		groupBy = strings.TrimSpace(*req.GroupColumn)
	case sp.groupBy != nil:
		groupBy = strings.TrimSpace(*sp.groupBy)
	}

	step := req.Step
	switch {
	case req.WholeWindow && step != 0:
		inputErrs = merge(inputErrs, map[string]string{"step": "Leave the step empty when the whole window is one interval."})
	case req.WholeWindow && windowErrs == nil:
		step = window.To.Sub(window.From)
	case windowErrs == nil:
		if step == 0 {
			step = datasources.AutoStep(window)
		}
		if req.MaxBuckets > 0 {
			step = datasources.FitStep(window, step, req.MaxBuckets)
		}
		if msg := datasources.ValidateStep(window, step); msg != "" {
			inputErrs = merge(inputErrs, map[string]string{"step": msg})
		}
	}
	maxGroups := 0
	if req.MaxGroups != nil {
		maxGroups = *req.MaxGroups
		if maxGroups < 1 || maxGroups > datasources.MaxHistogramGroups {
			inputErrs = merge(inputErrs, map[string]string{"max_groups": fmt.Sprintf("Set a number from 1 to %d.", datasources.MaxHistogramGroups)})
		}
	}

	h, fe, err := svc.sources.ReadHistogram(ctx, u, req.Source, sourcesdomain.HistogramRequest{
		Input: datasources.ReadInput{
			Query:          sp.query,
			RawQuery:       sp.rawQuery,
			Range:          window,
			GroupBy:        groupBy,
			Step:           step,
			WholeWindow:    req.WholeWindow,
			MaxGroups:      maxGroups,
			ContextColumns: contextColumns(sp.contextColumns),
		},
		InputErrs: inputErrs,
	})
	if err != nil || fe != nil {
		return Histogram{}, fe, err
	}
	out := Dense(h, window, step, req.WholeWindow)
	out.Window = window
	out.GroupType = h.GroupType
	if msg := h.Failures.Message(); msg != "" {
		out.Warnings = []Warning{{Code: WarningStreamsFailed, Message: msg}}
	}
	return out, nil, nil
}

func Dense(h datasources.Histogram, window datasources.TimeRange, step time.Duration, whole bool) Histogram {
	times := datasources.BucketTimes(window, step)
	if whole {
		times = []time.Time{window.From.UTC()}
	}
	index := make(map[int64]int, len(times))
	for i, t := range times {
		index[t.UnixMilli()] = i
	}
	out := Histogram{Step: step, Times: times, Grouped: h.Grouped, Series: []Series{}}
	if !h.Grouped {
		out.Series = append(out.Series, Series{Counts: make([]int64, len(times))})
	}
	byGroup := map[string]int{}
	nullSeries, otherSeries := -1, -1
	for _, b := range h.Buckets {
		at := b.Time
		if !whole {
			at = datasources.BucketStart(b.Time, step)
		}
		i, ok := index[at.UnixMilli()]
		if !ok {
			continue
		}
		s := 0
		switch {
		case h.Grouped && b.Other:
			if otherSeries < 0 {
				otherSeries = len(out.Series)
				out.Series = append(out.Series, Series{Others: true, Counts: make([]int64, len(times))})
			}
			s = otherSeries
		case h.Grouped:
			s = seriesIndex(&out, b.Group, byGroup, &nullSeries, len(times))
		}
		out.Series[s].Counts[i] += b.Count
		out.Total += b.Count
	}
	if h.Grouped {
		sortSeries(out.Series)
	}
	return out
}

func seriesIndex(out *Histogram, group *string, byGroup map[string]int, nullSeries *int, n int) int {
	if group == nil {
		if *nullSeries < 0 {
			*nullSeries = len(out.Series)
			out.Series = append(out.Series, Series{Counts: make([]int64, n)})
		}
		return *nullSeries
	}
	if i, ok := byGroup[*group]; ok {
		return i
	}
	g := *group
	byGroup[g] = len(out.Series)
	out.Series = append(out.Series, Series{Group: &g, Counts: make([]int64, n)})
	return byGroup[g]
}

func sortSeries(s []Series) {
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].Others != s[j].Others {
			return s[j].Others
		}
		return datasources.GroupLess(s[i].Group, s[j].Group)
	})
}
