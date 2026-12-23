package rbac

import (
	"slices"
	"strings"
	"time"
)

const (
	RoleKindGlobal         = "global"
	RoleKindSource         = "source"
	RoleKindConnection     = "connection"
	RoleKindServiceAccount = "service_account"
)

const (
	PermSourceUse                    = "use"
	PermSourceRead                   = "read"
	PermSourceEdit                   = "edit"
	PermSourceGrant                  = "grant"
	PermSourceDelete                 = "delete"
	PermSourceRawQuery               = "raw_query"
	PermSourceViewRequestDiagnostics = "view_request_diagnostics"

	PermSourceManageGuardrails = "manage_guardrails"
	PermSourceManageSavedViews = "manage_saved_views"
	PermViewHistory            = "view_history"
)

const (
	PermConnectionUse    = "use"
	PermConnectionRead   = "read"
	PermConnectionEdit   = "edit"
	PermConnectionGrant  = "grant"
	PermConnectionDelete = "delete"

	PermConnectionManageGuardrails = "manage_guardrails"
	PermConnectionRetarget         = "retarget"
)

const (
	PermServiceAccountRead         = "read"
	PermServiceAccountEdit         = "edit"
	PermServiceAccountDelete       = "delete"
	PermServiceAccountGrant        = "grant"
	PermServiceAccountManageTokens = "manage_tokens"
)

const RoleSlugPrefix = "tlsc-"

const (
	RoleGlobalAdmin                 = "tlsc-admin"
	RoleGlobalConnectionManager     = "tlsc-connection-manager"
	RoleGlobalSourceManager         = "tlsc-source-manager"
	RoleGlobalServiceAccountManager = "tlsc-service-account-manager"
	RoleGlobalAuditor               = "tlsc-auditor"

	RoleSourceOwner        = "tlsc-owner"
	RoleSourceEditor       = "tlsc-editor"
	RoleSourceViewer       = "tlsc-viewer"
	RoleSourceUser         = "tlsc-user"
	RoleSourceRawQueryUser = "tlsc-raw-query-user"
	RoleSourceAuditor      = "tlsc-auditor"

	RoleConnectionOwner   = "tlsc-owner"
	RoleConnectionEditor  = "tlsc-editor"
	RoleConnectionViewer  = "tlsc-viewer"
	RoleConnectionUser    = "tlsc-user"
	RoleConnectionAuditor = "tlsc-auditor"

	RoleServiceAccountOwner   = "tlsc-owner"
	RoleServiceAccountEditor  = "tlsc-editor"
	RoleServiceAccountViewer  = "tlsc-viewer"
	RoleServiceAccountAuditor = "tlsc-auditor"

	AdminGroupSlug = "admins"
)

