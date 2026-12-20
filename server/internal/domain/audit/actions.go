package audit

type Action string

const (
	ConnectionCreate           Action = "connection.create"
	ConnectionUpdate           Action = "connection.update"
	ConnectionRetarget         Action = "connection.retarget"
	ConnectionDelete           Action = "connection.delete"
	ConnectionSecretsReencrypt Action = "connection.secrets.reencrypt"
	ConnectionRoleGrant        Action = "connection.role.grant"
	ConnectionRoleRevoke       Action = "connection.role.revoke"
	ConnectionGuardrailsUpdate Action = "connection.guardrails.update"
	ConnectionOverrideCreate   Action = "connection.override.create"
	ConnectionOverrideUpdate   Action = "connection.override.update"
	ConnectionOverrideDelete   Action = "connection.override.delete"

	SourceCreate           Action = "source.create"
	SourceUpdate           Action = "source.update"
	SourceDelete           Action = "source.delete"
	SourceRoleGrant        Action = "source.role.grant"
	SourceRoleRevoke       Action = "source.role.revoke"
	SourceGuardrailsUpdate Action = "source.guardrails.update"
	SourceOverrideCreate   Action = "source.override.create"
	SourceOverrideUpdate   Action = "source.override.update"
	SourceOverrideDelete   Action = "source.override.delete"
	SourceSavedViewCreate  Action = "source.saved_view.create"
	SourceSavedViewUpdate  Action = "source.saved_view.update"
	SourceSavedViewDelete  Action = "source.saved_view.delete"
	SourceSavedViewShare   Action = "source.saved_view.share"
	SourceSavedViewUnshare Action = "source.saved_view.unshare"

	UserCreate           Action = "user.create"
	UserUpdate           Action = "user.update"
	UserDelete           Action = "user.delete"
	UserActivate         Action = "user.activate"
	UserDeactivate       Action = "user.deactivate"
	UserInviteRegenerate Action = "user.invite.regenerate"
	UserInviteRedeem     Action = "user.invite.redeem"
	UserPasswordSet      Action = "user.password.set"
	UserSessionsRevoke   Action = "user.sessions.revoke"
	UserTokenCreate      Action = "user.token.create"
	UserTokenRevoke      Action = "user.token.revoke"
	UserTokenUpdate      Action = "user.token.update"

	UserMCPConnectionApprove Action = "user.mcp_connection.approve"
	UserMCPConnectionCreate  Action = "user.mcp_connection.create"
	UserMCPConnectionUpdate  Action = "user.mcp_connection.update"
	UserMCPConnectionRevoke  Action = "user.mcp_connection.revoke"
	UserMCPConnectionReplay  Action = "user.mcp_connection.replay"
	UserMCPClientRefuse      Action = "user.mcp_client.refuse"
	UserCLILoginApprove      Action = "user.cli_login.approve"
	UserCLILoginCreate       Action = "user.cli_login.create"
	UserCLILoginUpdate       Action = "user.cli_login.update"
	UserCLILoginRevoke       Action = "user.cli_login.revoke"
	UserCLILoginReplay       Action = "user.cli_login.replay"

	UserSavedViewCreate Action = "user.saved_view.create"
	UserSavedViewUpdate Action = "user.saved_view.update"
	UserSavedViewDelete Action = "user.saved_view.delete"
	UserLogin           Action = "user.login"
	UserLoginFailed     Action = "user.login.failed"
	UserLogout          Action = "user.logout"

	ServiceAccountCreate      Action = "service_account.create"
	ServiceAccountUpdate      Action = "service_account.update"
	ServiceAccountDelete      Action = "service_account.delete"
	ServiceAccountActivate    Action = "service_account.activate"
	ServiceAccountDeactivate  Action = "service_account.deactivate"
	ServiceAccountRoleGrant   Action = "service_account.role.grant"
	ServiceAccountRoleRevoke  Action = "service_account.role.revoke"
	ServiceAccountTokenCreate Action = "service_account.token.create"
	ServiceAccountTokenRevoke Action = "service_account.token.revoke"
	ServiceAccountTokenUpdate Action = "service_account.token.update"

	GroupCreate       Action = "group.create"
	GroupUpdate       Action = "group.update"
	GroupDelete       Action = "group.delete"
	GroupMemberAdd    Action = "group.member.add"
	GroupMemberRemove Action = "group.member.remove"

	GlobalRoleGrant        Action = "global.role.grant"
	GlobalRoleRevoke       Action = "global.role.revoke"
	GlobalGuardrailsUpdate Action = "global.guardrails.update"
	GlobalOverrideCreate   Action = "global.override.create"
	GlobalOverrideUpdate   Action = "global.override.update"
	GlobalOverrideDelete   Action = "global.override.delete"
	GlobalSettingsUpdate   Action = "global.settings.update"
	GlobalOIDCIssuerBind   Action = "global.oidc_issuer.bind"

	RoleCreate Action = "role.create"
	RoleUpdate Action = "role.update"
	RoleDelete Action = "role.delete"

	AuditCleanup Action = "audit.cleanup"
)

