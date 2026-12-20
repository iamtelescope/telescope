package serviceaccounts

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.ServiceAccountServiceClient
}

func New(srv telescopev1.ServiceAccountServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListServiceAccountsRequest, opts ...grpc.CallOption) (*telescopev1.ListServiceAccountsResponse, error) {
	return s.Srv.ListServiceAccounts(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListServiceAccountsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.ServiceAccount, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListServiceAccountsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListServiceAccountsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListServiceAccountsRequest) (*telescopev1.ListServiceAccountsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListServiceAccountsResponse).GetServiceAccounts,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetServiceAccountRequest, opts ...grpc.CallOption) (*telescopev1.ServiceAccount, error) {
	return s.Srv.GetServiceAccount(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateServiceAccountRequest, opts ...grpc.CallOption) (*telescopev1.ServiceAccount, error) {
	return s.Srv.CreateServiceAccount(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateServiceAccountRequest, opts ...grpc.CallOption) (*telescopev1.ServiceAccount, error) {
	return s.Srv.UpdateServiceAccount(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteServiceAccountRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteServiceAccount(ctx, req, opts...)
	return err
}

func (s *Service) ListTokens(ctx context.Context, req *telescopev1.ListServiceAccountTokensRequest, opts ...grpc.CallOption) (*telescopev1.ListServiceAccountTokensResponse, error) {
	return s.Srv.ListServiceAccountTokens(ctx, req, opts...)
}

func (s *Service) ListTokensAll(ctx context.Context, req *telescopev1.ListServiceAccountTokensRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Token, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListServiceAccountTokensRequest, t string) { r.PageToken = t },
		(*telescopev1.ListServiceAccountTokensRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListServiceAccountTokensRequest) (*telescopev1.ListServiceAccountTokensResponse, error) {
			return s.ListTokens(ctx, r, opts...)
		},
		(*telescopev1.ListServiceAccountTokensResponse).GetTokens,
	)
}

func (s *Service) CreateToken(ctx context.Context, req *telescopev1.CreateServiceAccountTokenRequest, opts ...grpc.CallOption) (*telescopev1.Token, error) {
	return s.Srv.CreateServiceAccountToken(ctx, req, opts...)
}

func (s *Service) DeleteToken(ctx context.Context, req *telescopev1.DeleteServiceAccountTokenRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteServiceAccountToken(ctx, req, opts...)
	return err
}

func (s *Service) Orphaned(ctx context.Context, req *telescopev1.GetOrphanedServiceAccountsRequest, opts ...grpc.CallOption) (*telescopev1.OrphanedServiceAccounts, error) {
	return s.Srv.GetOrphanedServiceAccounts(ctx, req, opts...)
}
