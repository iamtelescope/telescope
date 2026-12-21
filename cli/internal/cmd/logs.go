package cmd

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/iamtelescope/telescope/api/client"
	"github.com/iamtelescope/telescope/api/client/service/query"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/manifest"
	"github.com/iamtelescope/telescope/cli/internal/output"
)

const (
	humanLogLimit = 100
	agentLogLimit = 50
	maxQueryBytes = 1 << 20
)

type logQuery struct {
	query   string
	raw     string
	columns string
	view    string
	scope   []string
	win     window
	stdin   map[string]string
}

func (l *logQuery) flags(c *cobra.Command, raw, columns, end bool) {
	fs := c.Flags()
	fs.StringVarP(&l.query, "query", "q", "", "FlyQL filter, such as 'level = \"error\" and message ~ \"timeout\"'; @FILE reads it from a file, - from stdin")
	if raw {
		fs.StringVar(&l.raw, "raw", "", "Raw filter in the language of the source, ANDed with --query (needs raw_query); @FILE reads it from a file, - from stdin")
	}
	if columns {
		fs.StringVar(&l.columns, "columns", "", "FlyQL columns expression, such as 'time, level, body|firstline as line' (default: the columns of the source)")
	}
	fs.StringVar(&l.view, "view", "", "Read as this saved view of the source: its query, columns, scope and window")
	fs.StringArrayVar(&l.scope, "scope", nil, "A context column of the source, KEY=VALUE: a scope field, or scope and containers_flyql_filter of Kubernetes; repeat the flag for more")
	l.win.flags(c, end)
}

func (l *logQuery) context() (map[string]string, error) {
	if len(l.scope) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, item := range l.scope {
		key, value, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, errs.Usage(fmt.Sprintf("--scope %q is not KEY=VALUE.", item))
		}
		out[strings.TrimSpace(key)] = value
	}
	return out, nil
}

func (l *logQuery) usesView(cmd *cobra.Command) (bool, error) {
	if l.view == "" {
		return false, nil
	}
	for _, f := range []string{"query", "raw", "columns", "scope"} {
		if cmd.Flags().Changed(f) {
			return true, errs.Usage(fmt.Sprintf("--view takes the query, columns and scope of the saved view; --%s cannot be added to it.", f))
		}
	}
	return true, nil
}

type queryText struct {
	flag  string
	value *string
}

func (s *State) queryTexts(texts ...queryText) (map[string]string, error) {
	var stdin map[string]string
	for _, t := range texts {
		switch {
		case *t.value == "-":
			if stdin != nil {
				return nil, errs.Usage("Only one flag can read from stdin.")
			}
			raw, err := io.ReadAll(io.LimitReader(s.Env.In, maxQueryBytes+1))
			if err != nil {
				return nil, errs.Usage("Cannot read the query from stdin: " + err.Error())
			}
			if len(raw) > maxQueryBytes {
				return nil, errs.Usage(fmt.Sprintf("stdin holds more than %d bytes; a query is at most that.", maxQueryBytes))
			}
			*t.value = strings.TrimSpace(string(raw))
			stdin = map[string]string{t.flag: *t.value}
		case strings.HasPrefix(*t.value, "@"):
			raw, err := manifest.ReadFile((*t.value)[1:], maxQueryBytes)
			if err != nil {
				return nil, errs.Usage("Cannot read the query: " + err.Error())
			}
			*t.value = strings.TrimSpace(string(raw))
		}
	}
	return stdin, nil
}

func withStdinValues(argv []string, values map[string]string) []string {
	out := slices.Clone(argv)
	for i := 0; i < len(out); i++ {
		name, value, inline := strings.Cut(strings.TrimLeft(out[i], "-"), "=")
		if name == "q" {
			name = "query"
		}
		v, ok := values[name]
		if !ok || !strings.HasPrefix(out[i], "-") {
			continue
		}
		switch {
		case inline && value == "-":
			out[i] = "--" + name + "=" + v
		case !inline && i+1 < len(out) && out[i+1] == "-":
			out[i+1] = v
			i++
		}
	}
	return out
}

func (l *logQuery) texts(s *State) error {
	stdin, err := s.queryTexts(queryText{"query", &l.query}, queryText{"raw", &l.raw})
	l.stdin = stdin
	return err
}

func (l *logQuery) logQuery(s *State, cmd *cobra.Command) (*telescopev1.LogQuery, error) {
	if err := l.texts(s); err != nil {
		return nil, err
	}
	ctx, err := l.context()
	if err != nil {
		return nil, err
	}
	q := &telescopev1.LogQuery{Query: l.query, RawQuery: l.raw, ContextColumns: ctx}
	if cmd.Flags().Changed("columns") {
		q.Columns = proto.String(l.columns)
	}
	return q, nil
}

func (l *logQuery) histogramQuery(s *State) (*telescopev1.HistogramQuery, error) {
	if err := l.texts(s); err != nil {
		return nil, err
	}
	ctx, err := l.context()
	if err != nil {
		return nil, err
	}
	return &telescopev1.HistogramQuery{Query: l.query, RawQuery: l.raw, ContextColumns: ctx}, nil
}

func (s *State) explicitFormat(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("output") || s.flags.jq != "" || s.flags.fields != ""
}

