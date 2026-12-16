package rbac

import (
	"slices"

	"github.com/iamtelescope/telescope/internal/store"
)

type Permission struct {
	Name        string
	Description string
	Operations  []string
}

var Catalog = map[string][]Permission{
	RoleKindGlobal: {
		{PermGlobalReadUser, "See users", []string{"List users and open a user's page", "Read a user's history in the audit log", "Pick users when granting a role or giving an override"}},
		{PermGlobalCreateUser, "Invite users", []string{"Invite a user: create a local account with a one-time invite code"}},
		{PermGlobalEditUser, "Activate and deactivate users", []string{"Activate and deactivate a user, when you cover every role the user holds", "See which service accounts a user's deactivation would leave without an owner"}},
		{PermGlobalResetUser, "Reset a user's sign-in (regenerate the invite), which lets one sign in as that user", []string{"Issue a new invite code to a local user, which ends their sessions and revokes their tokens; whoever holds the code signs in as that user, so you must cover every role they hold"}},
		{PermGlobalReadGroup, "See groups and their members", []string{"List groups, open a group and list its members", "Read a group's history in the audit log", "Pick groups when granting a role or giving an override"}},
		{PermGlobalCreateGroup, "Create groups", []string{"Create a group"}},
		{PermGlobalEditGroup, "Rename groups", []string{"Rename a group"}},
		{PermGlobalDeleteGroup, "Delete groups", []string{"Delete a group, when you cover every role it holds", "See which service accounts a group's deletion would leave without an owner"}},
		{PermGlobalManageMembersGroup, "Add members to groups and remove them", []string{"Add members to a group and remove them, when you cover every role the group holds"}},
		{PermGrantGlobalRole, "Grant and revoke global roles, and see global role bindings", []string{"See global role bindings, and the global roles of a user or a group", "Grant and revoke a global role, when you hold every permission it gives", "See the global roles in the catalogue"}},
		{PermGlobalReadRole, "See every role and its permissions", []string{"See every role of every kind and its permissions"}},
		{PermGlobalCreateRole, "Create custom roles", []string{"Create a custom role, with grant on every object of its kind and every permission it gives"}},
		{PermGlobalEditRole, "Change custom roles", []string{"Change a custom role's name, description and permissions; a permission added or removed must be yours on every object of its kind, and every holder gets the change at once"}},
		{PermGlobalDeleteRole, "Delete custom roles", []string{"Delete a custom role and revoke every binding of it, with grant and every permission it gives on every object of its kind"}},
		{PermViewGuardrailUsage, "See the guardrail counters of every connection and source", []string{"See the guardrails and the counters in use of every connection and source", "See every override, of every subject", "See the system guardrails and their overrides"}},
		{PermManageSystemGuardrails, "Manage the system guardrails and their overrides", []string{"See and change the limits on calls to the API and to MCP", "Create, change and delete the overrides of these limits, and pick who gets them"}},
		{PermManageSystemSettings, "Manage the system settings", []string{"See and change who may use MCP"}},
		{PermUseMCP, "Use MCP when it is open by permission", []string{"Use MCP when the system setting opens it by permission; it is checked on the owner of the token, so it is not a token scope"}},
		{PermViewAuditLog, "Read the whole audit log", []string{"Read the whole audit log, client addresses and user agents included", "Read the history of any object", "Count as view_history on every object when granting or changing roles"}},
		{PermGlobalCreateSource, "Create sources", []string{"Create a source on a connection you may use; you become its owner"}},
		{PermGlobalReadSource, "Read every source", []string{"read on every source, current and future"}},
		{PermGlobalUseSource, "Query every source", []string{"use on every source, current and future"}},
		{PermGlobalRawQuerySource, "Run raw queries on every source", []string{"raw_query on every source, current and future"}},
		{PermGlobalViewRequestDiagnosticsSource, "See the details of your own requests to every source", []string{"view_request_diagnostics on every source, current and future"}},
		{PermGlobalEditSource, "Edit every source", []string{"edit on every source, current and future"}},
		{PermGlobalDeleteSource, "Delete every source", []string{"delete on every source, current and future"}},
		{PermGlobalGrantSource, "Grant roles on every source", []string{"grant on every source, current and future", "See the source roles in the catalogue"}},
		{PermGlobalManageGuardrailsSource, "Manage guardrails and overrides of every source", []string{"manage_guardrails on every source, current and future"}},
		{PermGlobalManageSavedViewsSource, "Manage the shared saved views of every source", []string{"manage_saved_views on every source, current and future"}},
		{PermGlobalCreateConnection, "Create connections", []string{"Create a connection; you become its owner"}},
		{PermGlobalReadConnection, "Read every connection", []string{"read on every connection, current and future"}},
		{PermGlobalUseConnection, "Bind sources to every connection", []string{"use on every connection, current and future"}},
		{PermGlobalEditConnection, "Edit every connection", []string{"edit on every connection, current and future"}},
		{PermGlobalDeleteConnection, "Delete every connection", []string{"delete on every connection, current and future"}},
		{PermGlobalGrantConnection, "Grant roles on every connection", []string{"grant on every connection, current and future", "See the connection roles in the catalogue"}},
		{PermGlobalManageGuardrailsConnection, "Manage guardrails and overrides of every connection", []string{"manage_guardrails on every connection, current and future"}},
		{PermGlobalRetargetConnection, "Point every connection at another server with its stored secrets, which is the same as reading them", []string{"retarget on every connection, current and future"}},
		{PermGlobalCreateServiceAccount, "Create service accounts", []string{"Create a service account; you become its owner"}},
		{PermGlobalReadServiceAccount, "Read every service account", []string{"read on every service account, current and future"}},
		{PermGlobalEditServiceAccount, "Edit every service account", []string{"edit on every service account, current and future"}},
		{PermGlobalDeleteServiceAccount, "Delete every service account", []string{"delete on every service account, current and future"}},
		{PermGlobalGrantServiceAccount, "Grant roles on every service account", []string{"grant on every service account, current and future", "See the service account roles in the catalogue"}},
		{PermGlobalManageTokensServiceAccount, "Issue and revoke tokens of every service account", []string{"manage_tokens on every service account, current and future: act as any of them"}},
	},
	RoleKindSource: {
		{PermSourceRead, "See the source and its settings", []string{"See the source in lists and open its page", "Read its settings, columns and field metadata", "Read its guardrails and the saved views shared on it"}},
		{PermSourceUse, "Query the source's logs", []string{"Query its logs and its histogram", "See the limits that apply to you on it"}},
		{PermSourceRawQuery, "Run raw queries on the source", []string{"Run raw queries on it, where its kind supports them"}},
		{PermSourceViewRequestDiagnostics, "See the details of your own requests to the source", []string{"See what Telescope sent to the source for your logs and graph: for ClickHouse, the SQL and the query id"}},
		{PermSourceEdit, "Edit the source", []string{"Change its settings"}},
		{PermSourceDelete, "Delete the source", []string{"Delete it, with its role bindings, guardrails and saved views"}},
		{PermSourceGrant, "Grant roles on the source", []string{"See who holds roles on it", "Grant and revoke roles on it, when you hold every permission of the role here", "Pick users and groups when granting"}},
		{PermSourceManageGuardrails, "Manage the source's guardrails and overrides", []string{"Change its guardrails", "Create, change and delete overrides on it, and pick who gets them"}},
		{PermSourceManageSavedViews, "Manage the source's shared saved views", []string{"Create, change and delete the saved views shared on it"}},
		{PermViewHistory, "Read the source's history in the audit log", []string{"Read its history in the audit log"}},
	},
	RoleKindConnection: {
		{PermConnectionRead, "See the connection and its settings", []string{"See the connection in lists and open its page", "Read its settings; secrets are never shown", "Read its guardrails"}},
		{PermConnectionUse, "Bind sources to the connection", []string{"Create sources on it and read its databases and tables for them"}},
		{PermConnectionEdit, "Edit the connection", []string{"Change its settings and secrets; a change of its destination needs the secrets again", "Test it, with the settings on screen; a changed destination needs the secrets again"}},
		{PermConnectionDelete, "Delete the connection", []string{"Delete it, when no source uses it"}},
		{PermConnectionGrant, "Grant roles on the connection", []string{"See who holds roles on it", "Grant and revoke roles on it, when you hold every permission of the role here", "Pick users and groups when granting"}},
		{PermConnectionManageGuardrails, "Manage the connection's guardrails and overrides", []string{"Change its guardrails", "Create, change and delete overrides on it, and pick who gets them"}},
		{PermConnectionRetarget, "Point the connection at another server with its stored secrets, which is the same as reading them", []string{"Change its destination (host, port, ssl, verify, CA certificate, server host name) and keep the stored password and client certificate key, for a save and for a test; each use is recorded in the audit log"}},
		{PermViewHistory, "Read the connection's history in the audit log", []string{"Read its history in the audit log"}},
	},
	RoleKindServiceAccount: {
		{PermServiceAccountRead, "See the service account", []string{"See the service account in lists and open its page", "See its roles elsewhere and its tokens; secrets are never shown"}},
		{PermServiceAccountEdit, "Edit or disable the service account", []string{"Change its description", "Disable and enable it"}},
		{PermServiceAccountDelete, "Delete the service account", []string{"Delete it, with its tokens"}},
		{PermServiceAccountGrant, "Grant roles on the service account", []string{"See who holds roles on it, its owners included", "Grant and revoke roles on it, when you hold every permission of the role here"}},
		{PermServiceAccountManageTokens, "Issue and revoke the service account's tokens", []string{"Issue and revoke its tokens: act as the account, with all of its access"}},
		{PermViewHistory, "Read the service account's history in the audit log", []string{"Read its history in the audit log"}},
	},
}

