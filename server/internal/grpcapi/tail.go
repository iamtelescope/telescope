package grpcapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
)

type Recheck func(ctx context.Context, info common.UserInfo) (*common.UserInfo, error)

const (
	maxTailTokenBytes   = 256 << 10
	maxTailTokenStreams = 10000
)

var tailErrors = append(errorTable{
	{match: is(querydomain.ErrStreamEnded), code: codes.Unavailable, errText: true},
}, queryErrors...)

var tailFieldPaths = map[string]string{
	"start":     "start",
	"columns":   "query.columns",
	"query":     "query.query",
	"raw_query": "query.raw_query",
}

type tailToken struct {
	Cursor      querydomain.TailCursor `json:"c"`
	Fingerprint string                 `json:"p"`
}

func (s *queryService) TailLogs(req *telescopev1.TailLogsRequest, stream grpc.ServerStreamingServer[telescopev1.TailLogsResponse]) error {
	ctx := stream.Context()
	info, ok := common.UserInfoFromContext(ctx)
	if !ok || info == nil {
		return errUnauthenticated
	}
	caller := model.PrincipalFrom(info)
	if s.tail == nil {
		return errInternal
	}
	in := querydomain.TailRequest{
		Source:    req.GetSource(),
		SavedView: req.GetSavedView(),
		Start:     req.GetStart(),
		Recheck:   s.rechecker(*info),
	}
	if q := req.GetQuery(); q != nil {
		in.Query = &querydomain.LogQuery{
			Query:          q.GetQuery(),
			RawQuery:       q.GetRawQuery(),
			Columns:        q.Columns,
			ContextColumns: q.GetContextColumns(),
		}
	}
	fp := tailFingerprint(req)
	if req.GetResumeToken() != "" {
		t, ok := decodeTailToken(req.GetResumeToken())
		if !ok {
			return invalidArgument(map[string]string{"resume_token": "not a resume token"})
		}
		if t.Fingerprint != fp {
			return invalidArgument(map[string]string{"resume_token": "the token belongs to a request with other parameters"})
		}
		in.Resume = &t.Cursor
	}
	paths := specPaths(in.SavedView != "", tailFieldPaths)
	last := ""
	send := func(ev querydomain.TailEvent) error {
		token := encodeTailToken(tailToken{Cursor: ev.Cursor, Fingerprint: fp})
		for _, msg := range tailMessages(ev, token, last) {
			if err := stream.Send(msg); err != nil {
				return err
			}
		}
		last = token
		return nil
	}
	fieldErrs, err := s.tail.Tail(ctx, caller, in, send)
	if err != nil {
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		var invalid *querydomain.InvalidQueryError
		if errors.As(err, &invalid) {
			return invalidQuery(invalid.Diagnostics, paths)
		}
		return tailErrors.status(ctx, s.logger, err)
	}
	if len(fieldErrs) > 0 {
		return fieldViolations(fieldErrs, func(k string) string { return pathOr(paths, k) })
	}
	return nil
}

func (s *queryService) rechecker(info common.UserInfo) func(ctx context.Context) (model.Principal, error) {
	return func(ctx context.Context) (model.Principal, error) {
		if s.recheck == nil {
			return model.PrincipalFrom(&info), nil
		}
		fresh, err := s.recheck(ctx, info)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidToken) {
				return model.Principal{}, errUnauthenticated
			}
			return model.Principal{}, err
		}
		return model.PrincipalFrom(fresh), nil
	}
}

func tailMessages(ev querydomain.TailEvent, token, previous string) []*telescopev1.TailLogsResponse {
	switch {
	case ev.Gap != nil:
		return []*telescopev1.TailLogsResponse{{Event: &telescopev1.TailLogsResponse_Gap{Gap: gapToProto(*ev.Gap)}, ResumeToken: token}}
	case !ev.Heartbeat.IsZero():
		return []*telescopev1.TailLogsResponse{{
			Event:       &telescopev1.TailLogsResponse_Heartbeat{Heartbeat: &telescopev1.TailHeartbeat{SendTime: timestamppb.New(ev.Heartbeat)}},
			ResumeToken: token,
		}}
	}
	var columns []*telescopev1.LogColumn
	if ev.Columns != nil {
		columns = make([]*telescopev1.LogColumn, len(ev.Columns))
		for i, c := range ev.Columns {
			columns[i] = &telescopev1.LogColumn{Name: c.Name, Type: valueTypeToProto(c.Type), SourceType: c.SourceType}
		}
	}
	rows := make([]*telescopev1.LogRow, len(ev.Rows))
	for i, r := range ev.Rows {
		values := make([]*telescopev1.Value, len(r.Values))
		for j, v := range r.Values {
			values[j] = toValue(v)
		}
		rows[i] = &telescopev1.LogRow{LogTime: timestamppb.New(r.Time), Values: values}
	}
	var out []*telescopev1.TailLogsResponse
	splitRows(columns, rows, &out)
	for i, m := range out {
		m.ResumeToken = previous
		if i == len(out)-1 || previous == "" {
			m.ResumeToken = token
		}
	}
	return out
}

