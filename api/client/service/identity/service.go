package identity

import (
	"context"

	"google.golang.org/grpc"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.IdentityServiceClient
}

func New(srv telescopev1.IdentityServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) WhoAmI(ctx context.Context, req *telescopev1.WhoAmiRequest, opts ...grpc.CallOption) (*telescopev1.WhoAmiResponse, error) {
	return s.Srv.WhoAmi(ctx, req, opts...)
}

func (s *Service) Version(ctx context.Context, req *telescopev1.GetVersionRequest, opts ...grpc.CallOption) (*telescopev1.GetVersionResponse, error) {
	return s.Srv.GetVersion(ctx, req, opts...)
}
