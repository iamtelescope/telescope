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

func (s *Service) SetManager(ctx context.Context, req *telescopev1.SetRoleBindingManagerRequest, opts ...grpc.CallOption) (*telescopev1.RoleBinding, error) {
	return s.Srv.SetRoleBindingManager(ctx, req, opts...)
}

func (s *Service) Set(ctx context.Context, req *telescopev1.SetRoleBindingsRequest, opts ...grpc.CallOption) (*telescopev1.SetRoleBindingsResponse, error) {
	return s.Srv.SetRoleBindings(ctx, req, opts...)
}

func (s *Service) ListGrantable(ctx context.Context, req *telescopev1.ListGrantableRolesRequest, opts ...grpc.CallOption) (*telescopev1.ListGrantableRolesResponse, error) {
	return s.Srv.ListGrantableRoles(ctx, req, opts...)
}

func (s *Service) ListGrantableAll(ctx context.Context, req *telescopev1.ListGrantableRolesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.GrantableRole, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListGrantableRolesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListGrantableRolesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListGrantableRolesRequest) (*telescopev1.ListGrantableRolesResponse, error) {
			return s.ListGrantable(ctx, r, opts...)
		},
		(*telescopev1.ListGrantableRolesResponse).GetGrantableRoles,
	)
}

func (s *Service) ListSubjects(ctx context.Context, req *telescopev1.ListSubjectsRequest, opts ...grpc.CallOption) (*telescopev1.ListSubjectsResponse, error) {
	return s.Srv.ListSubjects(ctx, req, opts...)
}

func (s *Service) ListSubjectsAll(ctx context.Context, req *telescopev1.ListSubjectsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.SubjectSummary, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListSubjectsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListSubjectsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListSubjectsRequest) (*telescopev1.ListSubjectsResponse, error) {
			return s.ListSubjects(ctx, r, opts...)
		},
		(*telescopev1.ListSubjectsResponse).GetSubjects,
	)
}
