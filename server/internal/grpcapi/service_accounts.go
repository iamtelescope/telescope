package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
)

type serviceAccountService struct {
	telescopev1.UnimplementedServiceAccountServiceServer
	accounts sadomain.Service
	logger   *slog.Logger
}

var serviceAccountServiceErrors = append(append(errorTable{
	{match: is(sadomain.ErrSlugTaken), code: codes.AlreadyExists, message: "a user or service account with this slug already exists"},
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
	a, fieldErrs, err := s.accounts.Create(ctx, caller, sadomain.CreateInput{Slug: in.GetSlug(), Description: in.GetDescription()})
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
	var in sadomain.UpdateInput
	if m.covers("description") {
		description := sent.GetDescription()
		in.Description = &description
	}
	if m.covers("active") {
		active := sent.GetActive()
		in.IsActive = &active
	}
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
	if err := s.accounts.Delete(ctx, caller, req.GetSlug()); err != nil {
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
	if err := s.accounts.DeleteToken(ctx, caller, req.GetServiceAccount(), req.GetSlug()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}
