package access

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.AccessServiceClient
}

func New(srv telescopev1.AccessServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListRoleBindingsRequest, opts ...grpc.CallOption) (*telescopev1.ListRoleBindingsResponse, error) {
	return s.Srv.ListRoleBindings(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListRoleBindingsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.RoleBinding, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListRoleBindingsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListRoleBindingsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListRoleBindingsRequest) (*telescopev1.ListRoleBindingsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListRoleBindingsResponse).GetRoleBindings,
	)
}

func (s *Service) Grant(ctx context.Context, req *telescopev1.GrantRoleRequest, opts ...grpc.CallOption) (*telescopev1.RoleBinding, error) {
	return s.Srv.GrantRole(ctx, req, opts...)
}

func (s *Service) Revoke(ctx context.Context, req *telescopev1.RevokeRoleRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.RevokeRole(ctx, req, opts...)
	return err
}
