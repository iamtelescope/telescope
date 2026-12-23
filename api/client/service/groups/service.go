package groups

import (
	"context"
	"iter"

	"google.golang.org/grpc"

	"github.com/iamtelescope/telescope/api/client/internal/pager"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

type Service struct {
	Srv telescopev1.GroupServiceClient
}

func New(srv telescopev1.GroupServiceClient) *Service {
	return &Service{Srv: srv}
}

func (s *Service) List(ctx context.Context, req *telescopev1.ListGroupsRequest, opts ...grpc.CallOption) (*telescopev1.ListGroupsResponse, error) {
	return s.Srv.ListGroups(ctx, req, opts...)
}

func (s *Service) ListAll(ctx context.Context, req *telescopev1.ListGroupsRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.Group, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListGroupsRequest, t string) { r.PageToken = t },
		(*telescopev1.ListGroupsRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListGroupsRequest) (*telescopev1.ListGroupsResponse, error) {
			return s.List(ctx, r, opts...)
		},
		(*telescopev1.ListGroupsResponse).GetGroups,
	)
}

func (s *Service) Get(ctx context.Context, req *telescopev1.GetGroupRequest, opts ...grpc.CallOption) (*telescopev1.Group, error) {
	return s.Srv.GetGroup(ctx, req, opts...)
}

func (s *Service) Create(ctx context.Context, req *telescopev1.CreateGroupRequest, opts ...grpc.CallOption) (*telescopev1.Group, error) {
	return s.Srv.CreateGroup(ctx, req, opts...)
}

func (s *Service) Update(ctx context.Context, req *telescopev1.UpdateGroupRequest, opts ...grpc.CallOption) (*telescopev1.Group, error) {
	return s.Srv.UpdateGroup(ctx, req, opts...)
}

func (s *Service) Delete(ctx context.Context, req *telescopev1.DeleteGroupRequest, opts ...grpc.CallOption) error {
	_, err := s.Srv.DeleteGroup(ctx, req, opts...)
	return err
}

func (s *Service) ListMembers(ctx context.Context, req *telescopev1.ListGroupMembersRequest, opts ...grpc.CallOption) (*telescopev1.ListGroupMembersResponse, error) {
	return s.Srv.ListGroupMembers(ctx, req, opts...)
}

func (s *Service) ListMembersAll(ctx context.Context, req *telescopev1.ListGroupMembersRequest, opts ...grpc.CallOption) iter.Seq2[*telescopev1.GroupMember, error] {
	return pager.All(ctx, req,
		func(r *telescopev1.ListGroupMembersRequest, t string) { r.PageToken = t },
		(*telescopev1.ListGroupMembersRequest).GetPageToken,
		func(ctx context.Context, r *telescopev1.ListGroupMembersRequest) (*telescopev1.ListGroupMembersResponse, error) {
			return s.ListMembers(ctx, r, opts...)
		},
		(*telescopev1.ListGroupMembersResponse).GetGroupMembers,
	)
}

func (s *Service) AddMembers(ctx context.Context, req *telescopev1.AddGroupMembersRequest, opts ...grpc.CallOption) (*telescopev1.AddGroupMembersResponse, error) {
	return s.Srv.AddGroupMembers(ctx, req, opts...)
}

func (s *Service) SetMembers(ctx context.Context, req *telescopev1.SetGroupMembersRequest, opts ...grpc.CallOption) (*telescopev1.SetGroupMembersResponse, error) {
	return s.Srv.SetGroupMembers(ctx, req, opts...)
}

func (s *Service) RemoveMembers(ctx context.Context, req *telescopev1.RemoveGroupMembersRequest, opts ...grpc.CallOption) (*telescopev1.RemoveGroupMembersResponse, error) {
	return s.Srv.RemoveGroupMembers(ctx, req, opts...)
}
