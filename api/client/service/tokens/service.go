package tokens

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.TokenServiceClient
}

func New(srv telescopev1.TokenServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListTokensRequest, opts ...grpc.CallOption) (*telescopev1.ListTokensResponse, error) {
	return s.Srv.ListTokens(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListTokensRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Token, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListTokensRequest, t string) { r.PageToken = t },
		(*telescopev1.ListTokensRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListTokensRequest) (*telescopev1.ListTokensResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListTokensResponse).GetTokens,
	)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateTokenRequest, opts ...grpc.CallOption) (*telescopev1.Token, error) {
	return s.Srv.CreateToken(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteTokenRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteToken(ctx, req, opts...)
	return err
}

func (s *Service) ListPermissions(ctx context.Context, req *telescopev1.ListTokenPermissionsRequest, opts ...grpc.CallOption) (*telescopev1.ListTokenPermissionsResponse, error) {
	return s.Srv.ListTokenPermissions(ctx, req, opts...)
}

func (s *Service) ListPermissionsAll(ctx context.Context, req *telescopev1.ListTokenPermissionsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.TokenPermission, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListTokenPermissionsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListTokenPermissionsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListTokenPermissionsRequest) (*telescopev1.ListTokenPermissionsResponse, error) {
			return s.ListPermissions(ctx, r, opts...)
		},
		(*telescopev1.ListTokenPermissionsResponse).GetTokenPermissions,
	)
}
