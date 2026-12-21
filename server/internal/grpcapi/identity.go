package grpcapi

import (
	"context"
	"log/slog"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/version"
)

type identityService struct {
	telescopev1.UnimplementedIdentityServiceServer
	users  usersdomain.Service
	logger *slog.Logger
}

func callerFrom(ctx context.Context) (model.Principal, error) {
	info, ok := common.UserInfoFromContext(ctx)
	if !ok || info == nil {
		return model.Principal{}, errUnauthenticated
	}
	return model.PrincipalFrom(info), nil
}

func (s *identityService) WhoAmi(ctx context.Context, _ *telescopev1.WhoAmiRequest) (*telescopev1.WhoAmiResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.users.WhoAmI(ctx, caller)
	if err != nil {
		return nil, toStatus(ctx, s.logger, err)
	}
	kind := telescopev1.SubjectKind_SUBJECT_KIND_USER
	if id.ServiceAccount {
		kind = telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT
	}
	out := &telescopev1.WhoAmiResponse{Kind: kind, Name: id.Username, Permissions: id.Permissions, OauthGrant: id.Grant}
	if id.GrantSet != "" {
		out.OauthGrantSet = grantSetToProto(id.GrantSet)
	}
	return out, nil
}

func (s *identityService) GetVersion(ctx context.Context, _ *telescopev1.GetVersionRequest) (*telescopev1.GetVersionResponse, error) {
	if _, err := callerFrom(ctx); err != nil {
		return nil, err
	}
	return &telescopev1.GetVersionResponse{Version: version.Version, Commit: version.Commit}, nil
}
