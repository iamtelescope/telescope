package grpcapi

import (
	"context"
	"log/slog"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/rbac"
)

type accessService struct {
	telescopev1.UnimplementedAccessServiceServer
	rbac            rbacdomain.Service
	sources         sourcesdomain.Service
	connections     connsdomain.Service
	serviceAccounts sadomain.Service
	logger          *slog.Logger
}

var serviceAccountErrors = errorTable{
	{match: is(sadomain.ErrNotFound), code: codes.NotFound, message: "service account not found or you have no permission to read it"},
	{match: is(sadomain.ErrForbidden), code: codes.PermissionDenied, message: "permission denied"},
	{match: as[*sadomain.CycleError](), code: codes.FailedPrecondition, reason: telescopev1.ErrorReason_ROLE_CYCLE, errText: true},
}

type resourceRequest interface {
	GetResource() *telescopev1.Resource
}

type bindingTarget struct {
	key       string
	errors    errorTable
	list      func(ctx context.Context, caller model.Principal, q rolebinding.Query) (listing.Result[rolebinding.Binding], error)
	grant     func(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string) (rolebinding.Binding, map[string]string, error)
	revoke    func(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string) (map[string]string, error)
	grantable func(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error)
}

func bindings[T any](res listing.Result[T], err error, of func(T) rolebinding.Binding) (listing.Result[rolebinding.Binding], error) {
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	out := make([]rolebinding.Binding, 0, len(res.Items))
	for _, item := range res.Items {
		out = append(out, of(item))
	}
	return listing.Result[rolebinding.Binding]{Items: out, Total: res.Total}, nil
}

func sourceBinding(b sourcesdomain.RoleBinding) rolebinding.Binding {
	return rolebinding.Binding{Subject: b.Subject, Role: b.Role, CreatedAt: b.CreatedAt}
}

func connectionBinding(b connsdomain.RoleBinding) rolebinding.Binding {
	return rolebinding.Binding{Subject: b.Subject, Role: b.Role, CreatedAt: b.CreatedAt}
}

func serviceAccountBinding(b sadomain.RoleBinding) rolebinding.Binding {
	return rolebinding.Binding{Subject: b.Subject, Role: b.Role, CreatedAt: b.CreatedAt}
}

func checkResource(r *telescopev1.Resource) map[string]string {
	errs := map[string]string{}
	switch r.GetKind() {
	case telescopev1.ResourceKind_RESOURCE_KIND_UNSPECIFIED:
		errs["resource.kind"] = "required"
	case telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL:
		if r.GetName() != "" {
			errs["resource.name"] = "must be empty for RESOURCE_KIND_GLOBAL"
		}
	case telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT:
		if r.GetName() == "" {
			errs["resource.name"] = "required"
		}
	default:
		errs["resource.kind"] = "unknown value"
	}
	return errs
}

