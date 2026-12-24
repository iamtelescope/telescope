package cmd

import (
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/iamtelescope/telescope/cli/internal/output"
)

var roleView = &output.View{
	Columns: []output.Column{
		{Header: "Kind", Path: "kind", Enum: "RESOURCE_KIND_"},
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Built-in", Path: "builtin"},
		{Header: "Bindings", Path: "binding_count"},
		{Header: "Permissions", Path: "permissions", Wide: true},
	},
	Name: "slug",
}

func newRole(s *State) *cobra.Command {
	c := NewResource("role", "Roles: named sets of permissions on one kind of object")
	kind := field{Flag: "kind", Path: "kind", Usage: "The kind of object the role is for", Required: true}
	settings := []field{
		{Flag: "name", Path: "role.name", Usage: "Name for people", Required: true},
		{Flag: "description", Path: "role.description", Usage: "Free-form description"},
		{Flag: "permissions", Path: "role.permissions", Usage: "Permissions of the role (see role permissions)", Required: true},
	}
	c.AddCommand(
		s.command(op{Use: "list", Short: "List roles", Method: "RoleService/ListRoles", List: true, View: roleView}),
		s.command(op{Use: "get <slug>", Short: "Show a role; -o yaml gives a manifest", Method: "RoleService/GetRole",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}, kind}, Kind: "Role", Meta: []string{"kind", "slug"}, View: roleView}),
		s.command(op{Use: "create [slug]", Short: "Create a custom role", Method: "RoleService/CreateRole",
			Fields: append([]field{{Flag: "slug", Path: "role.slug", Arg: true, Optional: true}, {Flag: "kind", Path: "role.kind", Usage: "The kind of object the role is for", Required: true}}, settings...),
			Object: "role", Kind: "Role", View: roleView}),
		s.command(op{Use: "update <slug>", Short: "Change a custom role", Method: "RoleService/UpdateRole",
			Fields: append([]field{{Flag: "slug", Path: "role.slug", Arg: true}, {Flag: "kind", Path: "role.kind", Usage: "The kind of object the role is for"}}, withoutRequired(settings)...),
			Object: "role", Kind: "Role", Update: true, View: roleView}),
		s.command(op{Use: "delete <slug>", Short: "Delete a custom role", Method: "RoleService/DeleteRole",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}, kind}, Confirm: confirmDelete("role", "kind", "slug")}),
		s.unmanage("role", "role", op{Use: "unmanage <slug>", Method: "RoleService/UpdateRole", View: roleView,
			Fields: []field{{Flag: "slug", Path: "role.slug", Arg: true}, {Flag: "kind", Path: "role.kind", Usage: "The kind of object the role is for", Required: true}}}, "role.kind", "role.slug"),
		s.command(op{Use: "permissions", Short: "List the permissions a role or a token can hold", Method: "RoleService/ListPermissions", List: true,
			View: &output.View{Columns: []output.Column{{Header: "Kind", Path: "kind", Enum: "RESOURCE_KIND_"}, {Header: "Name", Path: "name"}, {Header: "Description", Path: "description"}}, Name: "name"}}),
	)
	return c
}

var bindingView = &output.View{
	Columns: []output.Column{
		{Header: "Resource", Path: "resource.kind", Enum: "RESOURCE_KIND_"},
		{Header: "Name", Path: "resource.name"},
		{Header: "Subject", Path: "subject.kind", Enum: "SUBJECT_KIND_"},
		{Header: "Who", Path: "subject.name"},
		{Header: "Role", Path: "role"},
		{Header: "Created", Path: "create_time", Wide: true},
		{Header: "Managed by", Path: "manager", Wide: true},
		{Header: "UID", Path: "uid", Wide: true},
	},
	Name: "role",
}

