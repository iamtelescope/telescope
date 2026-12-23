package guardrails

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.GuardrailServiceClient
}

func New(srv telescopev1.GuardrailServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetGuardrailsRequest, opts ...grpc.CallOption) (*telescopev1.Guardrails, error) {
	return s.Srv.GetGuardrails(ctx, req, opts...)
}

func (s *Service) GetDefaults(ctx context.Context, req *telescopev1.GetDefaultGuardrailsRequest, opts ...grpc.CallOption) (*telescopev1.Guardrails, error) {
	return s.Srv.GetDefaultGuardrails(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateGuardrailsRequest, opts ...grpc.CallOption) (*telescopev1.Guardrails, error) {
	return s.Srv.UpdateGuardrails(ctx, req, opts...)
}

func (s *Service) ListUsage(ctx context.Context, req *telescopev1.ListGuardrailUsageRequest, opts ...grpc.CallOption) (*telescopev1.ListGuardrailUsageResponse, error) {
	return s.Srv.ListGuardrailUsage(ctx, req, opts...)
}

func (s *Service) ListUsageAll(ctx context.Context, req *telescopev1.ListGuardrailUsageRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.GuardrailUsage, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListGuardrailUsageRequest, t string) { r.PageToken = t },
		(*telescopev1.ListGuardrailUsageRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListGuardrailUsageRequest) (*telescopev1.ListGuardrailUsageResponse, error) {
			return s.ListUsage(ctx, r, opts...)
		},
		(*telescopev1.ListGuardrailUsageResponse).GetCounters,
	)
}

func (s *Service) Quota(ctx context.Context, req *telescopev1.GetQuotaRequest, opts ...grpc.CallOption) (*telescopev1.Quota, error) {
	return s.Srv.GetQuota(ctx, req, opts...)
}

func (s *Service) ListOverrides(ctx context.Context, req *telescopev1.ListGuardrailOverridesRequest, opts ...grpc.CallOption) (*telescopev1.ListGuardrailOverridesResponse, error) {
	return s.Srv.ListGuardrailOverrides(ctx, req, opts...)
}

func (s *Service) ListOverridesAll(ctx context.Context, req *telescopev1.ListGuardrailOverridesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.GuardrailOverride, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListGuardrailOverridesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListGuardrailOverridesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListGuardrailOverridesRequest) (*telescopev1.ListGuardrailOverridesResponse, error) {
			return s.ListOverrides(ctx, r, opts...)
		},
		(*telescopev1.ListGuardrailOverridesResponse).GetGuardrailOverrides,
	)
}

func (s *Service) GetOverride(ctx context.Context, req *telescopev1.GetGuardrailOverrideRequest, opts ...grpc.CallOption) (*telescopev1.GuardrailOverride, error) {
	return s.Srv.GetGuardrailOverride(ctx, req, opts...)
}

func (s *Service) CreateOverride(ctx context.Context, req *telescopev1.CreateGuardrailOverrideRequest, opts ...grpc.CallOption) (*telescopev1.GuardrailOverride, error) {
	return s.Srv.CreateGuardrailOverride(ctx, req, opts...)
}

func (s *Service) UpdateOverride(ctx context.Context, req *telescopev1.UpdateGuardrailOverrideRequest, opts ...grpc.CallOption) (*telescopev1.GuardrailOverride, error) {
	return s.Srv.UpdateGuardrailOverride(ctx, req, opts...)
}

func (s *Service) DeleteOverride(ctx context.Context, req *telescopev1.DeleteGuardrailOverrideRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteGuardrailOverride(ctx, req, opts...)
	return err
}

func (s *Service) GetSystem(ctx context.Context, req *telescopev1.GetSystemGuardrailsRequest, opts ...grpc.CallOption) (*telescopev1.SystemGuardrails, error) {
	return s.Srv.GetSystemGuardrails(ctx, req, opts...)
}

func (s *Service) UpdateSystem(ctx context.Context, req *telescopev1.UpdateSystemGuardrailsRequest, opts ...grpc.CallOption) (*telescopev1.SystemGuardrails, error) {
	return s.Srv.UpdateSystemGuardrails(ctx, req, opts...)
}

func (s *Service) ListSystemOverrides(ctx context.Context, req *telescopev1.ListSystemGuardrailOverridesRequest, opts ...grpc.CallOption) (*telescopev1.ListSystemGuardrailOverridesResponse, error) {
	return s.Srv.ListSystemGuardrailOverrides(ctx, req, opts...)
}

func (s *Service) ListSystemOverridesAll(ctx context.Context, req *telescopev1.ListSystemGuardrailOverridesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.SystemGuardrailOverride, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListSystemGuardrailOverridesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListSystemGuardrailOverridesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListSystemGuardrailOverridesRequest) (*telescopev1.ListSystemGuardrailOverridesResponse, error) {
			return s.ListSystemOverrides(ctx, r, opts...)
		},
		(*telescopev1.ListSystemGuardrailOverridesResponse).GetSystemGuardrailOverrides,
	)
}

func (s *Service) GetSystemOverride(ctx context.Context, req *telescopev1.GetSystemGuardrailOverrideRequest, opts ...grpc.CallOption) (*telescopev1.SystemGuardrailOverride, error) {
	return s.Srv.GetSystemGuardrailOverride(ctx, req, opts...)
}

func (s *Service) CreateSystemOverride(ctx context.Context, req *telescopev1.CreateSystemGuardrailOverrideRequest, opts ...grpc.CallOption) (*telescopev1.SystemGuardrailOverride, error) {
	return s.Srv.CreateSystemGuardrailOverride(ctx, req, opts...)
}

func (s *Service) UpdateSystemOverride(ctx context.Context, req *telescopev1.UpdateSystemGuardrailOverrideRequest, opts ...grpc.CallOption) (*telescopev1.SystemGuardrailOverride, error) {
	return s.Srv.UpdateSystemGuardrailOverride(ctx, req, opts...)
}

func (s *Service) DeleteSystemOverride(ctx context.Context, req *telescopev1.DeleteSystemGuardrailOverrideRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteSystemGuardrailOverride(ctx, req, opts...)
	return err
}

func (s *Service) SystemQuota(ctx context.Context, req *telescopev1.GetSystemQuotaRequest, opts ...grpc.CallOption) (*telescopev1.SystemQuota, error) {
	return s.Srv.GetSystemQuota(ctx, req, opts...)
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListGuardrailsRequest, opts ...grpc.CallOption) (*telescopev1.ListGuardrailsResponse, error) {
	return s.Srv.ListGuardrails(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListGuardrailsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Guardrails, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListGuardrailsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListGuardrailsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListGuardrailsRequest) (*telescopev1.ListGuardrailsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListGuardrailsResponse).GetGuardrails,
	)
}
