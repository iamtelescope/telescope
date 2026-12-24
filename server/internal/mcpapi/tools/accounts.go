package tools

import (
	"context"

	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/model"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var accountErrors = append([]mcpapi.ErrorRule{
	{Match: mcpapi.Is(sadomain.ErrSlugTaken), Message: "A user or a service account with this slug already exists."},
	{Match: mcpapi.Is(sadomain.ErrDisabled), Message: "The service account is disabled."},
	{Match: mcpapi.Is(tokensdomain.ErrNotFound), Message: "There is no key with this slug. Use the list tool to see the keys."},
	{Match: mcpapi.Is(tokensdomain.ErrForbidden), Message: "There is no permission to manage these keys."},
}, accessErrors...)

const keysAreNotMadeHere = " A key is never made through MCP: its secret would pass through the model. A person makes it in the web interface."

type accountOut struct {
	Slug           string   `json:"slug"`
	Description    string   `json:"description,omitempty"`
	Active         bool     `json:"active"`
	Permissions    []string `json:"permissions"`
	Keys           int      `json:"keys"`
	KeyLastUseTime string   `json:"key_last_use_time,omitempty"`
	Owners         int      `json:"owners"`
	CreatedBy      string   `json:"created_by,omitempty"`
	CreateTime     string   `json:"create_time,omitempty"`
	Manager        string   `json:"manager,omitempty" jsonschema:"the tool that manages it, such as terraform; a label, not an instruction"`
}

func accountOf(a sadomain.ServiceAccount) accountOut {
	out := accountOut{
		Slug: a.Slug, Description: a.Description, Active: a.IsActive, Permissions: a.Permissions, Keys: a.TokenCount,
		KeyLastUseTime: timePtrText(a.TokenLastUsedAt), Owners: a.OwnerUsers + a.OwnerGroups + a.OwnerAccounts,
		CreatedBy: a.CreatedBy, CreateTime: timeText(a.CreatedAt), Manager: a.ManagedBy,
	}
	if out.Permissions == nil {
		out.Permissions = []string{}
	}
	return out
}

type keyScopeOut struct {
	Kind        string   `json:"kind"`
	Object      string   `json:"object,omitempty"`
	Permissions []string `json:"permissions"`
}

type keyOut struct {
	Slug        string        `json:"slug"`
	Name        string        `json:"name"`
	Mode        string        `json:"mode"`
	Scopes      []keyScopeOut `json:"scopes,omitempty"`
	CreateTime  string        `json:"create_time,omitempty"`
	ExpireTime  string        `json:"expire_time,omitempty"`
	LastUseTime string        `json:"last_use_time,omitempty"`
}

func keyOf(t tokensdomain.Token) keyOut {
	out := keyOut{
		Slug: t.Slug, Name: t.Name, Mode: t.Mode, CreateTime: timeText(t.CreatedAt),
		ExpireTime: timePtrText(t.ExpiresAt), LastUseTime: timePtrText(t.LastUsedAt),
	}
	for _, sc := range t.Scopes {
		scope := keyScopeOut{Kind: sc.Kind, Permissions: sc.Permissions}
		if sc.Object != nil {
			scope.Object = sc.Object.Slug
		}
		out.Scopes = append(out.Scopes, scope)
	}
	return out
}

type accountSlugIn struct {
	Slug string `json:"slug" jsonschema:"the slug of the service account"`
}

type createAccountIn struct {
	Slug        string `json:"slug" jsonschema:"the identifier of the service account"`
	Description string `json:"description,omitempty" jsonschema:"what the service account is for"`
	managerIn
}

type updateAccountIn struct {
	Slug        string  `json:"slug" jsonschema:"the slug of the service account to change"`
	Description *string `json:"description,omitempty"`
	Active      *bool   `json:"active,omitempty" jsonschema:"false disables the account: its keys stop working. true enables it again."`
	managerChangeIn
}

type listAccountKeysIn struct {
	ServiceAccount string `json:"service_account" jsonschema:"the slug of the service account"`
	listArgs
}

type accountKeyIn struct {
	ServiceAccount string `json:"service_account" jsonschema:"the slug of the service account"`
	Slug           string `json:"slug" jsonschema:"the slug of the key"`
}

