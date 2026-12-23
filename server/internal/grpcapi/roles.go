package grpcapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	"github.com/iamtelescope/telescope/internal/rbac"
)

type roleService struct {
	telescopev1.UnimplementedRoleServiceServer
	rbac   rbacdomain.Service
	roles  rolesdomain.Service
	logger *slog.Logger
}

var rbacErrors = errorTable{
	{match: as[*rbacdomain.ForbiddenError](), code: codes.PermissionDenied, errText: true},
	{match: is(rbacdomain.ErrForbidden), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(rbacdomain.ErrRoleNotFound), code: codes.NotFound, message: "role not found"},
	{match: is(rbacdomain.ErrGroupNotFound), code: codes.NotFound, message: "group not found"},
	{match: is(rbacdomain.ErrUserNotFound), code: codes.NotFound, message: "user not found"},
	{match: is(rbacdomain.ErrGroupSlugTaken), code: codes.AlreadyExists, reason: telescopev1.ErrorReason_ALREADY_EXISTS, message: "a group with this slug already exists"},
	{match: as[*rbacdomain.CycleError](), code: codes.FailedPrecondition, reason: telescopev1.ErrorReason_ROLE_CYCLE, errText: true},
}

var roleErrors = append(errorTable{
	{match: as[*rbacdomain.ForbiddenError](), code: codes.PermissionDenied, errText: true},
	{match: is(rolesdomain.ErrForbidden), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(rolesdomain.ErrNotFound), code: codes.NotFound, message: "role not found"},
	{match: is(rolesdomain.ErrBuiltin), code: codes.FailedPrecondition, reason: telescopev1.ErrorReason_BUILTIN_ROLE,
		message: "a built-in role cannot be changed or deleted"},
	{match: is(rolesdomain.ErrLimitReached), code: codes.ResourceExhausted,
		message: "this kind already has the most custom roles the server allows"},
}, rbacErrors...)

func (s *roleService) fail(ctx context.Context, err error) error {
	return roleErrors.status(ctx, s.logger, err)
}

func roleFieldPath(key string) string {
	return "role." + key
}

func timeOrNil(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func toProtoRole(r rbacdomain.Role) *telescopev1.Role {
	return &telescopev1.Role{
		Kind: roleKindToProto(r.Kind), Slug: r.Slug, Name: r.Name, Description: r.Description,
		Builtin: r.Builtin, Permissions: r.Permissions, BindingCount: int32(r.BindingCount), Etag: r.Etag,
		CreateTime: timeOrNil(r.CreatedAt), UpdateTime: timeOrNil(r.UpdatedAt), Manager: managerOut(r.ManagedBy),
	}
}

func customToProto(r rolesdomain.Role) *telescopev1.Role {
	return &telescopev1.Role{
		Kind: roleKindToProto(r.Kind), Slug: r.Slug, Name: r.Name, Description: r.Description,
		Permissions: r.Permissions, BindingCount: int32(r.BindingCount), Etag: r.Etag,
		CreateTime: timeOrNil(r.CreatedAt), UpdateTime: timeOrNil(r.UpdatedAt), Manager: managerOut(r.ManagedBy),
	}
}

func (s *roleService) CreateRole(ctx context.Context, req *telescopev1.CreateRoleRequest) (*telescopev1.Role, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := req.GetRole()
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	created, fieldErrs, err := s.roles.Create(ctx, caller, rolesdomain.CreateInput{
		Kind: roleKindNames[in.GetKind()], Slug: in.GetSlug(), Name: in.GetName(), Description: in.GetDescription(), Permissions: in.GetPermissions(),
		ManagedBy: managerSent(in, nil),
	})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, takenViolations(fieldErrs, roleFieldPath, "slug", rolesdomain.SlugTaken)
	}
	return customToProto(created), nil
}

func (s *roleService) UpdateRole(ctx context.Context, req *telescopev1.UpdateRoleRequest) (*telescopev1.Role, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetRole()
	m, err := requestMask(sent, req.GetUpdateMask(), "role")
	if err != nil {
		return nil, err
	}
	in := rolesdomain.UpdateInput{Etag: sent.GetEtag()}
	if m.covers("name") {
		name := sent.GetName()
		in.Name = &name
	}
	if m.covers("description") {
		description := sent.GetDescription()
		in.Description = &description
	}
	if m.covers("permissions") {
		perms := sent.GetPermissions()
		in.Permissions = &perms
	}
	in.ManagedBy = managerSent(sent, m.covers)
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	updated, fieldErrs, err := s.roles.Update(ctx, caller, roleKindNames[sent.GetKind()], sent.GetSlug(), in)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, roleFieldPath)
	}
	return customToProto(updated), nil
}

func (s *roleService) DeleteRole(ctx context.Context, req *telescopev1.DeleteRoleRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	if err := s.roles.Delete(ctx, caller, roleKindNames[req.GetKind()], req.GetSlug(), req.GetEtag()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *roleService) ListPermissions(ctx context.Context, req *telescopev1.ListPermissionsRequest) (*telescopev1.ListPermissionsResponse, error) {
	if _, err := callerFrom(ctx); err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListPermissions",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	page, err := plan.Page.Normalize()
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	var all []*telescopev1.Permission
	for _, k := range rbac.RoleKinds() {
		for _, p := range rbac.Catalog[k] {
			all = append(all, &telescopev1.Permission{Kind: roleKindToProto(k), Name: p.Name, Description: p.Description, Operations: p.Operations})
		}
	}
	matched, err := keepInMemory(rbacdomain.PermissionFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListPermissionsResponse{Permissions: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}

func (s *roleService) ListRoles(ctx context.Context, req *telescopev1.ListRolesRequest) (*telescopev1.ListRolesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListRoles",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	page, err := plan.Page.Normalize()
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	roles, err := s.rbac.ListRoles(ctx, caller)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	all := make([]*telescopev1.Role, 0, len(roles))
	for _, r := range roles {
		all = append(all, toProtoRole(r))
	}
	matched, err := keepInMemory(rbacdomain.RoleFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListRolesResponse{Roles: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}

func pageOf[T any](items []T, page listing.Page) []T {
	if page.Offset >= len(items) {
		return nil
	}
	end := min(page.Offset+page.Limit, len(items))
	return items[page.Offset:end]
}

func (s *roleService) GetRole(ctx context.Context, req *telescopev1.GetRoleRequest) (*telescopev1.Role, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	role, err := s.rbac.GetRole(ctx, caller, roleKindNames[req.GetKind()], req.GetSlug())
	if errors.Is(err, rbacdomain.ErrRoleNotFound) {
		errs := map[string]string{}
		if _, ok := roleKindNames[req.GetKind()]; !ok {
			errs["kind"] = "required"
		}
		if req.GetSlug() == "" {
			errs["slug"] = "required"
		}
		if len(errs) > 0 {
			return nil, invalidArgument(errs)
		}
	}
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoRole(role), nil
}
