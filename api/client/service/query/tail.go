package query

import (
	"context"
	"errors"
	"io"
	"iter"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type TailItem struct {
	Row *LogRow
	Gap *telescopev1.TailGap
}

type TailOption func(*tailConfig)

type tailConfig struct {
	attempts int
	backoff  time.Duration
	maxWait  time.Duration
}

func TailReconnects(n int) TailOption {
	return func(c *tailConfig) { c.attempts = n }
}

func (s *Service) Tail(ctx context.Context, req *telescopev1.TailLogsRequest, opts ...grpc.CallOption) (grpc.ServerStreamingClient[telescopev1.TailLogsResponse], error) {
	return s.Srv.TailLogs(ctx, req, opts...)
}

func (s *Service) TailAll(ctx context.Context, req *telescopev1.TailLogsRequest, opts ...TailOption) iter.Seq2[TailItem, error] {
	cfg := tailConfig{attempts: 5, backoff: time.Second, maxWait: 30 * time.Second}
	for _, opt := range opts {
		opt(&cfg)
	}
	return func(yield func(TailItem, error) bool) {
		r := proto.Clone(req).(*telescopev1.TailLogsRequest)
		var columns []*telescopev1.LogColumn
		failures := 0
		wait := cfg.backoff
		for {
			got, err := s.tailOnce(ctx, r, &columns, yield)
			if errors.Is(err, errStop) {
				return
			}
			if got {
				failures = 0
				wait = cfg.backoff
			}
			if ctx.Err() != nil {
				yield(TailItem{}, ctx.Err())
				return
			}
			if status.Code(err) != codes.Unavailable || failures >= cfg.attempts {
				if err == nil {
					err = io.ErrUnexpectedEOF
				}
				yield(TailItem{}, err)
				return
			}
			failures++
			select {
			case <-ctx.Done():
				yield(TailItem{}, ctx.Err())
				return
			case <-time.After(wait):
			}
			wait = min(wait*2, cfg.maxWait)
		}
	}
}

var errStop = errors.New("stop")

func (s *Service) tailOnce(ctx context.Context, r *telescopev1.TailLogsRequest, columns *[]*telescopev1.LogColumn, yield func(TailItem, error) bool) (bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := s.Tail(ctx, r)
	if err != nil {
		return false, err
	}
	got := false
	for {
		msg, err := stream.Recv()
		if err != nil {
			return got, err
		}
		got = true
		if t := msg.GetResumeToken(); t != "" {
			r.ResumeToken = t
		}
		switch ev := msg.GetEvent().(type) {
		case *telescopev1.TailLogsResponse_Rows:
			if cols := ev.Rows.GetColumns(); len(cols) > 0 {
				*columns = cols
			}
			for _, raw := range ev.Rows.GetRows() {
				row := rowOf(*columns, raw)
				if !yield(TailItem{Row: &row}, nil) {
					return got, errStop
				}
			}
		case *telescopev1.TailLogsResponse_Gap:
			if !yield(TailItem{Gap: ev.Gap}, nil) {
				return got, errStop
			}
		}
	}
}