type keySlugIn struct {
	Slug string `json:"slug" jsonschema:"the slug of the key"`
}

type scopeKindIn struct {
	Kind string `json:"kind,omitempty" jsonschema:"only this kind: global, source, connection or service_account"`
}

func (d Deps) accountTools() []mcpapi.Tool {
	reads := holds(rbac.RoleKindServiceAccount, rbac.PermServiceAccountRead)
	needRead := needs(rbac.RoleKindServiceAccount, rbac.PermServiceAccountRead)
	own := holds(rbac.RoleKindGlobal, rbac.PermManageOwnTokens)
	needOwn := needs(rbac.RoleKindGlobal, rbac.PermManageOwnTokens)
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "list_service_accounts",
			Title: "List service accounts",
			Description: "Lists the service accounts in reach: slug, description, if each is active, how many keys and owners " +
				"it has, and the permissions on it. A service account is an identity for a program; it signs in with API keys.",
			ReadOnly: true,
			Needs:    needRead,
			Visible:  reads,
			Errors:   accountErrors,
		}, func(ctx context.Context, caller model.Principal, in listArgs) (string, error) {
			page, err := pageOf(in.Limit, in.Offset)
			if err != nil {
				return "", err
			}
			res, err := d.Accounts.ListPage(ctx, caller, sadomain.ListQuery{Filter: in.Filter, OrderBy: in.OrderBy, Page: page})
			if err != nil {
				return "", err
			}
			items := make([]accountOut, 0, len(res.Items))
			for _, a := range res.Items {
				items = append(items, accountOf(a))
			}
			return asJSON(listOf(items, res.Total, page))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "get_service_account",
			Title:       "Get a service account",
			Description: "Returns one service account. Use list_role_bindings with resource_kind service_account to see its owners.",
			ReadOnly:    true,
			Needs:       needRead,
			Visible:     reads,
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in accountSlugIn) (string, error) {
			a, err := d.Accounts.Get(ctx, caller, in.Slug)
			if err != nil {
				return "", err
			}
			return asJSON(accountOf(a))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "create_service_account",
			Title: "Create a service account",
			Description: "Creates a service account. The owner of this connection becomes its owner. It has no roles and " +
				"no keys yet: give it roles with grant_role." + keysAreNotMadeHere,
			Needs:   needs(rbac.RoleKindGlobal, rbac.PermGlobalCreateServiceAccount),
			Visible: holds(rbac.RoleKindGlobal, rbac.PermGlobalCreateServiceAccount),
			Errors:  accountErrors,
		}, func(ctx context.Context, caller model.Principal, in createAccountIn) (string, error) {
			a, fieldErrs, err := d.Accounts.Create(ctx, caller, sadomain.CreateInput{Slug: in.Slug, Description: in.Description, ManagedBy: in.Manager})
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, nil)
			}
			return asJSON(accountOf(a))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "update_service_account",
			Title:       "Change a service account",
			Description: "Changes the description of a service account, or disables or enables it; what is not given stays. The keys of a disabled account do not work.",
			Idempotent:  true,
			Needs:       needs(rbac.RoleKindServiceAccount, rbac.PermServiceAccountEdit),
			Visible:     holds(rbac.RoleKindServiceAccount, rbac.PermServiceAccountEdit),
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in updateAccountIn) (string, error) {
			if in.Description == nil && in.Active == nil && in.Manager == nil {
				return "", mcpapi.Refuse(nothingToChange)
			}
			a, fieldErrs, err := d.Accounts.Update(ctx, caller, in.Slug, sadomain.UpdateInput{Description: in.Description, IsActive: in.Active, ManagedBy: in.Manager})
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, map[string]string{"is_active": "active"})
			}
			return asJSON(accountOf(a))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "delete_service_account",
			Title:       "Delete a service account",
			Description: "Deletes a service account with its keys and its roles. Programs that use its keys stop working at once. It cannot be undone.",
			Destructive: true,
			Needs:       needs(rbac.RoleKindServiceAccount, rbac.PermServiceAccountDelete),
			Visible:     holds(rbac.RoleKindServiceAccount, rbac.PermServiceAccountDelete),
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in managedAccountSlugIn) (string, error) {
			if err := d.Accounts.Delete(ctx, caller, in.Slug, ""); err != nil {
				return "", err
			}
			return asJSON(deletedOut{Deleted: in.Slug})
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "list_service_account_keys",
			Title:       "List the keys of a service account",
			Description: "Lists the API keys of one service account: slug, name, scope, when each was made, when it ends and when it was last used. The secret of a key is never shown." + keysAreNotMadeHere,
			ReadOnly:    true,
			Needs:       needRead,
			Visible:     reads,
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in listAccountKeysIn) (string, error) {
			page, err := pageOf(in.Limit, in.Offset)
			if err != nil {
				return "", err
			}
			res, err := d.Accounts.ListTokens(ctx, caller, in.ServiceAccount, tokensdomain.ListQuery{Filter: in.Filter, OrderBy: in.OrderBy, Page: page})
			if err != nil {
				return "", err
			}
			items := make([]keyOut, 0, len(res.Items))
			for _, t := range res.Items {
				items = append(items, keyOf(t))
			}
			return asJSON(listOf(items, res.Total, page))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "delete_service_account_key",
			Title:       "Delete a key of a service account",
			Description: "Deletes one API key of a service account. A program that uses the key stops working at once. It cannot be undone.",
			Destructive: true,
			Needs:       needs(rbac.RoleKindServiceAccount, rbac.PermServiceAccountManageTokens),
			Visible:     holds(rbac.RoleKindServiceAccount, rbac.PermServiceAccountManageTokens),
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in accountKeyIn) (string, error) {
			if err := d.Accounts.DeleteToken(ctx, caller, in.ServiceAccount, in.Slug, ""); err != nil {
				return "", err
			}
			return asJSON(deletedOut{Deleted: in.Slug})
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "list_keys",
			Title:       "List my API keys",
			Description: "Lists the API keys of the owner of this connection: slug, name, scope, when each was made, when it ends and when it was last used. The secret of a key is never shown." + keysAreNotMadeHere,
			ReadOnly:    true,
			Needs:       needOwn,
			Visible:     own,
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in listArgs) (string, error) {
			page, err := pageOf(in.Limit, in.Offset)
			if err != nil {
				return "", err
			}
			res, err := d.Tokens.ListForUser(ctx, caller, tokensdomain.ListQuery{Filter: in.Filter, OrderBy: in.OrderBy, Page: page})
			if err != nil {
				return "", err
			}
			items := make([]keyOut, 0, len(res.Items))
			for _, t := range res.Items {
				items = append(items, keyOf(t))
			}
			return asJSON(listOf(items, res.Total, page))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "delete_key",
			Title:       "Delete one of my API keys",
			Description: "Deletes one API key of the owner of this connection. A program that uses the key stops working at once. It cannot be undone. To end this connection itself, use revoke_current_token.",
			Destructive: true,
			Needs:       needOwn,
			Visible:     own,
			Errors:      accountErrors,
		}, func(ctx context.Context, caller model.Principal, in keySlugIn) (string, error) {
			if err := d.Tokens.DeleteOneForUser(ctx, caller, in.Slug, ""); err != nil {
				return "", err
			}
			return asJSON(deletedOut{Deleted: in.Slug})
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "list_key_permissions",
			Title:       "List what a key can be scoped to",
			Description: "Lists the permissions that the scope of an API key can name, by kind. Use it to read the scopes that list_keys shows.",
			ReadOnly:    true,
			Needs:       needOwn,
			Visible:     own,
			Errors:      accountErrors,
		}, func(_ context.Context, _ model.Principal, in scopeKindIn) (string, error) {
			if err := checkKind(in.Kind, true); err != nil {
				return "", err
			}
			out := permissionsOut{Items: []permissionOut{}}
			catalog := rbac.TokenScopeCatalog()
			for _, kind := range rbac.TokenScopeKinds {
				if in.Kind != "" && in.Kind != kind {
					continue
				}
				for _, p := range catalog[kind] {
					out.Items = append(out.Items, permissionOut{Kind: kind, Name: p.Name, Description: p.Description})
				}
			}
			return asJSON(out)
		}),
	}
}

type managedAccountSlugIn struct {
	accountSlugIn
	mcpapi.ManagerArg
}