func (s *State) wantsData(cmd *cobra.Command) bool {
	if s.flags.jq != "" || s.flags.fields != "" {
		return true
	}
	if cmd.Flags().Changed("output") {
		f := s.printer.Opts.Format
		return f != output.FormatTable && f != output.FormatWide
	}
	return s.Agent.Agent
}

func (s *State) humanLines(cmd *cobra.Command) bool {
	return !s.explicitFormat(cmd) && !s.Agent.Agent
}

func (s *State) logLimit() int {
	if s.Agent.Agent {
		return agentLogLimit
	}
	return humanLogLimit
}

func (s *State) nextPage(token string, stdin map[string]string) [][]string {
	if token == "" {
		return nil
	}
	return [][]string{append(withStdinValues(withoutFlags(s.Command(), "page-token"), stdin), "--page-token", token)}
}

func newLogs(s *State) *cobra.Command {
	c := &cobra.Command{Use: "logs", Short: "Read the logs of a source: query, count, follow and export"}
	c.AddCommand(s.logsQuery(), s.logsHistogram(), s.logsFacets(), s.logsFields(), s.logsValues(), s.logsValidate(), s.logsTail(), s.logsExport(), s.logsScope())
	return c
}

func (s *State) logsQuery() *cobra.Command {
	var lq logQuery
	var limit int
	var token string
	var link bool
	c := &cobra.Command{
		Use:   "query <source>",
		Short: "Read rows of a source, newest first, a page at a time",
		Long:  "Without --from or --since it reads the last 5 minutes. Times are shown in the local time zone, or in --tz; JSON has RFC 3339 UTC. -o ndjson prints one row per line.",
		Args:  cobra.ExactArgs(1),
	}
	lq.flags(c, true, true, true)
	c.Flags().IntVar(&limit, "limit", 0, fmt.Sprintf("Rows per page (default %d, or %d for an AI agent)", humanLogLimit, agentLogLimit))
	c.Flags().StringVar(&token, "page-token", "", "Continue from this page token")
	c.Flags().BoolVar(&link, "url", false, "Print the link to the same query in the web interface; read nothing")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		start, end, loc, err := lq.win.resolve()
		if err != nil {
			return output.Result{}, err
		}
		view, err := lq.usesView(cmd)
		if err != nil {
			return output.Result{}, err
		}
		if limit < 0 {
			return output.Result{}, errs.Usage("--limit must be positive.")
		}
		if limit == 0 {
			limit = s.logLimit()
		}
		req := &telescopev1.QueryLogsRequest{Source: args[0], Start: start, End: end, PageSize: int32(limit), PageToken: token}
		if view {
			req.Spec = &telescopev1.QueryLogsRequest_SavedView{SavedView: lq.view}
		} else {
			q, err := lq.logQuery(s, cmd)
			if err != nil {
				return output.Result{}, err
			}
			req.Spec = &telescopev1.QueryLogsRequest_Query{Query: q}
		}
		if link {
			return s.explorerLink(cmd, req, lq.win.tz, limit)
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		resp, err := cl.Query.Logs(cmd.Context(), req)
		if err != nil {
			return output.Result{}, err
		}
		page := logsPage{Columns: columnsOut(resp.GetColumns()), Items: []logRow{}, NextPageToken: resp.GetNextPageToken(), Truncated: resp.GetNextPageToken() != "", Warnings: warningsOut(resp.GetWarnings())}
		for _, r := range resp.GetRows() {
			page.Items = append(page.Items, rowOut(resp.GetColumns(), r))
		}
		next := s.nextPage(page.NextPageToken, lq.stdin)
		if s.explicitFormat(cmd) && s.printer.Opts.Format == output.FormatTable && s.flags.jq == "" && s.flags.fields == "" {
			writeLogTable(s.Env.Out, page.Columns, page.Items, loc)
			s.logFooter(page.Warnings, next)
			return output.Result{Printed: true}, nil
		}
		if s.humanLines(cmd) {
			w := s.lines(cmd.Context(), cl, args[0], loc)
			for _, r := range page.Items {
				w.row(page.Columns, r)
			}
			s.logFooter(page.Warnings, next)
			return output.Result{Printed: true}, nil
		}
		return output.Result{Data: page, Next: next}, nil
	})
	RPC(c, "telescope.v1.QueryService/QueryLogs")
	return Output(c, logsPage{})
}

func (s *State) logFooter(warnings []logWarning, next [][]string) {
	for _, w := range warnings {
		fmt.Fprintf(s.Env.Err, "Warning: %s\n", output.Sanitize(w.Message, false))
	}
	for _, n := range next {
		fmt.Fprintf(s.Env.Err, "More rows: %s\n", output.Sanitize(output.Command(n), false))
	}
}

func (s *State) lines(ctx context.Context, cl *client.Client, source string, loc *time.Location) *lineWriter {
	w := &lineWriter{out: s.Env.Out, loc: loc}
	if s.Env.OutTTY && !s.Agent.Agent && s.Env.Getenv("NO_COLOR") == "" {
		if src, err := cl.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: source}); err == nil {
			w.severity = src.GetClickhouse().GetSeverityColumn()
			if w.severity == "" {
				w.severity = src.GetStarrocks().GetSeverityColumn()
			}
			w.color = w.severity != ""
		}
	}
	return w
}