func (s *accessService) target(req resourceRequest) (bindingTarget, error) {
	r := req.GetResource()
	if errs := checkResource(r); len(errs) > 0 {
		return bindingTarget{}, invalidArgument(errs)
	}
	slug := r.GetName()
	switch r.GetKind() {
	case telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL:
		return bindingTarget{
			key:       "global",
			errors:    rbacErrors,
			list:      s.rbac.ListGlobalRoleBindings,
			grantable: s.rbac.GrantableGlobalRoles,
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.rbac.GrantGlobalRole(ctx, caller, sub, role)
				return b, errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (map[string]string, error) {
				return s.rbac.RevokeGlobalRole(ctx, caller, sub, role)
			},
		}, nil
	case telescopev1.ResourceKind_RESOURCE_KIND_SOURCE:
		return bindingTarget{
			key:    "source:" + slug,
			errors: sourceErrors,
			grantable: func(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error) {
				return s.sources.GrantableRoles(ctx, caller, slug)
			},
			list: func(ctx context.Context, caller model.Principal, q rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
				res, err := s.sources.ListRoleBindings(ctx, caller, slug, q)
				return bindings(res, err, sourceBinding)
			},
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.sources.GrantRole(ctx, caller, slug, sourcesdomain.RoleMutationInput{Subject: sub, Role: role})
				return sourceBinding(b), errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (map[string]string, error) {
				_, errs, err := s.sources.RevokeRole(ctx, caller, slug, sourcesdomain.RoleMutationInput{Subject: sub, Role: role})
				return errs, err
			},
		}, nil
	case telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION:
		return bindingTarget{
			key:    "connection:" + slug,
			errors: connectionErrors,
			grantable: func(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error) {
				return s.connections.GrantableRoles(ctx, caller, slug)
			},
			list: func(ctx context.Context, caller model.Principal, q rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
				res, err := s.connections.ListRoleBindings(ctx, caller, slug, q)
				return bindings(res, err, connectionBinding)
			},
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.connections.GrantRole(ctx, caller, slug, connsdomain.RoleMutationInput{Subject: sub, Role: role})
				return connectionBinding(b), errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (map[string]string, error) {
				_, errs, err := s.connections.RevokeRole(ctx, caller, slug, connsdomain.RoleMutationInput{Subject: sub, Role: role})
				return errs, err
			},
		}, nil
	default:
		return bindingTarget{
			key:    "service_account:" + slug,
			errors: serviceAccountErrors,
			grantable: func(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error) {
				return s.serviceAccounts.GrantableRoles(ctx, caller, slug)
			},
			list: func(ctx context.Context, caller model.Principal, q rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
				res, err := s.serviceAccounts.ListRoleBindings(ctx, caller, slug, q)
				return bindings(res, err, serviceAccountBinding)
			},
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.serviceAccounts.GrantRole(ctx, caller, slug, sadomain.RoleMutationInput{Subject: sub, Role: role})
				return serviceAccountBinding(b), errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string) (map[string]string, error) {
				_, errs, err := s.serviceAccounts.RevokeRole(ctx, caller, slug, sadomain.RoleMutationInput{Subject: sub, Role: role})
				return errs, err
			},
		}, nil
	}
}

func resourceOf(r *telescopev1.Resource) *telescopev1.Resource {
	return &telescopev1.Resource{Kind: r.GetKind(), Name: r.GetName()}
}

func (s *accessService) ListRoleBindings(ctx context.Context, req *telescopev1.ListRoleBindingsRequest) (*telescopev1.ListRoleBindingsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetResource() == nil && req.GetSubject() != nil {
		return s.listSubjectRoleBindings(ctx, caller, req)
	}
	t, err := s.target(req)
	if err != nil {
		return nil, err
	}
	q := rolebinding.Query{Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), BySlug: true}
	if req.GetSubject() != nil {
		if errs := checkSubject(req.GetSubject(), "subject"); len(errs) > 0 {
			return nil, invalidArgument(errs)
		}
		sub := subjectFromProto(req.GetSubject())
		q.Subject, q.SubjectName = sub.Kind, sub.Name
	}
	plan, err := planList(listRequest{
		method:  "ListRoleBindings",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{t.key, req.GetFilter(), q.Subject, q.SubjectName},
	})
	if err != nil {
		return nil, err
	}
	q.Page = plan.Page
	res, err := t.list(ctx, caller, q)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	out := &telescopev1.ListRoleBindingsResponse{RoleBindings: make([]*telescopev1.RoleBinding, 0, len(res.Items))}
	for _, b := range res.Items {
		pb := bindingToProto(b)
		pb.Resource = resourceOf(req.GetResource())
		out.RoleBindings = append(out.RoleBindings, pb)
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *accessService) ListGrantableRoles(ctx context.Context, req *telescopev1.ListGrantableRolesRequest) (*telescopev1.ListGrantableRolesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.target(req)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListGrantableRoles",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{t.key, req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	page, err := plan.Page.Normalize()
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	roles, err := t.grantable(ctx, caller)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	all := make([]*telescopev1.GrantableRole, len(roles))
	for i, r := range roles {
		all[i] = &telescopev1.GrantableRole{
			Role:               r.Role.Slug,
			Name:               r.Role.Name,
			MissingPermissions: r.Missing,
			Grantable:          len(r.Missing) == 0,
		}
	}
	matched, err := keepInMemory(rbacdomain.GrantableRoleFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListGrantableRolesResponse{GrantableRoles: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}

type mutationRequest interface {
	resourceRequest
	GetSubject() *telescopev1.Subject
	GetRole() string
}

func mutationFieldPath(req mutationRequest) func(string) string {
	return func(key string) string {
		if key != "subject" {
			return key
		}
		if _, ok := subjectKindNames[req.GetSubject().GetKind()]; !ok {
			return "subject.kind"
		}
		return "subject.name"
	}
}

func subjectOf(req mutationRequest) rolebinding.Subject {
	sub := subjectFromProto(req.GetSubject())
	if sub.Kind == "" && req.GetSubject().GetKind() != telescopev1.SubjectKind_SUBJECT_KIND_UNSPECIFIED {
		sub.Kind = strconv.Itoa(int(req.GetSubject().GetKind()))
	}
	return sub
}

func (s *accessService) GrantRole(ctx context.Context, req *telescopev1.GrantRoleRequest) (*telescopev1.RoleBinding, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.target(req)
	if err != nil {
		return nil, err
	}
	b, fieldErrs, err := t.grant(ctx, caller, subjectOf(req), req.GetRole())
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, mutationFieldPath(req))
	}
	pb := bindingToProto(b)
	pb.Resource = resourceOf(req.GetResource())
	return pb, nil
}

