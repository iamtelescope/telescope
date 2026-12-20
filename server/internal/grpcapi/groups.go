package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
)

type groupService struct {
	telescopev1.UnimplementedGroupServiceServer
	rbac   rbacdomain.Service
	logger *slog.Logger
}

var memberKinds = []telescopev1.SubjectKind{
	telescopev1.SubjectKind_SUBJECT_KIND_USER,
	telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT,
}

func (s *groupService) fail(ctx context.Context, err error) error {
	return rbacErrors.status(ctx, s.logger, err)
}

func toProtoGroup(g rbacdomain.Group) *telescopev1.Group {
	return &telescopev1.Group{
		Slug:        g.Slug,
		Uid:         g.UID,
		Name:        g.Name,
		MemberCount: int32(g.UserCount),
		Etag:        g.Etag,
		CreateTime:  timestamppb.New(g.CreatedAt),
		UpdateTime:  timestamppb.New(g.UpdatedAt),
	}
}

func groupFieldPath(key string) string {
	return pathOr(map[string]string{"name": "group.name", "slug": "group.slug"}, key)
}

func (s *groupService) ListGroups(ctx context.Context, req *telescopev1.ListGroupsRequest) (*telescopev1.ListGroupsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	q := rbacdomain.GroupListQuery{ListQuery: rbacdomain.ListQuery{Filter: req.GetFilter(), OrderBy: req.GetOrderBy()}}
	params := []string{req.GetFilter()}
	if m := req.GetMember(); m != nil {
		if errs := checkSubject(m, "member", memberKinds...); len(errs) > 0 {
			return nil, invalidArgument(errs)
		}
		member := subjectFromProto(m)
		q.Member = &member
		params = append(params, member.Kind, member.Name)
	}
	plan, err := planList(listRequest{
		method:  "ListGroups",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  params,
	})
	if err != nil {
		return nil, err
	}
	q.Page = plan.Page
	res, err := s.rbac.ListGroups(ctx, caller, q)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListGroupsResponse{Groups: make([]*telescopev1.Group, 0, len(res.Items))}
	for _, g := range res.Items {
		out.Groups = append(out.Groups, toProtoGroup(g))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *groupService) GetGroup(ctx context.Context, req *telescopev1.GetGroupRequest) (*telescopev1.Group, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	g, err := s.rbac.GetGroup(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoGroup(g), nil
}

func (s *groupService) CreateGroup(ctx context.Context, req *telescopev1.CreateGroupRequest) (*telescopev1.Group, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := req.GetGroup()
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	g, fieldErrs, err := s.rbac.CreateGroup(ctx, caller, rbacdomain.CreateGroupInput{Slug: in.GetSlug(), Name: in.GetName()})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, groupFieldPath)
	}
	return toProtoGroup(g), nil
}

func (s *groupService) UpdateGroup(ctx context.Context, req *telescopev1.UpdateGroupRequest) (*telescopev1.Group, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetGroup()
	m, err := requestMask(sent, req.GetUpdateMask(), "group")
	if err != nil {
		return nil, err
	}
	if !m.covers("name") {
		g, err := s.rbac.GetGroup(audit.Attempting(ctx, audit.GroupUpdate), caller, sent.GetSlug())
		if err != nil {
			return nil, s.fail(ctx, err)
		}
		if err := conditional.Check(sent.GetEtag(), g.Etag); err != nil {
			return nil, s.fail(ctx, err)
		}
		return toProtoGroup(g), nil
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	g, fieldErrs, err := s.rbac.UpdateGroupName(ctx, caller, sent.GetSlug(), sent.GetName(), sent.GetEtag())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, groupFieldPath)
	}
	return toProtoGroup(g), nil
}

func (s *groupService) DeleteGroup(ctx context.Context, req *telescopev1.DeleteGroupRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	if err := s.rbac.DeleteGroup(ctx, caller, req.GetSlug(), req.GetEtag()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *groupService) ListGroupMembers(ctx context.Context, req *telescopev1.ListGroupMembersRequest) (*telescopev1.ListGroupMembersResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListGroupMembers",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetGroup(), req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.rbac.ListGroupMembers(ctx, caller, req.GetGroup(), rbacdomain.ListQuery{Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListGroupMembersResponse{GroupMembers: make([]*telescopev1.GroupMember, 0, len(res.Items))}
	for _, m := range res.Items {
		out.GroupMembers = append(out.GroupMembers, &telescopev1.GroupMember{
			Subject:    subjectToProto(rolebinding.Subject{Kind: m.Kind, Name: m.Username}),
			CreateTime: timestamppb.New(m.JoinedAt),
		})
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func membersFromProto(in []*telescopev1.Subject) []rolebinding.Subject {
	out := make([]rolebinding.Subject, 0, len(in))
	for _, m := range in {
		kind, ok := subjectKindNames[m.GetKind()]
		if !ok && m.GetKind() != telescopev1.SubjectKind_SUBJECT_KIND_UNSPECIFIED {
			kind = m.GetKind().String()
		}
		out = append(out, rolebinding.Subject{Kind: kind, Name: m.GetName()})
	}
	return out
}

func (s *groupService) changeMembers(ctx context.Context, group string, in []*telescopev1.Subject, add bool) error {
	caller, err := callerFrom(ctx)
	if err != nil {
		return err
	}
	members := membersFromProto(in)
	var fieldErrs rbacdomain.FieldErrors
	if add {
		fieldErrs, err = s.rbac.AddGroupMembers(ctx, caller, group, members)
	} else {
		fieldErrs, err = s.rbac.RemoveGroupMembers(ctx, caller, group, members)
	}
	if err != nil {
		return s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return invalidArgument(fieldErrs)
	}
	return nil
}

func (s *groupService) AddGroupMembers(ctx context.Context, req *telescopev1.AddGroupMembersRequest) (*telescopev1.AddGroupMembersResponse, error) {
	if err := s.changeMembers(ctx, req.GetGroup(), req.GetMembers(), true); err != nil {
		return nil, err
	}
	return &telescopev1.AddGroupMembersResponse{}, nil
}

func (s *groupService) RemoveGroupMembers(ctx context.Context, req *telescopev1.RemoveGroupMembersRequest) (*telescopev1.RemoveGroupMembersResponse, error) {
	if err := s.changeMembers(ctx, req.GetGroup(), req.GetMembers(), false); err != nil {
		return nil, err
	}
	return &telescopev1.RemoveGroupMembersResponse{}, nil
}
