package grpcapi

import (
	"context"
	"log/slog"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
)

type serviceAccountService struct {
	telescopev1.UnimplementedServiceAccountServiceServer
	accounts sadomain.Service
	logger   *slog.Logger
}

var serviceAccountServiceErrors = append(append(errorTable{
	{match: is(sadomain.ErrNoOwner), code: codes.NotFound, message: "user or group not found"},
	{match: is(sadomain.ErrSlugTaken), code: codes.AlreadyExists, reason: telescopev1.ErrorReason_ALREADY_EXISTS, message: "a user or service account with this slug already exists"},
	{match: is(sadomain.ErrDisabled), code: codes.FailedPrecondition, reason: telescopev1.ErrorReason_ACCOUNT_DISABLED, message: "the service account is inactive: activate it before issuing tokens"},
}, serviceAccountErrors...), tokenErrors...)

func serviceAccountFieldPath(key string) string {
	return pathOr(map[string]string{
		"slug":        "service_account.slug",
		"description": "service_account.description",
	}, key)
}

func (s *serviceAccountService) fail(ctx context.Context, err error) error {
	return serviceAccountServiceErrors.status(ctx, s.logger, err)
}

func toProtoServiceAccount(a sadomain.ServiceAccount) *telescopev1.ServiceAccount {
	active := a.IsActive
	out := &telescopev1.ServiceAccount{
		Slug:        a.Slug,
		Uid:         a.UID,
		Description: a.Description,
		Active:      &active,
		Creator:     a.CreatedBy,
		TokenCount:  int32(a.TokenCount),
		CreateTime:  timestamppb.New(a.CreatedAt),
		Permissions: sortedPermissions(a.Permissions),
		Etag:        a.Etag,
		Manager:     managerOut(a.ManagedBy),
	}
	if a.TokenLastUsedAt != nil {
		out.LastUseTime = timestamppb.New(*a.TokenLastUsedAt)
	}
	return out
}

