package grpcapi

import (
	"context"
	"errors"
	"math"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
)

func statusToProto(st datasources.Status) *telescopev1.DataSourceStatus {
	out := &telescopev1.DataSourceStatus{
		Kind:           kindToProto(st.Kind),
		Replica:        st.Replica,
		RunningQueries: int32(st.RunningQueries),
		Blocks:         make([]*telescopev1.StatusBlock, 0, len(st.Blocks)),
	}
	if st.MaxConcurrent != nil {
		n := int32(*st.MaxConcurrent)
		out.MaxConcurrent = &n
	}
	if p := st.Pool; p != nil {
		out.Pool = &telescopev1.ConnectionPoolStatus{
			Open:          p.Open,
			Busy:          int32(p.InUse),
			Idle:          int32(p.Idle),
			MaxOpen:       int32(p.MaxOpen),
			QueryCount:    int64(p.Queries),
			LastUseTime:   optionalTime(p.LastUsedAt),
			LastError:     p.LastError,
			LastErrorTime: optionalTime(p.LastErrorAt),
		}
	}
	if c := st.Connection; c != nil {
		out.ConnectionLoad = &telescopev1.ConnectionLoad{
			RunningQueries: int32(c.RunningQueries),
			MaxConcurrent:  int32(c.MaxConcurrent),
		}
	}
	for _, b := range st.Blocks {
		block := &telescopev1.StatusBlock{
			Key:    b.Key,
			Title:  b.Title,
			Error:  b.Error,
			Items:  make([]*telescopev1.StatusItem, 0, len(b.Items)),
			Charts: make([]*telescopev1.StatusChart, 0, len(b.Charts)),
		}
		for _, it := range b.Items {
			block.Items = append(block.Items, &telescopev1.StatusItem{Label: it.Label, Value: it.Value, Note: it.Note, Warning: it.Warn})
		}
		for _, c := range b.Charts {
			chart := &telescopev1.StatusChart{Key: c.Key, Title: c.Title, Timestamps: c.Timestamps, Stacked: c.Stacked}
			for _, s := range c.Series {
				values := make([]float64, len(s.Data))
				for i, v := range s.Data {
					if v == nil {
						values[i] = math.NaN()
					} else {
						values[i] = *v
					}
				}
				chart.Series = append(chart.Series, &telescopev1.StatusSeries{Name: s.Name, Values: values})
			}
			block.Charts = append(block.Charts, chart)
		}
		out.Blocks = append(out.Blocks, block)
	}
	return out
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

var collectorStates = map[string]telescopev1.KubernetesCollectorState{
	datasources.CollectorRunning: telescopev1.KubernetesCollectorState_KUBERNETES_COLLECTOR_STATE_RUNNING,
	datasources.CollectorStale:   telescopev1.KubernetesCollectorState_KUBERNETES_COLLECTOR_STATE_STALE,
	datasources.CollectorAbsent:  telescopev1.KubernetesCollectorState_KUBERNETES_COLLECTOR_STATE_ABSENT,
}

func metadataStatusToProto(st datasources.MetadataStatus) *telescopev1.KubernetesMetadataStatus {
	out := &telescopev1.KubernetesMetadataStatus{
		Ready:               st.Ready,
		Collected:           st.Collected,
		TotalContextCount:   int32(st.TotalContexts),
		ReadyContextCount:   int32(st.ReadyContexts),
		PendingContexts:     st.Pending,
		PendingContextCount: int32(st.PendingTotal),
		FailedContextCount:  int32(st.FailedTotal),
		Collector:           collectorStates[st.Collector],
	}
	if st.CollectorSeenAt != nil {
		out.CollectorSeenTime = timestamppb.New(*st.CollectorSeenAt)
	}
	for _, f := range st.Failed {
		out.FailedContexts = append(out.FailedContexts, &telescopev1.KubernetesContextError{Context: f.Context, Error: f.Error})
	}
	return out
}

func (s *connectionService) GetConnectionStatus(ctx context.Context, req *telescopev1.GetConnectionStatusRequest) (*telescopev1.DataSourceStatus, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.tester.ConnectionStatus(ctx, caller, req.GetSlug())
	if err != nil {
		var dsErr *servicesdomain.DataSourceError
		if errors.As(err, &dsErr) {
			err = &connectionBrowseFailed{message: dsErr.Error()}
		}
		if errors.Is(err, servicesdomain.ErrUnsupportedKind) {
			return nil, status.Error(codes.FailedPrecondition, "this kind of connection has no status")
		}
		return nil, s.fail(ctx, err)
	}
	return statusToProto(st), nil
}

func (s *sourceService) GetSourceStatus(ctx context.Context, req *telescopev1.GetSourceStatusRequest) (*telescopev1.DataSourceStatus, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.sources.GetStatus(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return statusToProto(st), nil
}

func (s *sourceService) GetKubernetesMetadataStatus(ctx context.Context, req *telescopev1.GetKubernetesMetadataStatusRequest) (*telescopev1.KubernetesMetadataStatus, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.sources.GetMetadataStatus(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if st == nil {
		return nil, status.Error(codes.FailedPrecondition, "the source is not a Kubernetes source")
	}
	return metadataStatusToProto(*st), nil
}
