package settings

import (
	"context"

	"google.golang.org/grpc"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.SystemSettingsServiceClient
}

func New(srv telescopev1.SystemSettingsServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetSystemSettingsRequest, opts ...grpc.CallOption) (*telescopev1.SystemSettings, error) {
	return s.Srv.GetSystemSettings(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateSystemSettingsRequest, opts ...grpc.CallOption) (*telescopev1.SystemSettings, error) {
	return s.Srv.UpdateSystemSettings(ctx, req, opts...)
}