func newBinding(s *State) *cobra.Command {
	c := NewResource("binding", "Role bindings: who holds which role on which object")
	target := []field{
		{Flag: "resource", Path: "resource", Usage: "The object", Required: true},
		{Flag: "subject", Path: "subject", Usage: "Who holds the role", Required: true},
		{Flag: "role", Path: "role", Usage: "Slug of the role", Required: true},
	}
	c.AddCommand(
		s.command(op{Use: "list", Short: "List role bindings", Method: "AccessService/ListRoleBindings", List: true, View: bindingView,
			Fields: []field{{Flag: "resource", Path: "resource", Usage: "Only bindings on this object"}, {Flag: "subject", Path: "subject", Usage: "Only bindings of this subject"}}}),
		s.command(op{Use: "create", Short: "Grant a role on an object", Method: "AccessService/GrantRole", Fields: target, View: bindingView}),
		s.command(op{Use: "delete", Short: "Revoke a role on an object", Method: "AccessService/RevokeRole", Fields: target,
			Confirm: func(m protoreflect.Message) string {
				return "Revoke role " + valueAt(m, "role") + " of " + valueAt(m, "subject") + " on " + valueAt(m, "resource") + "?"
			}}),
		s.unmanage("a role binding", "", op{Method: "AccessService/SetRoleBindingManager", View: bindingView, Fields: []field{
			{Flag: "resource", Path: "resource", Usage: "The object", Required: true},
			{Flag: "uid", Path: "uid", Usage: "The uid of the binding (see binding list -o wide)", Required: true},
		}}, "uid", "resource"),
		s.command(op{Use: "roles", Short: "List the roles you may grant on an object", Method: "AccessService/ListGrantableRoles", List: true,
			Fields: []field{{Flag: "resource", Path: "resource", Usage: "The object", Required: true}},
			View:   &output.View{Columns: []output.Column{{Header: "Slug", Path: "slug"}, {Header: "Name", Path: "name"}}, Name: "slug"}}),
		s.command(op{Use: "subjects", Short: "Find users, groups or service accounts to grant a role to", Method: "AccessService/ListSubjects", List: true,
			Fields: []field{{Flag: "kind", Path: "kind", Usage: "The kind of subject", Required: true}},
			View:   &output.View{Columns: []output.Column{{Header: "Subject", Path: "subject.name"}, {Header: "Name", Path: "display_name"}}, Name: "subject.name"}}),
	)
	return c
}

var groupView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Members", Path: "member_count"},
		{Header: "Updated", Path: "update_time", Wide: true},
	},
	Name: "slug",
}

func newGroup(s *State) *cobra.Command {
	c := NewResource("group", "Groups of users and service accounts")
	member := &cobra.Command{Use: "member", Short: "The members of a group"}
	members := []field{{Flag: "group", Path: "group", Arg: true}, {Flag: "subject", Path: "members", Arg: true, Rest: true}}
	member.AddCommand(
		s.command(op{Use: "list <group>", Short: "List the members of a group", Method: "GroupService/ListGroupMembers", List: true,
			Fields: []field{{Flag: "group", Path: "group", Arg: true}},
			View:   &output.View{Columns: []output.Column{{Header: "Kind", Path: "subject.kind", Enum: "SUBJECT_KIND_"}, {Header: "Name", Path: "subject.name"}, {Header: "Display name", Path: "display_name"}}, Name: "subject.name"}}),
		s.command(op{Use: "add <group> <subject>...", Short: "Add members (user/NAME, service-account/NAME)", Method: "GroupService/AddGroupMembers", Fields: members}),
		s.command(op{Use: "remove <group> <subject>...", Short: "Remove members", Method: "GroupService/RemoveGroupMembers", Fields: members,
			Confirm: func(m protoreflect.Message) string { return "Remove members from group " + valueAt(m, "group") + "?" }}),
	)
	settings := []field{{Flag: "name", Path: "group.name", Usage: "Name for people", Required: true}}
	c.AddCommand(
		s.command(op{Use: "list", Short: "List groups", Method: "GroupService/ListGroups", List: true, View: groupView,
			Fields: []field{{Flag: "member", Path: "member", Usage: "Only groups with this member"}}}),
		s.command(op{Use: "get <slug>", Short: "Show a group; -o yaml gives a manifest", Method: "GroupService/GetGroup",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Kind: "Group", Meta: []string{"slug"}, View: groupView}),
		s.command(op{Use: "create [slug]", Short: "Create a group", Method: "GroupService/CreateGroup",
			Fields: append([]field{{Flag: "slug", Path: "group.slug", Arg: true, Optional: true}}, settings...), Object: "group", Kind: "Group", View: groupView}),
		s.command(op{Use: "update <slug>", Short: "Rename a group", Method: "GroupService/UpdateGroup",
			Fields: append([]field{{Flag: "slug", Path: "group.slug", Arg: true}}, withoutRequired(settings)...), Object: "group", Kind: "Group", Update: true, View: groupView}),
		s.command(op{Use: "delete <slug>", Short: "Delete a group", Method: "GroupService/DeleteGroup",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("group", "slug")}),
		s.unmanage("group", "group", op{Use: "unmanage <slug>", Method: "GroupService/UpdateGroup", View: groupView,
			Fields: []field{{Flag: "slug", Path: "group.slug", Arg: true}}}, "group.slug"),
		member,
	)
	return c
}