var categories = map[Action]string{
	UserLogin:       CategoryActivity,
	UserLoginFailed: CategoryActivity,
	UserLogout:      CategoryActivity,
	AuditCleanup:    CategoryMaintenance,
}

var catalog = map[Action]struct{}{}

func init() {
	for _, a := range Actions() {
		catalog[a] = struct{}{}
	}
}

func Actions() []Action {
	return []Action{
		ConnectionCreate, ConnectionUpdate, ConnectionRetarget, ConnectionDelete, ConnectionSecretsReencrypt,
		ConnectionRoleGrant, ConnectionRoleRevoke, ConnectionGuardrailsUpdate,
		ConnectionOverrideCreate, ConnectionOverrideUpdate, ConnectionOverrideDelete,
		SourceCreate, SourceUpdate, SourceDelete, SourceRoleGrant, SourceRoleRevoke,
		SourceGuardrailsUpdate, SourceOverrideCreate, SourceOverrideUpdate, SourceOverrideDelete,
		SourceSavedViewCreate, SourceSavedViewUpdate, SourceSavedViewDelete,
		SourceSavedViewShare, SourceSavedViewUnshare,
		UserCreate, UserUpdate, UserDelete, UserActivate, UserDeactivate,
		UserInviteRegenerate, UserInviteRedeem, UserPasswordSet, UserSessionsRevoke,
		UserTokenCreate, UserTokenRevoke, UserTokenUpdate, UserSavedViewCreate, UserSavedViewUpdate, UserSavedViewDelete,
		UserLogin, UserLoginFailed, UserLogout,
		UserMCPConnectionApprove, UserMCPConnectionCreate, UserMCPConnectionUpdate, UserMCPConnectionRevoke,
		UserMCPConnectionReplay,
		UserMCPClientRefuse,
		UserCLILoginApprove, UserCLILoginCreate, UserCLILoginUpdate, UserCLILoginRevoke, UserCLILoginReplay,
		ServiceAccountCreate, ServiceAccountUpdate, ServiceAccountDelete,
		ServiceAccountActivate, ServiceAccountDeactivate, ServiceAccountRoleGrant, ServiceAccountRoleRevoke,
		ServiceAccountTokenCreate, ServiceAccountTokenRevoke, ServiceAccountTokenUpdate,
		GroupCreate, GroupUpdate, GroupDelete, GroupMemberAdd, GroupMemberRemove,
		GlobalRoleGrant, GlobalRoleRevoke,
		GlobalGuardrailsUpdate, GlobalOverrideCreate, GlobalOverrideUpdate, GlobalOverrideDelete, GlobalSettingsUpdate,
		GlobalOIDCIssuerBind,
		RoleCreate, RoleUpdate, RoleDelete,
		AuditCleanup,
	}
}

func Known(a Action) bool {
	_, ok := catalog[a]
	return ok
}

func categoryOf(a Action, outcome string, activity bool) string {
	if outcome == OutcomeDenied || activity {
		return CategoryActivity
	}
	if c, ok := categories[a]; ok {
		return c
	}
	return CategoryChange
}