func (s *State) explorerLink(cmd *cobra.Command, req *telescopev1.QueryLogsRequest, tz string, limit int) (output.Result, error) {
	c, err := s.CurrentContext()
	if err != nil {
		return output.Result{}, err
	}
	if c.Server == "" {
		return output.Result{}, errs.New(errs.CodeConfig, fmt.Sprintf("Context %q has no web address: it was made with --grpc-addr alone, so there is no web interface to link to.", c.Name), errs.ExitError)
	}
	v := url.Values{}
	if q := req.GetQuery(); q != nil {
		if q.GetQuery() != "" {
			v.Set("query", q.GetQuery())
		}
		if q.GetRawQuery() != "" {
			v.Set("raw_query", q.GetRawQuery())
		}
		if q.Columns != nil {
			v.Set("columns", q.GetColumns())
		}
		for k, val := range q.GetContextColumns() {
			v.Set("ctx_"+k, val)
		}
	}
	if view := req.GetSavedView(); view != "" {
		v.Set("view", view)
	}
	for key, bound := range map[string]string{"from": req.GetStart(), "to": req.GetEnd()} {
		if bound == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, bound); err == nil {
			bound = strconv.FormatInt(t.UnixMilli(), 10)
		}
		v.Set(key, bound)
	}
	if tz != "" {
		loc, err := loadZone(tz)
		if err != nil {
			return output.Result{}, errs.Usage(err.Error())
		}
		if loc != time.Local {
			v.Set("timeZone", loc.String())
		}
	}
	if cmd.Flags().Changed("limit") {
		v.Set("limit", strconv.Itoa(limit))
	}
	link := strings.TrimRight(c.Server, "/") + "/explore/logs/" + url.PathEscape(req.GetSource())
	if enc := v.Encode(); enc != "" {
		link += "?" + enc
	}
	if s.humanLines(cmd) {
		fmt.Fprintln(s.Env.Out, link)
		return output.Result{Printed: true}, nil
	}
	return output.Result{Data: map[string]string{"url": link}}, nil
}

type histogramSeries struct {
	Group  any     `json:"group"`
	Others bool    `json:"others,omitempty"`
	Counts []int64 `json:"counts"`
}

type histogramOut struct {
	Step        string            `json:"step"`
	BucketTimes []string          `json:"bucket_times"`
	Series      []histogramSeries `json:"series"`
	Total       int64             `json:"total"`
	Warnings    []logWarning      `json:"warnings,omitempty"`
}

func (s *State) logsHistogram() *cobra.Command {
	var lq logQuery
	var group string
	var step time.Duration
	var whole bool
	var maxGroups int
	c := &cobra.Command{
		Use:   "histogram <source>",
		Short: "Count the rows of a source in each interval of a window",
		Long:  "Without --from or --since it counts the last 5 minutes. --group splits the counts by the values of a column.",
		Args:  cobra.ExactArgs(1),
	}
	lq.flags(c, true, false, true)
	c.Flags().StringVar(&group, "group", "", "Column to split the counts by, such as level; empty: one series")
	c.Flags().Var(durationFlag{&step}, "step", "Length of one interval, such as 1m (default: about 150 intervals)")
	c.Flags().BoolVar(&whole, "whole-window", false, "Count the whole window as one interval")
	c.Flags().IntVar(&maxGroups, "max-groups", 0, "Most series when the counts are split (default 100)")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		start, end, loc, err := lq.win.resolve()
		if err != nil {
			return output.Result{}, err
		}
		view, err := lq.usesView(cmd)
		if err != nil {
			return output.Result{}, err
		}
		req := &telescopev1.QueryHistogramRequest{Source: args[0], Start: start, End: end, WholeWindow: whole}
		if view {
			req.Spec = &telescopev1.QueryHistogramRequest_SavedView{SavedView: lq.view}
		} else {
			q, err := lq.histogramQuery(s)
			if err != nil {
				return output.Result{}, err
			}
			req.Spec = &telescopev1.QueryHistogramRequest_Query{Query: q}
		}
		if cmd.Flags().Changed("group") {
			req.GroupColumn = proto.String(group)
		}
		if step > 0 {
			req.Step = durationpb.New(step)
		}
		if maxGroups > 0 {
			req.MaxGroups = proto.Int32(int32(maxGroups))
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		resp, err := cl.Query.Histogram(cmd.Context(), req)
		if err != nil {
			return output.Result{}, err
		}
		out := histogramOut{Step: resp.GetStep().AsDuration().String(), BucketTimes: []string{}, Series: []histogramSeries{}, Total: resp.GetTotal(), Warnings: warningsOut(resp.GetWarnings())}
		for _, t := range resp.GetBucketTimes() {
			out.BucketTimes = append(out.BucketTimes, t.AsTime().UTC().Format(time.RFC3339Nano))
		}
		for _, sr := range resp.GetSeries() {
			var g any
			if sr.GetGroup() != nil {
				g = jsonValue(queryValue(sr.GetGroup()))
			}
			out.Series = append(out.Series, histogramSeries{Group: g, Others: sr.GetOthers(), Counts: sr.GetCounts()})
		}
		if s.wantsData(cmd) {
			return output.Result{Data: out}, nil
		}
		writeHistogram(s.Env.Out, out, loc)
		s.logFooter(out.Warnings, nil)
		return output.Result{Printed: true}, nil
	})
	RPC(c, "telescope.v1.QueryService/QueryHistogram")
	return Output(c, histogramOut{})
}

