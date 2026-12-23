package grpcapi

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
)

type systemSettingsService struct {
	telescopev1.UnimplementedSystemSettingsServiceServer
	settings settingsdomain.Service
	logger   *slog.Logger
}

var systemSettingsErrors = errorTable{
	{match: is(settingsdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
}

var mcpAccessToProto = map[settingsdomain.MCPAccess]telescopev1.McpAccess{
	settingsdomain.MCPAccessOff:        telescopev1.McpAccess_MCP_ACCESS_OFF,
	settingsdomain.MCPAccessPermission: telescopev1.McpAccess_MCP_ACCESS_PERMISSION,
	settingsdomain.MCPAccessEveryone:   telescopev1.McpAccess_MCP_ACCESS_EVERYONE,
}

func mcpAccessFromProto(a telescopev1.McpAccess) settingsdomain.MCPAccess {
	for domain, wire := range mcpAccessToProto {
		if wire == a {
			return domain
		}
	}
	return ""
}

func systemSettingsToProto(s settingsdomain.Settings) *telescopev1.SystemSettings {
	out := &telescopev1.SystemSettings{McpAccess: mcpAccessToProto[s.MCPAccess], Etag: s.Etag, Manager: managerOutOf(s.ManagedBy)}
	if !s.UpdateTime.IsZero() {
		out.UpdateTime = timestamppb.New(s.UpdateTime)
	}
	return out
}

func systemSettingsFieldPath(key string) string {
	if key == "update_mask" {
		return key
	}
	return "system_settings." + key
}

func (s *systemSettingsService) GetSystemSettings(ctx context.Context, _ *telescopev1.GetSystemSettingsRequest) (*telescopev1.SystemSettings, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.settings.Get(ctx, caller)
	if err != nil {
		return nil, systemSettingsErrors.status(ctx, s.logger, err)
	}
	return systemSettingsToProto(out), nil
}

func (s *systemSettingsService) UpdateSystemSettings(ctx context.Context, req *telescopev1.UpdateSystemSettingsRequest) (*telescopev1.SystemSettings, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := settingsdomain.Settings{
		MCPAccess: mcpAccessFromProto(req.GetSystemSettings().GetMcpAccess()),
		Etag:      req.GetSystemSettings().GetEtag(),
		ManagedBy: managerInMask(req.GetSystemSettings(), req.GetUpdateMask().GetPaths()),
	}
	ctx = managed.WithIgnore(ctx, req.GetIgnoreManager())
	ctx = conditional.WithValidateOnly(ctx, req.GetValidateOnly())
	out, fieldErrs, err := s.settings.Update(ctx, caller, in, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, systemSettingsErrors.status(ctx, s.logger, err)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, systemSettingsFieldPath)
	}
	return systemSettingsToProto(out), nil
}