var userView = &output.View{
	Columns: []output.Column{
		{Header: "Username", Path: "username"},
		{Header: "First name", Path: "first_name"},
		{Header: "Last name", Path: "last_name"},
		{Header: "Active", Path: "active"},
		{Header: "Provider", Path: "provider"},
		{Header: "Last login", Path: "last_login_time", Wide: true},
		{Header: "Invite expires", Path: "invite.expire_time", Wide: true},
	},
	Name: "username",
}

func setBool(path string, value bool) func(*cobra.Command, protoreflect.Message) error {
	return func(_ *cobra.Command, m protoreflect.Message) error {
		m.Set(m.Descriptor().Fields().ByName(protoreflect.Name(path)), protoreflect.ValueOfBool(value))
		return nil
	}
}

func newUser(s *State) *cobra.Command {
	c := NewResource("user", "Users: people who sign in")
	username := field{Flag: "username", Path: "username", Arg: true}
	c.AddCommand(
		s.command(op{Use: "list", Short: "List users", Method: "UserService/ListUsers", List: true, View: userView}),
		s.command(op{Use: "get <username>", Short: "Show a user", Method: "UserService/GetUser", Fields: []field{username}, View: userView}),
		s.command(op{Use: "create <username>", Short: "Invite a local user; the answer holds the one-time invite code",
			Long:   "The invite code is a secret: give --secret-file PATH or --show-secret. The person opens the invite page with it and sets a password.",
			Method: "UserService/CreateUser", Secret: true, View: userView,
			Fields: []field{{Flag: "username", Path: "user.username", Arg: true}, {Flag: "first-name", Path: "user.first_name", Usage: "First name"}, {Flag: "last-name", Path: "user.last_name", Usage: "Last name"}}}),
		s.command(op{Use: "enable <username>", Short: "Let a user sign in again", Method: "UserService/SetUserActive", Fields: []field{username},
			Prepare: setBool("active", true), View: userView}),
		s.command(op{Use: "disable <username>", Short: "Stop a user from signing in; their sign-ins and keys stop working", Method: "UserService/SetUserActive", Fields: []field{username},
			Prepare: setBool("active", false), View: userView}),
		s.unmanage("user", "", op{Use: "unmanage <username>", Method: "UserService/SetUserManager", Fields: []field{username}, View: userView}, "username"),
		s.command(op{Use: "invite <username>", Short: "Issue a new invite code for a local user who has not set a password", Method: "UserService/RegenerateInvite",
			Fields: []field{username}, Secret: true, View: userView}),
	)
	return c
}

var tokenView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Mode", Path: "mode", Enum: "TOKEN_MODE_"},
		{Header: "Prefix", Path: "prefix"},
		{Header: "Expires", Path: "expire_time"},
		{Header: "Last used", Path: "last_use_time", Wide: true},
	},
	Name: "slug",
}