func seriesLabel(sr histogramSeries) string {
	switch {
	case sr.Others:
		return "(others)"
	case sr.Group == nil:
		return "(none)"
	}
	return output.Sanitize(valueText(sr.Group, time.UTC), false)
}

func writeHistogram(w io.Writer, h histogramOut, loc *time.Location) {
	cols := []logColumn{}
	split := len(h.Series) != 1 || h.Series[0].Group != nil || h.Series[0].Others
	for _, sr := range h.Series {
		name := "COUNT"
		if split {
			name = seriesLabel(sr)
		}
		cols = append(cols, logColumn{Name: name})
	}
	rows := make([]logRow, len(h.BucketTimes))
	for i, t := range h.BucketTimes {
		rows[i] = logRow{LogTime: t, Values: map[string]any{}}
		for j, sr := range h.Series {
			if i < len(sr.Counts) {
				rows[i].Values[cols[j].Name] = strconv.FormatInt(sr.Counts[i], 10)
			}
		}
	}
	writeLogTable(w, cols, rows, loc)
	fmt.Fprintf(w, "Total: %d, step %s\n", h.Total, h.Step)
}

type facetValueOut struct {
	Value    any    `json:"value"`
	Count    int64  `json:"count"`
	Narrowed *int64 `json:"narrowed,omitempty"`
}

type facetOut struct {
	Column        string          `json:"column"`
	Key           *string         `json:"key,omitempty"`
	Values        []facetValueOut `json:"values"`
	Other         int64           `json:"other"`
	NarrowedOther *int64          `json:"narrowed_other,omitempty"`
	Truncated     bool            `json:"truncated,omitempty"`
}

type facetsOut struct {
	Total         int64      `json:"total"`
	NarrowedTotal *int64     `json:"narrowed_total,omitempty"`
	Facets        []facetOut `json:"facets"`
	MoreKeys      []string   `json:"more_keys,omitempty"`
}

func (s *State) logsFacets() *cobra.Command {
	var lq logQuery
	var columns []string
	var limit int
	var search, key, narrow string
	var like bool
	c := &cobra.Command{
		Use:   "facets <source>",
		Short: "The most frequent values of the facet columns of a source in a window",
		Long:  "Without --from or --since it counts the last 5 minutes. Only columns with facet set can be counted.",
		Args:  cobra.ExactArgs(1),
	}
	lq.flags(c, true, false, true)
	c.Flags().StringSliceVar(&columns, "column", nil, "Columns to count (default: every facet column); separated by commas, or repeat the flag")
	c.Flags().IntVar(&limit, "limit", 0, "Most values for each column (default 100)")
	c.Flags().StringVar(&search, "search", "", "Only values that contain this text, in any case")
	c.Flags().BoolVar(&like, "like", false, "Match --search as a pattern of the whole value: % is any text, _ is one character")
	c.Flags().StringVar(&key, "key", "", "Count one key of a Map column; --column must name that column alone")
	c.Flags().StringVar(&narrow, "narrow", "", "A second FlyQL filter: for each value, also count the rows that match it")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		start, end, _, err := lq.win.resolve()
		if err != nil {
			return output.Result{}, err
		}
		view, err := lq.usesView(cmd)
		if err != nil {
			return output.Result{}, err
		}
		req := &telescopev1.QueryFacetsRequest{Source: args[0], Start: start, End: end, Columns: columns, Search: search, NarrowQuery: narrow}
		if view {
			req.Spec = &telescopev1.QueryFacetsRequest_SavedView{SavedView: lq.view}
		} else {
			q, err := lq.histogramQuery(s)
			if err != nil {
				return output.Result{}, err
			}
			req.Spec = &telescopev1.QueryFacetsRequest_Query{Query: q}
		}
		if limit > 0 {
			req.Limit = proto.Int32(int32(limit))
		}
		if cmd.Flags().Changed("key") {
			req.Key = proto.String(key)
		}
		if like {
			req.SearchMode = telescopev1.FacetSearchMode_FACET_SEARCH_MODE_LIKE
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		resp, err := cl.Query.Facets(cmd.Context(), req)
		if err != nil {
			return output.Result{}, err
		}
		out := facetsOut{Total: resp.GetTotal(), NarrowedTotal: resp.NarrowedTotal, Facets: []facetOut{}, MoreKeys: resp.GetMoreKeys()}
		for _, f := range resp.GetFacets() {
			fo := facetOut{Column: f.GetColumn(), Key: f.Key, Values: []facetValueOut{}, Other: f.GetOther(), NarrowedOther: f.NarrowedOther, Truncated: f.GetTruncated()}
			for _, v := range f.GetValues() {
				fo.Values = append(fo.Values, facetValueOut{Value: jsonValue(queryValue(v.GetValue())), Count: v.GetCount(), Narrowed: v.Narrowed})
			}
			out.Facets = append(out.Facets, fo)
		}
		if s.wantsData(cmd) {
			return output.Result{Data: out}, nil
		}
		writeFacets(s.Env.Out, out)
		return output.Result{Printed: true}, nil
	})
	RPC(c, "telescope.v1.QueryService/QueryFacets")
	return Output(c, facetsOut{})
}

