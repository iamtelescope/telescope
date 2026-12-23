package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/rbac"
)

type tokenService struct {
	telescopev1.UnimplementedTokenServiceServer
	tokens tokensdomain.Service
	logger *slog.Logger
}

var tokenErrors = errorTable{
	{match: is(tokensdomain.ErrForbidden), code: codes.PermissionDenied, message: "manage_own_tokens is needed: a service account manages its tokens through ServiceAccountService, a scoped token needs it in its scope"},
	{match: is(tokensdomain.ErrSlugTaken), code: codes.AlreadyExists, reason: telescopev1.ErrorReason_ALREADY_EXISTS, message: "the owner already has a token with this slug"},
	{match: is(tokensdomain.ErrNotFound), code: codes.NotFound, message: "token not found"},
}

var tokenModeNames = map[telescopev1.TokenMode]string{
	telescopev1.TokenMode_TOKEN_MODE_FULL:   tokensdomain.ModeFull,
	telescopev1.TokenMode_TOKEN_MODE_SCOPED: tokensdomain.ModeScoped,
}

func tokenModeToProto(mode string) telescopev1.TokenMode {
	for k, name := range tokenModeNames {
		if name == mode {
			return k
		}
	}
	return telescopev1.TokenMode_TOKEN_MODE_UNSPECIFIED
}

func tokenFieldPath(key string) string {
	return pathOr(map[string]string{
		"name":       "token.name",
		"slug":       "token.slug",
		"mode":       "token.mode",
		"expires_at": "token.expire_time",
		"scopes":     "token.scopes",
	}, key)
}

func toProtoToken(t tokensdomain.Token) *telescopev1.Token {
	out := &telescopev1.Token{
		Slug:       t.Slug,
		Uid:        t.UID,
		Name:       t.Name,
		Mode:       tokenModeToProto(t.Mode),
		Prefix:     t.Prefix,
		Secret:     t.Secret,
		CreateTime: timestamppb.New(t.CreatedAt),
	}
	if t.ExpiresAt != nil {
		out.ExpireTime = timestamppb.New(*t.ExpiresAt)
	}
	if t.LastUsedAt != nil {
		out.LastUseTime = timestamppb.New(*t.LastUsedAt)
	}
	for _, sc := range t.Scopes {
		pb := &telescopev1.TokenScope{Kind: roleKindToProto(sc.Kind), Permissions: sc.Permissions}
		if sc.Object != nil {
			pb.Name = sc.Object.Slug
		}
		out.Scopes = append(out.Scopes, pb)
	}
	return out
}

func tokenInput(t *telescopev1.Token) tokensdomain.CreateInput {
	mode, ok := tokenModeNames[t.GetMode()]
	if !ok {
		mode = t.GetMode().String()
	}
	in := tokensdomain.CreateInput{Slug: t.GetSlug(), Name: t.GetName(), Mode: mode}
	if t.GetExpireTime() != nil {
		at := t.GetExpireTime().AsTime()
		in.ExpiresAt = &at
	}
	for _, sc := range t.GetScopes() {
		kind, ok := roleKindNames[sc.GetKind()]
		if !ok {
			kind = sc.GetKind().String()
		}
		in.Scopes = append(in.Scopes, tokensdomain.ScopeInput{Kind: kind, Object: sc.GetName(), Permissions: sc.GetPermissions()})
	}
	return in
}

func tokenList(method string, req interface {
	GetPageSize() int32
	GetPageToken() string
	GetOrderBy() string
	GetFilter() string
}, scope ...string) (listPlan, tokensdomain.ListQuery, error) {
	plan, err := planList(listRequest{
		method:  method,
		size:    req.GetPageSize(),
		token:   req.GetPageToken(),
		orderBy: req.GetOrderBy(),
		params:  append(scope, req.GetFilter()),
	})
	if err != nil {
		return listPlan{}, tokensdomain.ListQuery{}, err
	}
	return plan, tokensdomain.ListQuery{Filter: req.GetFilter(), OrderBy: req.GetOrderBy(), Page: plan.Page}, nil
}

func (s *tokenService) fail(ctx context.Context, err error) error {
	return tokenErrors.status(ctx, s.logger, err)
}

func (s *tokenService) ListTokens(ctx context.Context, req *telescopev1.ListTokensRequest) (*telescopev1.ListTokensResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, q, err := tokenList("ListTokens", req)
	if err != nil {
		return nil, err
	}
	res, err := s.tokens.ListForUser(ctx, caller, q)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	out := &telescopev1.ListTokensResponse{Tokens: make([]*telescopev1.Token, 0, len(res.Items))}
	for _, t := range res.Items {
		out.Tokens = append(out.Tokens, toProtoToken(t))
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Items), res.Total)
	return out, nil
}

func (s *tokenService) CreateToken(ctx context.Context, req *telescopev1.CreateTokenRequest) (*telescopev1.Token, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, fieldErrs, err := s.tokens.Create(ctx, caller, tokenInput(req.GetToken()))
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, tokenFieldPath)
	}
	return toProtoToken(t), nil
}

func (s *tokenService) DeleteToken(ctx context.Context, req *telescopev1.DeleteTokenRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.tokens.DeleteOneForUser(ctx, caller, req.GetSlug(), req.GetUid()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *tokenService) ListTokenPermissions(ctx context.Context, req *telescopev1.ListTokenPermissionsRequest) (*telescopev1.ListTokenPermissionsResponse, error) {
	if _, err := callerFrom(ctx); err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method:  "ListTokenPermissions",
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
	catalog := rbac.TokenScopeCatalog()
	var all []*telescopev1.TokenPermission
	for _, k := range rbac.TokenScopeKinds {
		for _, p := range catalog[k] {
			all = append(all, &telescopev1.TokenPermission{Kind: roleKindToProto(k), Name: p.Name, Description: p.Description})
		}
	}
	matched, err := keepInMemory(rbacdomain.TokenPermissionFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListTokenPermissionsResponse{TokenPermissions: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}
