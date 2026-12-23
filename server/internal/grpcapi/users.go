package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
)

type userService struct {
	telescopev1.UnimplementedUserServiceServer
	rbac   rbacdomain.Service
	users  usersdomain.Service
	logger *slog.Logger
}

var userErrors = append(errorTable{
	{match: as[*rbacdomain.ForbiddenError](), code: codes.PermissionDenied, errText: true},
	{match: is(usersdomain.ErrForbidden), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(usersdomain.ErrNotFound), code: codes.NotFound, message: "user not found"},
	{match: is(usersdomain.ErrUsernameTaken), code: codes.AlreadyExists, reason: telescopev1.ErrorReason_ALREADY_EXISTS, message: "a user or service account with this username already exists"},
	{match: is(usersdomain.ErrCannotActOnSelf), code: codes.FailedPrecondition, reason: telescopev1.ErrorReason_CANNOT_ACT_ON_SELF, message: "cannot perform this action on your own account"},
	{match: is(usersdomain.ErrNotLocalUser), code: codes.FailedPrecondition, reason: telescopev1.ErrorReason_NOT_LOCAL_USER, message: "only local users can be issued an invite code"},
}, rbacErrors...)

func userFieldPath(key string) string {
	return "user." + key
}

func (s *userService) fail(ctx context.Context, err error) error {
	return userErrors.status(ctx, s.logger, err)
}

func toProtoUser(u rbacdomain.UserAccess, code string) *telescopev1.User {
	out := &telescopev1.User{
		Username:   u.Username,
		Uid:        u.UID,
		FirstName:  u.FirstName,
		LastName:   u.LastName,
		Active:     u.IsActive,
		Provider:   u.Provider,
		CreateTime: timestamppb.New(u.CreatedAt),
		UpdateTime: timestamppb.New(u.UpdatedAt),
		Etag:       u.Etag,
		Manager:    managerOut(u.ManagedBy),
	}
	if u.LastLogin != nil {
		out.LastLoginTime = timestamppb.New(*u.LastLogin)
	}
	if u.Pending {
		out.Invite = &telescopev1.UserInvite{Code: code, Expired: u.InviteExpired}
		if u.InviteExpiresAt != nil {
			out.Invite.ExpireTime = timestamppb.New(*u.InviteExpiresAt)
		}
	}
	return out
}

func (s *userService) ListUsers(ctx context.Context, req *telescopev1.ListUsersRequest) (*telescopev1.ListUsersResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListUsers",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.rbac.ListUsers(ctx, caller, rbacdomain.UserListQuery{ListQuery: rbacdomain.ListQuery{
		Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page,
	}})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListUsersResponse{Users: make([]*telescopev1.User, 0, len(res.Items))}
	for _, u := range res.Items {
		out.Users = append(out.Users, toProtoUser(u, ""))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *userService) GetUser(ctx context.Context, req *telescopev1.GetUserRequest) (*telescopev1.User, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.rbac.GetUser(ctx, caller, req.GetUsername())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoUser(u, ""), nil
}

func (s *userService) CreateUser(ctx context.Context, req *telescopev1.CreateUserRequest) (*telescopev1.User, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := req.GetUser()
	res, fieldErrs, err := s.users.CreateInvited(ctx, caller, usersdomain.CreateInvitedInput{
		Username:  in.GetUsername(),
		FirstName: in.GetFirstName(),
		LastName:  in.GetLastName(),
		ManagedBy: managerSent(in, nil),
		Inactive:  req.Active != nil && !req.GetActive(),
	})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, userFieldPath)
	}
	return toProtoUser(res.User, res.Code), nil
}

func (s *userService) SetUserActive(ctx context.Context, req *telescopev1.SetUserActiveRequest) (*telescopev1.User, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	u, err := s.users.SetActive(ctx, caller, req.GetUsername(), req.GetActive(), req.GetEtag())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoUser(u, ""), nil
}

func (s *userService) RegenerateInvite(ctx context.Context, req *telescopev1.RegenerateInviteRequest) (*telescopev1.User, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	res, err := s.users.RegenerateInvite(ctx, caller, req.GetUsername(), req.GetEtag())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoUser(res.User, res.Code), nil
}

func (s *userService) SetUserManager(ctx context.Context, req *telescopev1.SetUserManagerRequest) (*telescopev1.User, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	u, fieldErrs, err := s.users.SetManager(ctx, caller, req.GetUsername(), req.GetManager(), req.GetEtag())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(key string) string { return key })
	}
	return toProtoUser(u, ""), nil
}