func writeFacets(w io.Writer, f facetsOut) {
	fmt.Fprintf(w, "Rows: %d\n", f.Total)
	for _, facet := range f.Facets {
		name := facet.Column
		if facet.Key != nil {
			name += "." + *facet.Key
		}
		fmt.Fprintf(w, "\n%s\n", output.Sanitize(name, false))
		for _, v := range facet.Values {
			text := "(none)"
			if v.Value != nil {
				text = output.Sanitize(valueText(v.Value, time.UTC), false)
			}
			fmt.Fprintf(w, "  %10d  %s\n", v.Count, text)
		}
		if facet.Other > 0 {
			fmt.Fprintf(w, "  %10d  (other values)\n", facet.Other)
		}
	}
}

func queryValue(v *telescopev1.Value) any {
	return query.ValueOf(v)
}

func (s *State) logsFields() *cobra.Command {
	var w window
	c := s.command(op{Use: "fields", Short: "The keys inside a JSON or Map column, found in the newest rows of a window", Method: "QueryService/QueryColumnKeys",
		Fields: []field{
			{Flag: "source", Path: "source", Arg: true, Usage: "Slug of the source"},
			{Flag: "column", Path: "column", Arg: true, Usage: "A JSON or Map column of the source"},
			{Flag: "query", Path: "query", Usage: "FlyQL filter: look only at rows that match it"},
			{Flag: "scope", Path: "context_columns", Usage: "A context column of the source"},
			{Flag: "sample-size", Path: "sample_size", Usage: "How many of the newest rows to look at (default 1000)"},
		},
		Prepare: windowInto(&w, "start", "end"),
		View: &output.View{Name: "flyql_key", Columns: []output.Column{
			{Header: "Key", Path: "flyql_key"}, {Header: "Types", Path: "types", Enum: "VALUE_TYPE_"}, {Header: "Rows", Path: "row_count"},
		}},
		Shape: func(resp proto.Message) (any, error) {
			r := resp.(*telescopev1.QueryColumnKeysResponse)
			items := []any{}
			for _, k := range r.GetKeys() {
				g, err := output.Generic(k)
				if err != nil {
					return nil, err
				}
				items = append(items, g)
			}
			return output.List{Items: items, Truncated: r.GetTruncated()}, nil
		},
	})
	w.flags(c, true)
	return c
}

func (s *State) logsValues() *cobra.Command {
	var w window
	c := s.command(op{Use: "values", Short: "Values of a column of a ClickHouse or StarRocks source in a window, at most 500", Method: "QueryService/QueryColumnValues",
		Fields: []field{
			{Flag: "source", Path: "source", Arg: true, Usage: "Slug of the source"},
			{Flag: "column", Path: "column", Arg: true, Usage: "A column of the source"},
			{Flag: "search", Path: "search", Usage: "Only values that contain this text, case as written"},
			{Flag: "scope", Path: "context_columns", Usage: "A context column of the source"},
		},
		Prepare: windowInto(&w, "start", "end"),
		View:    &output.View{Name: ".", Columns: []output.Column{{Header: "Value", Path: "."}}},
		Shape: func(resp proto.Message) (any, error) {
			r := resp.(*telescopev1.QueryColumnValuesResponse)
			items := []any{}
			for _, v := range r.GetValues() {
				items = append(items, v)
			}
			return output.List{Items: items, Truncated: r.GetIncomplete()}, nil
		},
	})
	w.flags(c, true)
	return c
}

func windowInto(w *window, startField, endField protoreflect.Name) func(*cobra.Command, protoreflect.Message) error {
	return func(_ *cobra.Command, m protoreflect.Message) error {
		start, end, _, err := w.resolve()
		if err != nil {
			return err
		}
		fields := m.Descriptor().Fields()
		if start != "" {
			m.Set(fields.ByName(startField), protoreflect.ValueOfString(start))
		}
		if end != "" {
			m.Set(fields.ByName(endField), protoreflect.ValueOfString(end))
		}
		return nil
	}
}

type validateOut struct {
	Valid       bool  `json:"valid"`
	Diagnostics []any `json:"diagnostics"`
}

