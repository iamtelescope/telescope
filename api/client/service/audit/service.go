package audit

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.AuditServiceClient
}

func New(srv telescopev1.AuditServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListAuditEventsRequest, opts ...grpc.CallOption) (*telescopev1.ListAuditEventsResponse, error) {
	return s.Srv.ListAuditEvents(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListAuditEventsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.AuditEvent, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListAuditEventsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListAuditEventsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListAuditEventsRequest) (*telescopev1.ListAuditEventsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListAuditEventsResponse).GetAuditEvents,
	)
}

func (s *Service) FilterSchema(ctx context.Context, req *telescopev1.GetAuditFilterSchemaRequest, opts ...grpc.CallOption) (*telescopev1.AuditFilterSchema, error) {
	return s.Srv.GetAuditFilterSchema(ctx, req, opts...)
}