func splitRows(columns []*telescopev1.LogColumn, rows []*telescopev1.LogRow, out *[]*telescopev1.TailLogsResponse) {
	msg := &telescopev1.TailLogsResponse{Event: &telescopev1.TailLogsResponse_Rows{Rows: &telescopev1.TailRows{Columns: columns, Rows: rows}}}
	if proto.Size(msg) <= maxResponseBytes-maxTailTokenBytes {
		*out = append(*out, msg)
		return
	}
	if len(rows) <= 1 {
		gap := &telescopev1.TailGap{
			Reason:      telescopev1.TailGapReason_TAIL_GAP_REASON_BYTES_LIMIT,
			Message:     "A row is larger than the largest message a client takes; it was skipped.",
			DroppedRows: int64(len(rows)),
		}
		if len(rows) == 1 {
			gap.StartTime = rows[0].GetLogTime()
			gap.EndTime = rows[0].GetLogTime()
		}
		if columns != nil {
			*out = append(*out, &telescopev1.TailLogsResponse{Event: &telescopev1.TailLogsResponse_Rows{Rows: &telescopev1.TailRows{Columns: columns}}})
		}
		*out = append(*out, &telescopev1.TailLogsResponse{Event: &telescopev1.TailLogsResponse_Gap{Gap: gap}})
		return
	}
	half := len(rows) / 2
	splitRows(columns, rows[:half], out)
	splitRows(nil, rows[half:], out)
}

func gapToProto(g datasources.TailGap) *telescopev1.TailGap {
	out := &telescopev1.TailGap{
		Reason:      gapReasonToProto(g.Reason),
		Message:     g.Message,
		DroppedRows: g.Dropped,
		LogStream:   g.Stream,
	}
	if !g.From.IsZero() {
		out.StartTime = timestamppb.New(g.From)
	}
	if !g.To.IsZero() {
		out.EndTime = timestamppb.New(g.To)
	}
	return out
}

func gapReasonToProto(r datasources.GapReason) telescopev1.TailGapReason {
	switch r {
	case datasources.GapBytesLimit:
		return telescopev1.TailGapReason_TAIL_GAP_REASON_BYTES_LIMIT
	case datasources.GapSlowClient:
		return telescopev1.TailGapReason_TAIL_GAP_REASON_SLOW_CLIENT
	case datasources.GapBacklog:
		return telescopev1.TailGapReason_TAIL_GAP_REASON_BACKLOG
	case datasources.GapStreamFailed:
		return telescopev1.TailGapReason_TAIL_GAP_REASON_STREAM_FAILED
	case datasources.GapTargetsLimit:
		return telescopev1.TailGapReason_TAIL_GAP_REASON_TARGETS_LIMIT
	}
	return telescopev1.TailGapReason_TAIL_GAP_REASON_UNSPECIFIED
}

func tailFingerprint(req *telescopev1.TailLogsRequest) string {
	params := []string{req.GetSource()}
	switch spec := req.GetSpec().(type) {
	case *telescopev1.TailLogsRequest_SavedView:
		params = append(params, "view", spec.SavedView)
	case *telescopev1.TailLogsRequest_Query:
		q := spec.Query
		columns := "unset"
		if q.Columns != nil {
			columns = "set:" + q.GetColumns()
		}
		params = append(params, "query", q.GetQuery(), q.GetRawQuery(), columns)
		keys := make([]string, 0, len(q.GetContextColumns()))
		for k := range q.GetContextColumns() {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			params = append(params, k, q.GetContextColumns()[k])
		}
	default:
		params = append(params, "none")
	}
	return fingerprint("TailLogs", params)
}

func encodeTailToken(t tailToken) string {
	raw, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeTailToken(s string) (tailToken, bool) {
	if len(s) > maxTailTokenBytes {
		return tailToken{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return tailToken{}, false
	}
	var t tailToken
	if err := json.Unmarshal(raw, &t); err != nil || t.Fingerprint == "" || len(t.Cursor.Streams) > maxTailTokenStreams || !datasources.WithinTimeBounds(t.Cursor.Start) {
		return tailToken{}, false
	}
	if t.Cursor.Poll != nil && (t.Cursor.Poll.Seen < 0 || !datasources.WithinTimeBounds(t.Cursor.Poll.Time)) {
		return tailToken{}, false
	}
	for _, c := range t.Cursor.Streams {
		if c.Seen < 0 || !datasources.WithinTimeBounds(c.Time) {
			return tailToken{}, false
		}
	}
	return t, true
}