var OwnPermissions = []Permission{
	{PermManageOwnTokens, "Issue, list and revoke one's own tokens", nil},
	{PermManageOwnSavedViews, "Create, change and delete one's own personal saved views", nil},
	{PermViewOwnHistory, "Read one's own history in the audit log", nil},
}

func OwnPermissionsOf(kind string) []string {
	if kind == store.UserKindServiceAccount {
		return []string{PermManageOwnSavedViews, PermViewOwnHistory}
	}
	return []string{PermManageOwnTokens, PermManageOwnSavedViews, PermViewOwnHistory}
}

var NotTokenScopePermissions = []string{PermUseMCP}

var TokenScopeKinds = []string{RoleKindGlobal, RoleKindSource, RoleKindConnection, RoleKindServiceAccount}

func TokenScopeCatalog() map[string][]Permission {
	out := make(map[string][]Permission, len(TokenScopeKinds))
	for _, kind := range TokenScopeKinds {
		out[kind] = Catalog[kind]
	}
	global := slices.DeleteFunc(slices.Clone(Catalog[RoleKindGlobal]), func(p Permission) bool {
		return slices.Contains(NotTokenScopePermissions, p.Name)
	})
	out[RoleKindGlobal] = append(global, OwnPermissions...)
	return out
}

func IsTokenScopePermission(kind, perm string) bool {
	return slices.ContainsFunc(TokenScopeCatalog()[kind], func(p Permission) bool { return p.Name == perm })
}
