package oauthgrants

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.OAuthGrantServiceClient
}

func New(srv telescopev1.OAuthGrantServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListOAuthGrantsRequest, opts ...grpc.CallOption) (*telescopev1.ListOAuthGrantsResponse, error) {
	return s.Srv.ListOAuthGrants(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListOAuthGrantsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.OAuthGrant, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListOAuthGrantsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListOAuthGrantsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListOAuthGrantsRequest) (*telescopev1.ListOAuthGrantsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListOAuthGrantsResponse).GetOauthGrants,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetOAuthGrantRequest, opts ...grpc.CallOption) (*telescopev1.OAuthGrant, error) {
	return s.Srv.GetOAuthGrant(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateOAuthGrantRequest, opts ...grpc.CallOption) (*telescopev1.OAuthGrant, error) {
	return s.Srv.UpdateOAuthGrant(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteOAuthGrantRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteOAuthGrant(ctx, req, opts...)
	return err
}
