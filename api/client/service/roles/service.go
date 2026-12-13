package roles

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.RoleServiceClient
}

func New(srv telescopev1.RoleServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListRolesRequest, opts ...grpc.CallOption) (*telescopev1.ListRolesResponse, error) {
	return s.Srv.ListRoles(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListRolesRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Role, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListRolesRequest, t string) { r.PageToken = t },
		(*telescopev1.ListRolesRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListRolesRequest) (*telescopev1.ListRolesResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListRolesResponse).GetRoles,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetRoleRequest, opts ...grpc.CallOption) (*telescopev1.Role, error) {
	return s.Srv.GetRole(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateRoleRequest, opts ...grpc.CallOption) (*telescopev1.Role, error) {
	return s.Srv.CreateRole(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateRoleRequest, opts ...grpc.CallOption) (*telescopev1.Role, error) {
	return s.Srv.UpdateRole(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteRoleRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteRole(ctx, req, opts...)
	return err
}

func (s *Service) ListPermissions(ctx context.Context, req *telescopev1.ListPermissionsRequest, opts ...grpc.CallOption) (*telescopev1.ListPermissionsResponse, error) {
	return s.Srv.ListPermissions(ctx, req, opts...)
}

func (s *Service) ListPermissionsAll(ctx context.Context, req *telescopev1.ListPermissionsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Permission, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListPermissionsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListPermissionsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListPermissionsRequest) (*telescopev1.ListPermissionsResponse, error) {
			return s.ListPermissions(ctx, r, opts...)
		},
		(*telescopev1.ListPermissionsResponse).GetPermissions,
	)
}