func (s *State) logsValidate() *cobra.Command {
	var query, columns, group, raw string
	c := &cobra.Command{
		Use:   "validate <source>",
		Short: "Check a query, a columns expression and a group column against the columns of a source",
		Long:  "Reads nothing and uses no guardrail. Exits with 1 when an expression has an error.",
		Args:  cobra.ExactArgs(1),
	}
	c.Flags().StringVarP(&query, "query", "q", "", "FlyQL filter; @FILE reads it from a file, - from stdin")
	c.Flags().StringVar(&columns, "columns", "", "FlyQL columns expression")
	c.Flags().StringVar(&group, "group", "", "Group column of a histogram")
	c.Flags().StringVar(&raw, "raw", "", "Raw filter: only whether you may send one is checked; @FILE reads it from a file, - from stdin")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		if _, err := s.queryTexts(queryText{"query", &query}, queryText{"raw", &raw}); err != nil {
			return output.Result{}, err
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		resp, err := cl.Query.Validate(cmd.Context(), &telescopev1.ValidateQueryRequest{Source: args[0], Query: query, Columns: columns, GroupColumn: group, RawQuery: raw})
		if err != nil {
			return output.Result{}, err
		}
		out := validateOut{Valid: resp.GetValid(), Diagnostics: []any{}}
		var text []string
		for _, d := range resp.GetDiagnostics() {
			g, err := output.Generic(d)
			if err != nil {
				return output.Result{}, err
			}
			out.Diagnostics = append(out.Diagnostics, g)
			text = append(text, fmt.Sprintf("%s: %s (%s)", d.GetField(), d.GetMessage(), d.GetCode()))
		}
		if !out.Valid {
			e := errs.New("invalid_argument", "The query has errors:\n  "+strings.Join(text, "\n  "), errs.ExitError)
			e.Body.Diagnostics = out.Diagnostics
			return output.Result{}, e
		}
		if s.humanLines(cmd) {
			fmt.Fprintln(s.Env.Out, "valid")
			for _, t := range text {
				fmt.Fprintf(s.Env.Err, "Warning: %s\n", output.Sanitize(t, false))
			}
			return output.Result{Printed: true}, nil
		}
		return output.Result{Data: out}, nil
	})
	RPC(c, "telescope.v1.QueryService/ValidateQuery")
	return Output(c, validateOut{})
}

type tailGapOut struct {
	Reason      string `json:"reason"`
	Message     string `json:"message"`
	StartTime   string `json:"start_time,omitempty"`
	EndTime     string `json:"end_time,omitempty"`
	DroppedRows int64  `json:"dropped_rows,omitempty"`
	LogStream   string `json:"log_stream,omitempty"`
}

func gapOut(g *telescopev1.TailGap) tailGapOut {
	out := tailGapOut{Reason: strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(g.GetReason().String(), "TAIL_GAP_REASON_")), "_", "-"), Message: g.GetMessage(), DroppedRows: g.GetDroppedRows(), LogStream: g.GetLogStream()}
	if g.GetStartTime() != nil {
		out.StartTime = g.GetStartTime().AsTime().UTC().Format(time.RFC3339Nano)
	}
	if g.GetEndTime() != nil {
		out.EndTime = g.GetEndTime().AsTime().UTC().Format(time.RFC3339Nano)
	}
	return out
}

const tailAttempts = 5

func (s *State) logsTail() *cobra.Command {
	var lq logQuery
	var resume string
	c := &cobra.Command{
		Use:   "tail <source>",
		Short: "Follow the rows of a source as they arrive, until Ctrl-C",
		Long:  "A stream from the server; after a break it goes on from the last row it got. Rows are not promised to be complete: a known loss is shown as a gap. -o ndjson prints one row per line, and a gap as a line with \"gap\".",
		Args:  cobra.ExactArgs(1),
	}
	lq.flags(c, false, true, false)
	c.Flags().StringVar(&resume, "resume-token", "", "Go on from this resume token of an earlier stream")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		format := s.printer.Opts.Format
		ndjson := format == output.FormatNDJSON || !cmd.Flags().Changed("output") && s.Agent.Agent
		if s.flags.jq != "" || s.flags.fields != "" || cmd.Flags().Changed("output") && format != output.FormatNDJSON && format != output.FormatTable {
			return output.Result{}, errs.Usage("tail is a stream: use the default lines, or -o ndjson; --jq, --fields, json and yaml need a whole answer.")
		}
		start, _, loc, err := lq.win.resolve()
		if err != nil {
			return output.Result{}, err
		}
		view, err := lq.usesView(cmd)
		if err != nil {
			return output.Result{}, err
		}
		req := &telescopev1.TailLogsRequest{Source: args[0], Start: start, ResumeToken: resume}
		if view {
			req.Spec = &telescopev1.TailLogsRequest_SavedView{SavedView: lq.view}
		} else {
			q, err := lq.logQuery(s, cmd)
			if err != nil {
				return output.Result{}, err
			}
			req.Spec = &telescopev1.TailLogsRequest_Query{Query: q}
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		t := &tailer{s: s, cl: cl, req: req, ndjson: ndjson}
		if !ndjson {
			t.lines = s.lines(cmd.Context(), cl, args[0], loc)
		}
		if err := t.run(cmd.Context()); err != nil {
			return output.Result{}, err
		}
		return output.Result{Printed: true}, nil
	})
	RPC(c, "telescope.v1.QueryService/TailLogs")
	return Output(c, logRow{})
}

type tailer struct {
	s       *State
	cl      *client.Client
	req     *telescopev1.TailLogsRequest
	ndjson  bool
	lines   *lineWriter
	columns []logColumn
	raw     []*telescopev1.LogColumn
	sleep   func(context.Context, time.Duration) error
}

