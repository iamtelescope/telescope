package grpcapi

import (
	"context"
	"log/slog"
	"maps"
	"strconv"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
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
	grant     func(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, map[string]string, error)
	revoke    func(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, opts rolebinding.Options) (map[string]string, error)
	grantable func(ctx context.Context, caller model.Principal) ([]rbac.GrantableRole, error)
	set       func(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, map[string]string, error)
	revision  func(ctx context.Context, caller model.Principal) (string, error)
	manager   func(ctx context.Context, caller model.Principal, uid, manager string) (rolebinding.Binding, error)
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
	return rolebinding.Binding{Subject: b.Subject, Role: b.Role, CreatedAt: b.CreatedAt, UID: b.UID, ManagedBy: b.ManagedBy}
}

func connectionBinding(b connsdomain.RoleBinding) rolebinding.Binding {
	return rolebinding.Binding{Subject: b.Subject, Role: b.Role, CreatedAt: b.CreatedAt, UID: b.UID, ManagedBy: b.ManagedBy}
}

func serviceAccountBinding(b sadomain.RoleBinding) rolebinding.Binding {
	return rolebinding.Binding{Subject: b.Subject, Role: b.Role, CreatedAt: b.CreatedAt, UID: b.UID, ManagedBy: b.ManagedBy}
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
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.rbac.GrantGlobalRole(ctx, caller, sub, role, opts)
				return b, errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (map[string]string, error) {
				return s.rbac.RevokeGlobalRole(ctx, caller, sub, role, opts)
			},
			set: func(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, map[string]string, error) {
				return s.rbac.SetGlobalRoleBindings(ctx, caller, in)
			},
			revision: s.rbac.GlobalRoleBindingRevision,
			manager:  s.rbac.SetGlobalRoleBindingManager,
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
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.sources.GrantRole(ctx, caller, slug, sourcesdomain.RoleMutationInput{Subject: sub, Role: role, Options: opts})
				return sourceBinding(b), errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (map[string]string, error) {
				_, errs, err := s.sources.RevokeRole(ctx, caller, slug, sourcesdomain.RoleMutationInput{Subject: sub, Role: role, Options: opts})
				return errs, err
			},
			set: func(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, map[string]string, error) {
				return s.sources.SetRoleBindings(ctx, caller, slug, in)
			},
			revision: func(ctx context.Context, caller model.Principal) (string, error) {
				return s.sources.RoleBindingRevision(ctx, caller, slug)
			},
			manager: func(ctx context.Context, caller model.Principal, uid, manager string) (rolebinding.Binding, error) {
				return s.sources.SetRoleBindingManager(ctx, caller, slug, uid, manager)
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
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.connections.GrantRole(ctx, caller, slug, connsdomain.RoleMutationInput{Subject: sub, Role: role, Options: opts})
				return connectionBinding(b), errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (map[string]string, error) {
				_, errs, err := s.connections.RevokeRole(ctx, caller, slug, connsdomain.RoleMutationInput{Subject: sub, Role: role, Options: opts})
				return errs, err
			},
			set: func(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, map[string]string, error) {
				return s.connections.SetRoleBindings(ctx, caller, slug, in)
			},
			revision: func(ctx context.Context, caller model.Principal) (string, error) {
				return s.connections.RoleBindingRevision(ctx, caller, slug)
			},
			manager: func(ctx context.Context, caller model.Principal, uid, manager string) (rolebinding.Binding, error) {
				return s.connections.SetRoleBindingManager(ctx, caller, slug, uid, manager)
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
			grant: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, map[string]string, error) {
				b, _, errs, err := s.serviceAccounts.GrantRole(ctx, caller, slug, sadomain.RoleMutationInput{Subject: sub, Role: role, Options: opts})
				return serviceAccountBinding(b), errs, err
			},
			revoke: func(ctx context.Context, caller model.Principal, sub rolebinding.Subject, role string, opts rolebinding.Options) (map[string]string, error) {
				_, errs, err := s.serviceAccounts.RevokeRole(ctx, caller, slug, sadomain.RoleMutationInput{Subject: sub, Role: role, Options: opts})
				return errs, err
			},
			set: func(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, map[string]string, error) {
				return s.serviceAccounts.SetRoleBindings(ctx, caller, slug, in)
			},
			revision: func(ctx context.Context, caller model.Principal) (string, error) {
				return s.serviceAccounts.RoleBindingRevision(ctx, caller, slug)
			},
			manager: func(ctx context.Context, caller model.Principal, uid, manager string) (rolebinding.Binding, error) {
				return s.serviceAccounts.SetRoleBindingManager(ctx, caller, slug, uid, manager)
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
	revision, err := t.revision(ctx, caller)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	res, err := t.list(ctx, caller, q)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	out := &telescopev1.ListRoleBindingsResponse{RoleBindings: make([]*telescopev1.RoleBinding, 0, len(res.Items)), Revision: revision}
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
	manager := req.GetManager()
	if err := managed.Clean(&manager); err != nil {
		return nil, invalidArgument(map[string]string{managed.Field: err.Error()})
	}
	b, fieldErrs, err := t.grant(ctx, caller, subjectOf(req), req.GetRole(), rolebinding.Options{RequireNew: req.GetRequireNew(), ManagedBy: manager})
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

func (s *accessService) SetRoleBindingManager(ctx context.Context, req *telescopev1.SetRoleBindingManagerRequest) (*telescopev1.RoleBinding, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.target(req)
	if err != nil {
		return nil, err
	}
	wrong := map[string]string{}
	uid, err := uuid.Parse(req.GetUid())
	if err != nil {
		wrong["uid"] = "must be the uid of a role binding"
	}
	manager := req.GetManager()
	if err := managed.Clean(&manager); err != nil {
		wrong[managed.Field] = err.Error()
	}
	if len(wrong) > 0 {
		if _, err := t.revision(ctx, caller); err != nil {
			return nil, t.errors.status(ctx, s.logger, err)
		}
		return nil, invalidArgument(wrong)
	}
	b, err := t.manager(managed.WithIgnore(ctx, req.GetIgnoreManager()), caller, uid.String(), manager)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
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
	uid := ""
	if req.GetUid() != "" {
		parsed, err := uuid.Parse(req.GetUid())
		if err != nil {
			return nil, invalidArgument(map[string]string{"uid": "must be the uid of a role binding"})
		}
		uid = parsed.String()
	}
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	fieldErrs, err := t.revoke(ctx, caller, subjectOf(req), req.GetRole(), rolebinding.Options{UID: uid})
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, mutationFieldPath(req))
	}
	return &emptypb.Empty{}, nil
}

func (s *accessService) SetRoleBindings(ctx context.Context, req *telescopev1.SetRoleBindingsRequest) (*telescopev1.SetRoleBindingsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.target(req)
	if err != nil {
		return nil, err
	}
	in := rolebinding.SetInput{Revision: req.GetRevision(), Entries: make([]rolebinding.Entry, 0, len(req.GetRoleBindings()))}
	errs := map[string]string{}
	for i, e := range req.GetRoleBindings() {
		if bad := checkSubject(e.GetSubject(), rolebinding.EntryField(i, "subject")); len(bad) > 0 {
			maps.Copy(errs, bad)
			continue
		}
		in.Entries = append(in.Entries, rolebinding.Entry{Subject: subjectFromProto(e.GetSubject()), Role: e.GetRole()})
	}
	if len(errs) > 0 {
		return nil, invalidArgument(errs)
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	res, fieldErrs, err := t.set(ctx, caller, in)
	if err != nil {
		return nil, t.errors.status(ctx, s.logger, err)
	}
	if len(fieldErrs) > 0 {
		return nil, invalidArgument(fieldErrs)
	}
	resource := resourceOf(req.GetResource())
	out := &telescopev1.SetRoleBindingsResponse{Revision: res.Revision}
	for _, list := range []struct {
		from []rolebinding.Binding
		to   *[]*telescopev1.RoleBinding
	}{{res.Bindings, &out.RoleBindings}, {res.Granted, &out.Granted}, {res.Revoked, &out.Revoked}} {
		*list.to = make([]*telescopev1.RoleBinding, 0, len(list.from))
		for _, b := range list.from {
			pb := bindingToProto(b)
			pb.Resource = resource
			*list.to = append(*list.to, pb)
		}
	}
	return out, nil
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
