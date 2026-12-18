package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

var ErrForbidden = errors.New("rbac: forbidden")

var ErrHidden = fmt.Errorf("%w: the object is not visible to the caller", ErrForbidden)

const (
	PermGlobalReadUser           = "global_read_user"
	PermGlobalCreateUser         = "global_create_user"
	PermGlobalEditUser           = "global_edit_user"
	PermGlobalResetUser          = "global_reset_user"
	PermGlobalReadGroup          = "global_read_group"
	PermGlobalCreateGroup        = "global_create_group"
	PermGlobalEditGroup          = "global_edit_group"
	PermGlobalDeleteGroup        = "global_delete_group"
	PermGlobalManageMembersGroup = "global_manage_members_group"
	PermGrantGlobalRole          = "grant_global_role"
	PermGlobalReadRole           = "global_read_role"
	PermGlobalCreateRole         = "global_create_role"
	PermGlobalEditRole           = "global_edit_role"
	PermGlobalDeleteRole         = "global_delete_role"

	PermViewGuardrailUsage = "view_guardrail_usage"

	PermManageSystemGuardrails = "manage_system_guardrails"
	PermManageSystemSettings   = "manage_system_settings"
	PermUseMCP                 = "use_mcp"

	PermViewAuditLog = "view_audit_log"

	PermManageOwnTokens     = "manage_own_tokens"
	PermManageOwnSavedViews = "manage_own_saved_views"
	PermViewOwnHistory      = "view_own_history"

	PermGlobalUseConnection    = "global_use_connection"
	PermGlobalCreateConnection = "global_create_connection"
	PermGlobalReadConnection   = "global_read_connection"
	PermGlobalEditConnection   = "global_edit_connection"
	PermGlobalGrantConnection  = "global_grant_connection"
	PermGlobalDeleteConnection = "global_delete_connection"

	PermGlobalManageGuardrailsConnection = "global_manage_guardrails_connection"
	PermGlobalRetargetConnection         = "global_retarget_connection"

	PermGlobalCreateSource                 = "global_create_source"
	PermGlobalReadSource                   = "global_read_source"
	PermGlobalEditSource                   = "global_edit_source"
	PermGlobalGrantSource                  = "global_grant_source"
	PermGlobalRawQuerySource               = "global_raw_query_source"
	PermGlobalViewRequestDiagnosticsSource = "global_view_request_diagnostics_source"
	PermGlobalUseSource                    = "global_use_source"
	PermGlobalDeleteSource                 = "global_delete_source"

	PermGlobalManageGuardrailsSource = "global_manage_guardrails_source"
	PermGlobalManageSavedViewsSource = "global_manage_saved_views_source"

	PermGlobalCreateServiceAccount       = "global_create_service_account"
	PermGlobalReadServiceAccount         = "global_read_service_account"
	PermGlobalEditServiceAccount         = "global_edit_service_account"
	PermGlobalDeleteServiceAccount       = "global_delete_service_account"
	PermGlobalGrantServiceAccount        = "global_grant_service_account"
	PermGlobalManageTokensServiceAccount = "global_manage_tokens_service_account"
)

type GlobalRBACStore interface {
	RoleReader
	ListGlobalRoleBindingsForSubject(ctx context.Context, userID int64, groupIDs []int64) ([]store.GlobalRoleBinding, error)
	ListUserGroupIDs(ctx context.Context, userID int64) ([]int64, error)
}

func GlobalPermissionsFor(ctx context.Context, s GlobalRBACStore, caller model.Principal) ([]string, error) {
	perms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	if caller.TokenScope != nil {
		perms = intersect(perms, caller.TokenScope.Global)
	}
	return perms, nil
}

func ownerGlobalPermissions(ctx context.Context, s GlobalRBACStore, caller model.Principal) ([]string, error) {
	groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
	if err != nil {
		return nil, err
	}
	bindings, err := s.ListGlobalRoleBindingsForSubject(ctx, caller.ID, groupIDs)
	if err != nil {
		return nil, err
	}
	perms := map[string]struct{}{}
	for _, p := range OwnPermissionsOf(caller.Kind) {
		perms[p] = struct{}{}
	}
	for _, b := range bindings {
		if err := expandRole(ctx, s, RoleKindGlobal, b.Role, perms); err != nil {
			return nil, err
		}
	}
	return sortedSet(perms), nil
}

func OwnerHasGlobalPermission(ctx context.Context, s GlobalRBACStore, caller model.Principal, perm string) (bool, error) {
	perms, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return false, err
	}
	return slices.Contains(perms, perm), nil
}

func RequireGlobalPermission(ctx context.Context, s GlobalRBACStore, caller model.Principal, perm string) error {
	perms, err := GlobalPermissionsFor(ctx, s, caller)
	if err != nil {
		return err
	}
	if slices.Contains(perms, perm) {
		return nil
	}
	return Deny(ctx, caller, perm, false, func(c model.Principal) ([]string, error) {
		return GlobalPermissionsFor(ctx, s, c)
	})
}