func (t *tailer) run(ctx context.Context) error {
	if t.sleep == nil {
		t.sleep = sleepCtx
	}
	failures := 0
	wait := time.Second
	for {
		got, err := t.once(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if got {
			failures, wait = 0, time.Second
		}
		if status.Code(err) != codes.Unavailable && !errors.Is(err, io.EOF) {
			return err
		}
		if failures >= tailAttempts {
			return err
		}
		failures++
		fmt.Fprintf(t.s.Env.Err, "The stream broke (%s); opening it again in %s, from the last row.\n", output.Sanitize(breakReason(err), false), wait)
		if err := t.sleep(ctx, wait); err != nil {
			return nil
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func breakReason(err error) string {
	if errors.Is(err, io.EOF) || err == nil {
		return "the server ended it"
	}
	return status.Convert(err).Message()
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (t *tailer) once(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := t.cl.Query.Tail(ctx, t.req)
	if err != nil {
		return false, err
	}
	got := false
	for {
		msg, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return got, io.EOF
			}
			return got, err
		}
		got = true
		switch ev := msg.GetEvent().(type) {
		case *telescopev1.TailLogsResponse_Rows:
			if cols := ev.Rows.GetColumns(); len(cols) > 0 {
				t.raw, t.columns = cols, columnsOut(cols)
			}
			for _, r := range ev.Rows.GetRows() {
				row := rowOut(t.raw, r)
				if t.ndjson {
					if err := output.WriteJSONLine(t.s.Env.Out, row); err != nil {
						return got, err
					}
					continue
				}
				t.lines.row(t.columns, row)
			}
		case *telescopev1.TailLogsResponse_Gap:
			g := gapOut(ev.Gap)
			if t.ndjson {
				if err := output.WriteJSONLine(t.s.Env.Out, map[string]any{"gap": g}); err != nil {
					return got, err
				}
			} else {
				fmt.Fprintf(t.s.Env.Err, "Gap: %s\n", output.Sanitize(g.Message, false))
			}
		}
		if tok := msg.GetResumeToken(); tok != "" {
			t.req.ResumeToken = tok
		}
	}
}

type exportOut struct {
	Rows     int          `json:"rows"`
	File     string       `json:"file,omitempty"`
	Format   string       `json:"format"`
	Warnings []logWarning `json:"warnings,omitempty"`
}

func (s *State) logsExport() *cobra.Command {
	var lq logQuery
	var format, file string
	var pageSize int
	c := &cobra.Command{
		Use:   "export <source>",
		Short: "Write every row of a window, all pages, as NDJSON or CSV",
		Long: "Without --from or --since it exports the last 5 minutes. The rows go to stdout, or to a new file with --file; the progress goes to stderr.\n\n" +
			"csv keeps every value as it is, for programs. A spreadsheet can run a cell that starts with =, +, -, @ (also after spaces, and in their full-width forms), a tab, a carriage return or a line feed as a formula, and log rows come from anyone who can write a log: " +
			"to open the rows in a spreadsheet, use --format csv-spreadsheet, which puts ' before such a cell.",
		Args: cobra.ExactArgs(1),
	}
	lq.flags(c, true, true, true)
	c.Flags().StringVar(&format, "format", "ndjson", "ndjson, csv, or csv-spreadsheet")
	c.Flags().StringVar(&file, "file", "", "Write to this new file, not to stdout")
	c.Flags().IntVar(&pageSize, "page-size", 1000, "Rows per call to the server, 1 to 10000")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		if format != "ndjson" && format != "csv" && format != "csv-spreadsheet" {
			return output.Result{}, errs.Usage(fmt.Sprintf("--format %q: use ndjson, csv or csv-spreadsheet.", format))
		}
		if pageSize < 1 || pageSize > 10000 {
			return output.Result{}, errs.Usage("--page-size must be from 1 to 10000.")
		}
		start, end, _, err := lq.win.resolve()
		if err != nil {
			return output.Result{}, err
		}
		view, err := lq.usesView(cmd)
		if err != nil {
			return output.Result{}, err
		}
		req := &telescopev1.QueryLogsRequest{Source: args[0], Start: start, End: end, PageSize: int32(pageSize)}
		if view {
			req.Spec = &telescopev1.QueryLogsRequest_SavedView{SavedView: lq.view}
		} else {
			q, err := lq.logQuery(s, cmd)
			if err != nil {
				return output.Result{}, err
			}
			req.Spec = &telescopev1.QueryLogsRequest_Query{Query: q}
		}
		cl, _, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		var out io.Writer = s.Env.Out
		if file == "" && s.Env.OutTTY {
			tw := &terminalWriter{w: s.Env.Out}
			defer tw.Flush()
			out = tw
		}
		var pending *pendingFile
		if file != "" {
			pending, err = newPendingFile(file)
			if err != nil {
				return output.Result{}, errs.Usage(fmt.Sprintf("Cannot create %s: %v", file, err))
			}
			defer pending.discard()
			if err := config.OwnerOnlyFile(pending.f); err != nil {
				return output.Result{}, errs.New(errs.CodeConfig, fmt.Sprintf("Cannot make %s readable only by you: %v", file, err), errs.ExitError)
			}
			out = pending.f
		}
		res := exportOut{Format: format, File: file}
		var cw *csvWriter
		if format == "csv" || format == "csv-spreadsheet" {
			cw = &csvWriter{w: csv.NewWriter(out), spreadsheet: format == "csv-spreadsheet"}
		}
		for {
			page, err := cl.Query.Logs(cmd.Context(), req)
			if err != nil {
				return output.Result{}, err
			}
			if cw != nil && cw.cols == nil {
				if err := cw.header(columnsOut(page.GetColumns())); err != nil {
					return output.Result{}, err
				}
			}
			for _, r := range page.GetRows() {
				row := rowOut(page.GetColumns(), r)
				if cw != nil {
					err = cw.row(row)
				} else {
					err = output.WriteJSONLine(out, row)
				}
				if err != nil {
					return output.Result{}, err
				}
				res.Rows++
			}
			if cw != nil {
				cw.w.Flush()
				if err := cw.w.Error(); err != nil {
					return output.Result{}, err
				}
			}
			res.Warnings = append(res.Warnings, warningsOut(page.GetWarnings())...)
			if s.Env.Getenv("TELESCOPE_QUIET") == "" {
				fmt.Fprintf(s.Env.Err, "Exported %d rows\n", res.Rows)
			}
			next := page.GetNextPageToken()
			if next == "" {
				break
			}
			if next == req.GetPageToken() {
				return output.Result{}, errs.New(errs.CodeInternal, "The server returned the same page token twice.", errs.ExitError)
			}
			req.PageToken = next
		}
		for _, w := range res.Warnings {
			fmt.Fprintf(s.Env.Err, "Warning: %s\n", output.Sanitize(w.Message, false))
		}
		if file == "" {
			return output.Result{Printed: true}, nil
		}
		if err := pending.publish(); err != nil {
			return output.Result{}, errs.New(errs.CodeConfig, fmt.Sprintf("Cannot create %s: %v", file, err), errs.ExitError)
		}
		return output.Result{Data: res}, nil
	})
	RPC(c, "telescope.v1.QueryService/QueryLogs")
	return Output(c, exportOut{})
}

func (s *State) logsScope() *cobra.Command {
	c := &cobra.Command{Use: "scope", Short: "What --scope can choose: values of scope fields, Kubernetes workloads and streams, Docker containers"}
	c.AddCommand(
		s.command(op{Use: "values", Short: "Values of a scope field of a source, the first 100; --search finds the others", Method: "QueryService/QueryScopeValues",
			Fields: []field{
				{Flag: "source", Path: "source", Arg: true, Usage: "Slug of the source"},
				{Flag: "column", Path: "column", Arg: true, Usage: "The column of a scope field"},
				{Flag: "search", Path: "search", Usage: "Only values that contain this text, in any case"},
				{Flag: "scope", Path: "context_columns", Usage: "What is chosen in the other scope fields"},
			},
			View: &output.View{Name: ".", Columns: []output.Column{{Header: "Value", Path: "."}}},
			Shape: func(resp proto.Message) (any, error) {
				r := resp.(*telescopev1.QueryScopeValuesResponse)
				items := []any{}
				for _, v := range r.GetValues() {
					items = append(items, v)
				}
				return output.List{Items: items, Truncated: int64(len(items)) < r.GetTotal()}, nil
			},
		}),
		s.command(op{Use: "tree", Short: "The clusters, namespaces or workloads of a Kubernetes source, each with its path for --scope scope=PATH", Method: "QueryService/QueryKubernetesScope", List: true,
			Fields: []field{
				{Flag: "source", Path: "source", Arg: true, Usage: "Slug of a Kubernetes source"},
				{Flag: "level", Path: "level", Usage: "What one entry is (default workload)"},
			},
			View: &output.View{Name: "path", Columns: []output.Column{
				{Header: "Path", Path: "path"}, {Header: "Pods", Path: "pod_count"}, {Header: "Containers", Path: "container_count"},
				{Header: "Kind", Path: "workload_kind", Wide: true}, {Header: "Container names", Path: "container_names", Wide: true},
			}},
		}),
		s.command(op{Use: "streams", Short: "The containers a read of a Kubernetes source takes with --scope", Method: "QueryService/QueryKubernetesStreams", List: true,
			Fields: []field{
				{Flag: "source", Path: "source", Arg: true, Usage: "Slug of a Kubernetes source"},
				{Flag: "scope", Path: "context_columns", Usage: "scope=PATH and containers_flyql_filter=EXPRESSION"},
			},
			View: &output.View{Name: "pod", Columns: []output.Column{
				{Header: "Context", Path: "context"}, {Header: "Namespace", Path: "namespace"}, {Header: "Pod", Path: "pod"}, {Header: "Container", Path: "container"},
				{Header: "Workload", Path: "workload", Wide: true},
			}},
		}),
		s.command(op{Use: "containers", Short: "The containers of the Docker daemon of a Docker source, running ones first", Method: "QueryService/QueryDockerContainers", List: true,
			Fields: []field{
				{Flag: "source", Path: "source", Arg: true, Usage: "Slug of a Docker source"},
			},
			View: &output.View{Name: "name", Columns: []output.Column{
				{Header: "Name", Path: "name"}, {Header: "State", Path: "state"}, {Header: "ID", Path: "short_id"},
			}},
		}),
	)
	return c
}

type terminalWriter struct {
	w   io.Writer
	buf []byte
}

func (t *terminalWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	i := bytes.LastIndexByte(t.buf, '\n')
	if i < 0 {
		return len(p), nil
	}
	if _, err := io.WriteString(t.w, output.Sanitize(string(t.buf[:i+1]), true)); err != nil {
		return 0, err
	}
	t.buf = append(t.buf[:0], t.buf[i+1:]...)
	return len(p), nil
}

func (t *terminalWriter) Flush() {
	if len(t.buf) > 0 {
		_, _ = io.WriteString(t.w, output.Sanitize(string(t.buf), true))
		t.buf = nil
	}
}
