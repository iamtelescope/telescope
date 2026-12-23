package users

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.UserServiceClient
}

func New(srv telescopev1.UserServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListUsersRequest, opts ...grpc.CallOption) (*telescopev1.ListUsersResponse, error) {
	return s.Srv.ListUsers(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListUsersRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.User, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListUsersRequest, t string) { r.PageToken = t },
		(*telescopev1.ListUsersRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListUsersRequest) (*telescopev1.ListUsersResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListUsersResponse).GetUsers,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetUserRequest, opts ...grpc.CallOption) (*telescopev1.User, error) {
	return s.Srv.GetUser(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateUserRequest, opts ...grpc.CallOption) (*telescopev1.User, error) {
	return s.Srv.CreateUser(ctx, req, opts...)
}

func (s *Service) SetActive(ctx context.Context, req *telescopev1.SetUserActiveRequest, opts ...grpc.CallOption) (*telescopev1.User, error) {
	return s.Srv.SetUserActive(ctx, req, opts...)
}

func (s *Service) SetManager(ctx context.Context, req *telescopev1.SetUserManagerRequest, opts ...grpc.CallOption) (*telescopev1.User, error) {
	return s.Srv.SetUserManager(ctx, req, opts...)
}

func (s *Service) RegenerateInvite(ctx context.Context, req *telescopev1.RegenerateInviteRequest, opts ...grpc.CallOption) (*telescopev1.User, error) {
	return s.Srv.RegenerateInvite(ctx, req, opts...)
}