func (s *serviceAccountService) ListServiceAccounts(ctx context.Context, req *telescopev1.ListServiceAccountsRequest) (*telescopev1.ListServiceAccountsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListServiceAccounts",
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  []string{req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, err := s.accounts.ListPage(ctx, caller, sadomain.ListQuery{Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListServiceAccountsResponse{ServiceAccounts: make([]*telescopev1.ServiceAccount, 0, len(res.Items))}
	for _, a := range res.Items {
		out.ServiceAccounts = append(out.ServiceAccounts, toProtoServiceAccount(a))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *serviceAccountService) GetServiceAccount(ctx context.Context, req *telescopev1.GetServiceAccountRequest) (*telescopev1.ServiceAccount, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.accounts.Get(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoServiceAccount(a), nil
}

func (s *serviceAccountService) CreateServiceAccount(ctx context.Context, req *telescopev1.CreateServiceAccountRequest) (*telescopev1.ServiceAccount, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := req.GetServiceAccount()
	if in == nil {
		return nil, invalidArgumentWith(map[string]string{"service_account": "is required"})
	}
	if in.Active != nil && !in.GetActive() {
		return nil, invalidArgumentWith(map[string]string{"service_account.active": "a service account is created active; make it inactive with UpdateServiceAccount"})
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	a, fieldErrs, err := s.accounts.Create(ctx, caller, sadomain.CreateInput{Slug: in.GetSlug(), Description: in.GetDescription(), ManagedBy: managerSent(in, nil)})
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, serviceAccountFieldPath)
	}
	return toProtoServiceAccount(a), nil
}

func (s *serviceAccountService) UpdateServiceAccount(ctx context.Context, req *telescopev1.UpdateServiceAccountRequest) (*telescopev1.ServiceAccount, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	sent := req.GetServiceAccount()
	m, err := requestMask(sent, req.GetUpdateMask(), "service_account")
	if err != nil {
		return nil, err
	}
	in := sadomain.UpdateInput{Etag: sent.GetEtag(), ManagedBy: managerSent(sent, m.covers)}
	if m.covers("description") {
		description := sent.GetDescription()
		in.Description = &description
	}
	if m.covers("active") {
		active := sent.Active == nil || sent.GetActive()
		in.IsActive = &active
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	a, fieldErrs, err := s.accounts.Update(ctx, caller, sent.GetSlug(), in)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, serviceAccountFieldPath)
	}
	return toProtoServiceAccount(a), nil
}

func (s *serviceAccountService) DeleteServiceAccount(ctx context.Context, req *telescopev1.DeleteServiceAccountRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	if err := s.accounts.Delete(ctx, caller, req.GetSlug(), req.GetEtag()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *serviceAccountService) ListServiceAccountTokens(ctx context.Context, req *telescopev1.ListServiceAccountTokensRequest) (*telescopev1.ListServiceAccountTokensResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, q, err := tokenList("ListServiceAccountTokens", req, req.GetServiceAccount())
	if err != nil {
		return nil, err
	}
	res, err := s.accounts.ListTokens(ctx, caller, req.GetServiceAccount(), q)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListServiceAccountTokensResponse{Tokens: make([]*telescopev1.Token, 0, len(res.Items))}
	for _, t := range res.Items {
		out.Tokens = append(out.Tokens, toProtoToken(t))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *serviceAccountService) CreateServiceAccountToken(ctx context.Context, req *telescopev1.CreateServiceAccountTokenRequest) (*telescopev1.Token, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, fieldErrs, err := s.accounts.CreateToken(ctx, caller, req.GetServiceAccount(), tokenInput(req.GetToken()))
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, tokenFieldPath)
	}
	return toProtoToken(t), nil
}

func (s *serviceAccountService) DeleteServiceAccountToken(ctx context.Context, req *telescopev1.DeleteServiceAccountTokenRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.accounts.DeleteToken(ctx, caller, req.GetServiceAccount(), req.GetSlug(), req.GetUid()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *serviceAccountService) GetOrphanedServiceAccounts(ctx context.Context, req *telescopev1.GetOrphanedServiceAccountsRequest) (*telescopev1.OrphanedServiceAccounts, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var out sadomain.Orphans
	switch change := req.GetChange().(type) {
	case *telescopev1.GetOrphanedServiceAccountsRequest_DisabledUser:
		if change.DisabledUser == "" {
			return nil, invalidArgument(map[string]string{"disabled_user": "required"})
		}
		out, err = s.accounts.OrphanedBy(ctx, caller, sadomain.OrphanQuery{Username: change.DisabledUser})
	case *telescopev1.GetOrphanedServiceAccountsRequest_DeletedGroup:
		if change.DeletedGroup == "" {
			return nil, invalidArgument(map[string]string{"deleted_group": "required"})
		}
		out, err = s.accounts.OrphanedBy(ctx, caller, sadomain.OrphanQuery{GroupSlug: change.DeletedGroup})
	case *telescopev1.GetOrphanedServiceAccountsRequest_DisabledServiceAccount:
		if change.DisabledServiceAccount == "" {
			return nil, invalidArgument(map[string]string{"disabled_service_account": "required"})
		}
		out, err = s.accounts.OrphanedByChange(ctx, caller, change.DisabledServiceAccount, sadomain.AccountChange{Disable: true})
	case *telescopev1.GetOrphanedServiceAccountsRequest_RevokedOwners:
		r := change.RevokedOwners
		errs := map[string]string{}
		if r.GetServiceAccount() == "" {
			errs["revoked_owners.service_account"] = "required"
		}
		if len(r.GetOwners()) == 0 {
			errs["revoked_owners.owners"] = "required"
		}
		owners := make([]sadomain.Subject, 0, len(r.GetOwners()))
		for i, o := range r.GetOwners() {
			for k, v := range checkSubject(o, "revoked_owners.owners["+strconv.Itoa(i)+"]") {
				errs[k] = v
			}
			owners = append(owners, subjectFromProto(o))
		}
		if len(errs) > 0 {
			return nil, invalidArgument(errs)
		}
		out, err = s.accounts.OrphanedByChange(ctx, caller, r.GetServiceAccount(), sadomain.AccountChange{Owners: owners})
	default:
		return nil, invalidArgument(map[string]string{"change": "required"})
	}
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return &telescopev1.OrphanedServiceAccounts{ServiceAccounts: out.Names, HiddenCount: int32(out.Hidden)}, nil
}