func tokenSettings(p string) []field {
	return []field{
		{Flag: "name", Path: p + ".name", Usage: "Name for people", Required: true},
		{Flag: "mode", Path: p + ".mode", Usage: "full: the rights of the owner; scoped: only the --scope permissions", Required: true},
		{Flag: "scope", Path: p + ".scopes", Usage: "A permission of a scoped token"},
		{Flag: "expire", Path: p + ".expire_time", Usage: "When the token stops working"},
	}
}

func newToken(s *State) *cobra.Command {
	c := NewResource("token", "Your API keys")
	c.AddCommand(
		s.command(op{Use: "list", Short: "List your API keys", Method: "TokenService/ListTokens", List: true, View: tokenView}),
		s.command(op{Use: "create [slug]", Short: "Issue an API key; the secret is in the answer only",
			Long:   "The key is a secret that the server shows once: give --secret-file PATH or --show-secret, or nothing is created.",
			Method: "TokenService/CreateToken", Secret: true, View: tokenView,
			Fields: append([]field{{Flag: "slug", Path: "token.slug", Arg: true, Optional: true}}, tokenSettings("token")...)}),
		s.command(op{Use: "delete <slug>", Short: "Delete an API key; it stops working at once", Method: "TokenService/DeleteToken",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("API key", "slug")}),
		s.command(op{Use: "permissions", Short: "List the permissions a scoped key can hold", Method: "TokenService/ListTokenPermissions", List: true,
			View: &output.View{Columns: []output.Column{{Header: "Kind", Path: "kind", Enum: "RESOURCE_KIND_"}, {Header: "Name", Path: "name"}, {Header: "Description", Path: "description"}}, Name: "name"}}),
	)
	return c
}

var serviceAccountView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Active", Path: "active"},
		{Header: "Keys", Path: "token_count"},
		{Header: "Description", Path: "description"},
		{Header: "Last used", Path: "last_use_time", Wide: true},
		{Header: "Creator", Path: "creator", Wide: true},
	},
	Name: "slug",
}