func (s *accessService) RevokeRole(ctx context.Context, req *telescopev1.RevokeRoleRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.target(req)
	if err != nil {
		return nil, err
	}
	fieldErrs, err := t.revoke(ctx, caller, subjectOf(req), req.GetRole())
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, mutationFieldPath(req))
	}
	return &emptypb.Empty{}, nil
}

func (s *accessService) listSubjectRoleBindings(ctx context.Context, caller model.Principal, req *telescopev1.ListRoleBindingsRequest) (*telescopev1.ListRoleBindingsResponse, error) {
	if errs := checkSubject(req.GetSubject(), "subject"); len(errs) > 0 {
		return nil, invalidArgument(errs)
	}
	sub := subjectFromProto(req.GetSubject())
	plan, err := planList(listRequest{
		method:  "ListRoleBindings",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{"subject", req.GetFilter(), sub.Kind, sub.Name},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.rbac.ListSubjectRoleBindings(ctx, caller, sub, rolebinding.Query{Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page})
	if err != nil {
		return nil, rbacErrors.status(ctx, s.logger, err)
	}
	out := &telescopev1.ListRoleBindingsResponse{RoleBindings: make([]*telescopev1.RoleBinding, 0, len(res.Items))}
	for _, b := range res.Items {
		pb := bindingToProto(b)
		pb.Resource = &telescopev1.Resource{Kind: roleKindToProto(b.Resource.Kind), Name: b.Resource.Name}
		out.RoleBindings = append(out.RoleBindings, pb)
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *accessService) ListSubjects(ctx context.Context, req *telescopev1.ListSubjectsRequest) (*telescopev1.ListSubjectsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	kind, ok := subjectKindNames[req.GetKind()]
	if !ok {
		return nil, invalidArgument(map[string]string{"kind": "required"})
	}
	plan, err := planList(listRequest{
		method:  "ListSubjects",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{kind, req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.rbac.ListSubjects(ctx, caller, rbacdomain.SubjectQuery{Kind: kind, ListQuery: rbacdomain.ListQuery{
		Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page,
	}})
	if err != nil {
		return nil, rbacErrors.status(ctx, s.logger, err)
	}
	out := &telescopev1.ListSubjectsResponse{Subjects: make([]*telescopev1.SubjectSummary, 0, len(res.Items))}
	for _, sub := range res.Items {
		out.Subjects = append(out.Subjects, &telescopev1.SubjectSummary{
			Subject:     &telescopev1.Subject{Kind: req.GetKind(), Name: sub.Name},
			DisplayName: sub.DisplayName,
		})
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}