type Role struct {
	Slug        string
	Name        string
	Description string
	Permissions []string
	Unknown     []string
	ManagedBy   string
	Etag        string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var Roles = map[string]map[string]Role{
	RoleKindGlobal: {
		RoleGlobalAdmin: {Slug: RoleGlobalAdmin, Name: "Admin", Description: "Every global permission: full control of the installation", Permissions: []string{
			PermGlobalReadUser,
			PermGlobalCreateUser,
			PermGlobalEditUser,
			PermGlobalResetUser,
			PermGlobalReadGroup,
			PermGlobalCreateGroup,
			PermGlobalEditGroup,
			PermGlobalDeleteGroup,
			PermGlobalManageMembersGroup,
			PermGrantGlobalRole,
			PermGlobalReadRole,
			PermGlobalCreateRole,
			PermGlobalEditRole,
			PermGlobalDeleteRole,
			PermViewGuardrailUsage,
			PermManageSystemGuardrails,
			PermManageSystemSettings,
			PermUseMCP,
			PermViewAuditLog,
			PermGlobalCreateSource,
			PermGlobalReadSource,
			PermGlobalEditSource,
			PermGlobalGrantSource,
			PermGlobalRawQuerySource,
			PermGlobalViewRequestDiagnosticsSource,
			PermGlobalUseSource,
			PermGlobalDeleteSource,
			PermGlobalManageGuardrailsSource,
			PermGlobalManageSavedViewsSource,
			PermGlobalCreateConnection,
			PermGlobalReadConnection,
			PermGlobalEditConnection,
			PermGlobalGrantConnection,
			PermGlobalUseConnection,
			PermGlobalDeleteConnection,
			PermGlobalManageGuardrailsConnection,
			PermGlobalRetargetConnection,
			PermGlobalCreateServiceAccount,
			PermGlobalReadServiceAccount,
			PermGlobalEditServiceAccount,
			PermGlobalDeleteServiceAccount,
			PermGlobalGrantServiceAccount,
			PermGlobalManageTokensServiceAccount,
		}},
		RoleGlobalConnectionManager: {Slug: RoleGlobalConnectionManager, Name: "Connection manager", Description: "Creates connections", Permissions: []string{
			PermGlobalCreateConnection,
		}},
		RoleGlobalSourceManager: {Slug: RoleGlobalSourceManager, Name: "Source manager", Description: "Creates sources", Permissions: []string{
			PermGlobalCreateSource,
		}},
		RoleGlobalServiceAccountManager: {Slug: RoleGlobalServiceAccountManager, Name: "Service account manager", Description: "Creates service accounts", Permissions: []string{
			PermGlobalCreateServiceAccount,
		}},
		RoleGlobalAuditor: {Slug: RoleGlobalAuditor, Name: "Auditor", Description: "Reads the whole audit log", Permissions: []string{
			PermViewAuditLog,
		}},
	},
	RoleKindSource: {
		RoleSourceOwner: {Slug: RoleSourceOwner, Name: "Owner", Description: "Everything on the source, including granting roles on it", Permissions: []string{
			PermSourceRead,
			PermSourceEdit,
			PermSourceDelete,
			PermSourceUse,
			PermSourceGrant,
			PermSourceRawQuery,
			PermSourceViewRequestDiagnostics,
			PermSourceManageGuardrails,
			PermSourceManageSavedViews,
			PermViewHistory,
		}},
		RoleSourceEditor: {Slug: RoleSourceEditor, Name: "Editor", Description: "Changes and deletes the source, its guardrails and its shared saved views; does not query it", Permissions: []string{
			PermSourceRead,
			PermSourceEdit,
			PermSourceDelete,
			PermSourceManageGuardrails,
			PermSourceManageSavedViews,
		}},
		RoleSourceViewer: {Slug: RoleSourceViewer, Name: "Viewer", Description: "Sees the source and its settings", Permissions: []string{
			PermSourceRead,
		}},
		RoleSourceUser: {Slug: RoleSourceUser, Name: "User", Description: "Queries the source's logs", Permissions: []string{
			PermSourceRead,
			PermSourceUse,
		}},
		RoleSourceRawQueryUser: {Slug: RoleSourceRawQueryUser, Name: "Raw query user", Description: "Queries the source's logs, raw queries included", Permissions: []string{
			PermSourceRead,
			PermSourceUse,
			PermSourceRawQuery,
		}},
		RoleSourceAuditor: {Slug: RoleSourceAuditor, Name: "Auditor", Description: "Sees the source and reads its history", Permissions: []string{
			PermSourceRead,
			PermViewHistory,
		}},
	},
	RoleKindConnection: {
		RoleConnectionOwner: {Slug: RoleConnectionOwner, Name: "Owner", Description: "Everything on the connection except retarget, including granting roles on it", Permissions: []string{
			PermConnectionRead,
			PermConnectionEdit,
			PermConnectionDelete,
			PermConnectionUse,
			PermConnectionGrant,
			PermConnectionManageGuardrails,
			PermViewHistory,
		}},
		RoleConnectionEditor: {Slug: RoleConnectionEditor, Name: "Editor", Description: "Changes and deletes the connection and its guardrails", Permissions: []string{
			PermConnectionRead,
			PermConnectionEdit,
			PermConnectionDelete,
			PermConnectionManageGuardrails,
		}},
		RoleConnectionViewer: {Slug: RoleConnectionViewer, Name: "Viewer", Description: "Sees the connection and its settings", Permissions: []string{
			PermConnectionRead,
		}},
		RoleConnectionUser: {Slug: RoleConnectionUser, Name: "User", Description: "Binds sources to the connection", Permissions: []string{
			PermConnectionRead,
			PermConnectionUse,
		}},
		RoleConnectionAuditor: {Slug: RoleConnectionAuditor, Name: "Auditor", Description: "Sees the connection and reads its history", Permissions: []string{
			PermConnectionRead,
			PermViewHistory,
		}},
	},
	RoleKindServiceAccount: {
		RoleServiceAccountOwner: {Slug: RoleServiceAccountOwner, Name: "Owner", Description: "Everything on the service account, including its tokens and granting roles on it", Permissions: []string{
			PermServiceAccountRead,
			PermServiceAccountEdit,
			PermServiceAccountDelete,
			PermServiceAccountGrant,
			PermServiceAccountManageTokens,
			PermViewHistory,
		}},
		RoleServiceAccountEditor: {Slug: RoleServiceAccountEditor, Name: "Editor", Description: "Changes or disables the service account and manages its tokens", Permissions: []string{
			PermServiceAccountRead,
			PermServiceAccountEdit,
			PermServiceAccountManageTokens,
		}},
		RoleServiceAccountViewer: {Slug: RoleServiceAccountViewer, Name: "Viewer", Description: "Sees the service account", Permissions: []string{
			PermServiceAccountRead,
		}},
		RoleServiceAccountAuditor: {Slug: RoleServiceAccountAuditor, Name: "Auditor", Description: "Sees the service account and reads its history", Permissions: []string{
			PermServiceAccountRead,
			PermViewHistory,
		}},
	},
}

func RoleKinds() []string {
	return []string{RoleKindGlobal, RoleKindSource, RoleKindConnection, RoleKindServiceAccount}
}

func RolesForKind(kind string) []Role {
	out := make([]Role, 0, len(Roles[kind]))
	for _, r := range Roles[kind] {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Role) int { return strings.Compare(a.Slug, b.Slug) })
	return out
}

func IsBuiltinRole(slug string) bool {
	return strings.HasPrefix(slug, RoleSlugPrefix)
}

func BuiltinRole(kind, slug string) (Role, bool) {
	if !IsBuiltinRole(slug) {
		return Role{}, false
	}
	r, ok := Roles[kind][slug]
	return r, ok
}