func newServiceAccount(s *State) *cobra.Command {
	c := NewResource("serviceaccount", "Service accounts: robots with roles and API keys")
	settings := []field{
		{Flag: "description", Path: "service_account.description", Usage: "Free-form description"},
		{Flag: "active", Path: "service_account.active", Usage: "Whether its keys work"},
	}
	account := field{Flag: "serviceaccount", Path: "service_account", Arg: true}
	tokens := &cobra.Command{Use: "token", Short: "The API keys of a service account"}
	tokens.AddCommand(
		s.command(op{Use: "list <serviceaccount>", Short: "List the keys of a service account", Method: "ServiceAccountService/ListServiceAccountTokens", List: true,
			Fields: []field{account}, View: tokenView}),
		s.command(op{Use: "create <serviceaccount> [slug]", Short: "Issue a key for a service account; the secret is in the answer only",
			Long:   "The key is a secret that the server shows once: give --secret-file PATH or --show-secret, or nothing is created. In CI: --show-secret | gh secret set TELESCOPE_TOKEN.",
			Method: "ServiceAccountService/CreateServiceAccountToken", Secret: true, View: tokenView,
			Fields: append([]field{account, {Flag: "slug", Path: "token.slug", Arg: true, Optional: true}}, tokenSettings("token")...)}),
		s.command(op{Use: "delete <serviceaccount> <slug>", Short: "Delete a key of a service account", Method: "ServiceAccountService/DeleteServiceAccountToken",
			Fields: []field{account, {Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("key", "service_account", "slug")}),
	)
	c.AddCommand(
		s.command(op{Use: "list", Short: "List service accounts", Method: "ServiceAccountService/ListServiceAccounts", List: true, View: serviceAccountView}),
		s.command(op{Use: "get <slug>", Short: "Show a service account; -o yaml gives a manifest", Method: "ServiceAccountService/GetServiceAccount",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Kind: "ServiceAccount", Meta: []string{"slug"}, View: serviceAccountView}),
		s.command(op{Use: "create <slug>", Short: "Create a service account", Method: "ServiceAccountService/CreateServiceAccount",
			Fields: append([]field{{Flag: "slug", Path: "service_account.slug", Arg: true}}, settings...), Object: "service_account", Kind: "ServiceAccount", View: serviceAccountView}),
		s.command(op{Use: "update <slug>", Short: "Change a service account", Method: "ServiceAccountService/UpdateServiceAccount",
			Fields: append([]field{{Flag: "slug", Path: "service_account.slug", Arg: true}}, settings...), Object: "service_account", Kind: "ServiceAccount", Update: true, View: serviceAccountView}),
		s.command(op{Use: "delete <slug>", Short: "Delete a service account and its keys", Method: "ServiceAccountService/DeleteServiceAccount",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("service account", "slug")}),
		s.unmanage("service account", "service_account", op{Use: "unmanage <slug>", Method: "ServiceAccountService/UpdateServiceAccount", View: serviceAccountView,
			Fields: []field{{Flag: "slug", Path: "service_account.slug", Arg: true}}}, "service_account.slug"),
		s.command(op{Use: "orphans", Short: "Show which service accounts would lose their last owner after a change",
			Long:   "Give one change: --disabled-user, --deleted-group, --disabled-serviceaccount, or --revoked-owners-of with --owner.",
			Method: "ServiceAccountService/GetOrphanedServiceAccounts",
			Fields: []field{
				{Flag: "disabled-user", Path: "disabled_user", Usage: "Username of a user to disable"},
				{Flag: "deleted-group", Path: "deleted_group", Usage: "Slug of a group to delete"},
				{Flag: "disabled-serviceaccount", Path: "disabled_service_account", Usage: "Slug of a service account to disable"},
				{Flag: "revoked-owners-of", Path: "revoked_owners.service_account", Usage: "Slug of a service account whose owners lose the role"},
				{Flag: "owner", Path: "revoked_owners.owners", Usage: "An owner that loses the role"},
			},
			View: &output.View{Columns: []output.Column{{Header: "Service accounts", Path: "service_accounts"}, {Header: "Hidden", Path: "hidden_count"}}}}),
		tokens,
	)
	return c
}

var grantView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Client", Path: "client_kind", Enum: "OAUTH_CLIENT_KIND_"},
		{Header: "Set", Path: "set", Enum: "OAUTH_GRANT_SET_"},
		{Header: "Expires", Path: "expire_time"},
		{Header: "Last used", Path: "last_use_time", Wide: true},
		{Header: "Sources", Path: "sources", Wide: true},
	},
	Name: "slug",
}

func newGrant(s *State) *cobra.Command {
	c := NewResource("grant", "Your sign-ins of telescopectl and MCP clients (OAuth grants)")
	c.AddCommand(
		s.command(op{Use: "list", Short: "List your grants", Method: "OAuthGrantService/ListOAuthGrants", List: true, View: grantView}),
		s.command(op{Use: "get <slug>", Short: "Show a grant", Method: "OAuthGrantService/GetOAuthGrant",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, View: grantView}),
		s.command(op{Use: "update <slug>", Short: "Rename a grant, or change its rights or end", Method: "OAuthGrantService/UpdateOAuthGrant",
			Fields: []field{
				{Flag: "slug", Path: "oauth_grant.slug", Arg: true},
				{Flag: "name", Path: "oauth_grant.name", Usage: "Name for people"},
				{Flag: "set", Path: "oauth_grant.set", Usage: "The rights of the grant"},
				{Flag: "raw-query", Path: "oauth_grant.raw_query", Usage: "Allow raw SQL queries"},
				{Flag: "sources", Path: "oauth_grant.sources", Usage: "Sources the grant may read"},
				{Flag: "expire", Path: "oauth_grant.expire_time", Usage: "When the grant ends"},
			},
			Object: "oauth_grant", Update: true, View: grantView}),
		s.command(op{Use: "delete <slug>", Short: "Revoke a grant; its tokens stop working at once", Method: "OAuthGrantService/DeleteOAuthGrant",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("grant", "slug")}),
	)
	return c
}
