package grpcapi

import (
	"context"
	"log/slog"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
)

type oauthGrantService struct {
	telescopev1.UnimplementedOAuthGrantServiceServer
	grants oauthdomain.Service
	logger *slog.Logger
}

var errOAuthOff = status.Error(codes.FailedPrecondition, "OAuth is off on this server: http.public_base_url is not set")

var oauthGrantErrors = errorTable{
	{match: is(oauthdomain.ErrForbidden), code: codes.PermissionDenied, message: "manage_own_tokens is needed: a read-only sign-in, an MCP connection or a scoped token needs it in its scope"},
	{match: is(oauthdomain.ErrConnectionNotFound), code: codes.NotFound, message: "grant not found"},
}

var grantSetNames = map[telescopev1.OAuthGrantSet]string{
	telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_EXPLORE: oauthdomain.SetExplore,
	telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_MANAGE:  oauthdomain.SetManage,
	telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_FULL:    oauthdomain.SetFull,
}

func grantSetToProto(set string) telescopev1.OAuthGrantSet {
	for k, name := range grantSetNames {
		if name == set {
			return k
		}
	}
	return telescopev1.OAuthGrantSet_OAUTH_GRANT_SET_UNSPECIFIED
}

func clientKindOf(c oauthdomain.Connection) telescopev1.OAuthClientKind {
	switch {
	case c.CLI:
		return telescopev1.OAuthClientKind_OAUTH_CLIENT_KIND_CLI
	case c.Builtin:
		return telescopev1.OAuthClientKind_OAUTH_CLIENT_KIND_LOCAL_MCP
	}
	return telescopev1.OAuthClientKind_OAUTH_CLIENT_KIND_MCP
}

func oauthGrantFieldPath(key string) string {
	return pathOr(map[string]string{
		"name":      "oauth_grant.name",
		"set":       "oauth_grant.set",
		"raw_query": "oauth_grant.raw_query",
		"sources":   "oauth_grant.sources",
		"until":     "oauth_grant.expire_time",
	}, key)
}

func toProtoOAuthGrant(c oauthdomain.Connection) *telescopev1.OAuthGrant {
	g := oauthdomain.GrantOf(c)
	out := &telescopev1.OAuthGrant{
		Uid:        c.UID,
		Etag:       c.Etag,
		Slug:       c.Slug,
		Name:       c.Name,
		ClientId:   c.ClientID,
		ClientKind: clientKindOf(c),
		Set:        grantSetToProto(c.Set),
		RawQuery:   g.RawQuery,
		Sources:    g.Sources,
		CreateTime: timestamppb.New(c.CreatedAt),
	}
	slices.Sort(out.Sources)
	if c.ExpiresAt != nil {
		out.ExpireTime = timestamppb.New(*c.ExpiresAt)
	}
	if c.LastUsedAt != nil {
		out.LastUseTime = timestamppb.New(*c.LastUsedAt)
	}
	if c.RefreshExpiresAt != nil {
		out.RefreshExpireTime = timestamppb.New(*c.RefreshExpiresAt)
	}
	return out
}

func (s *oauthGrantService) fail(ctx context.Context, err error) error {
	return oauthGrantErrors.status(ctx, s.logger, err)
}

func (s *oauthGrantService) ListOAuthGrants(ctx context.Context, req *telescopev1.ListOAuthGrantsRequest) (*telescopev1.ListOAuthGrantsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if s.grants == nil {
		return nil, errOAuthOff
	}
	plan, err := planList(listRequest{
		method:  "ListOAuthGrants",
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
	rows, err := s.grants.AllConnections(ctx, caller)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	all := make([]*telescopev1.OAuthGrant, 0, len(rows))
	for _, c := range rows {
		all = append(all, toProtoOAuthGrant(c))
	}
	matched, err := keepInMemory(oauthdomain.GrantFilter, req.GetFilter(), req.GetOrderBy(), all)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.ListOAuthGrantsResponse{OauthGrants: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, nil
}

func (s *oauthGrantService) GetOAuthGrant(ctx context.Context, req *telescopev1.GetOAuthGrantRequest) (*telescopev1.OAuthGrant, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if s.grants == nil {
		return nil, errOAuthOff
	}
	form, err := s.grants.Connection(ctx, caller, req.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoOAuthGrant(form.Connection), nil
}

func (s *oauthGrantService) UpdateOAuthGrant(ctx context.Context, req *telescopev1.UpdateOAuthGrantRequest) (*telescopev1.OAuthGrant, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if s.grants == nil {
		return nil, errOAuthOff
	}
	sent := req.GetOauthGrant()
	m, err := requestMask(sent, req.GetUpdateMask(), "oauth_grant")
	if err != nil {
		return nil, err
	}
	change := func(grant oauthdomain.Grant) oauthdomain.Grant {
		if m.covers("name") {
			grant.Name = sent.GetName()
		}
		if m.covers("set") {
			set, ok := grantSetNames[sent.GetSet()]
			if !ok {
				set = sent.GetSet().String()
			}
			grant.Set = set
			if set != oauthdomain.SetManage {
				grant.RawQuery = false
			}
			if set != oauthdomain.SetExplore {
				grant.Sources = nil
			}
		}
		if m.covers("raw_query") {
			grant.RawQuery = sent.GetRawQuery()
		}
		if m.covers("sources") {
			grant.Sources = sent.GetSources()
		}
		if m.covers("expire_time") {
			grant.Until = nil
			if sent.GetExpireTime() != nil {
				at := sent.GetExpireTime().AsTime()
				grant.Until = &at
			}
		}
		return grant
	}
	fieldErrs, err := s.grants.UpdateConnectionIf(ctx, caller, sent.GetSlug(), sent.GetEtag(), change)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, oauthGrantFieldPath)
	}
	form, err := s.grants.Connection(ctx, caller, sent.GetSlug())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return toProtoOAuthGrant(form.Connection), nil
}

func (s *oauthGrantService) DeleteOAuthGrant(ctx context.Context, req *telescopev1.DeleteOAuthGrantRequest) (*emptypb.Empty, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if s.grants == nil {
		return nil, errOAuthOff
	}
	if err := s.grants.RevokeConnectionIf(ctx, caller, req.GetSlug(), req.GetEtag()); err != nil {
		return nil, s.fail(ctx, err)
	}
	return &emptypb.Empty{}, nil
}
