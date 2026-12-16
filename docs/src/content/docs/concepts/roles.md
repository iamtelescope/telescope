---
title: Roles and permissions
description: What each permission allows, which permission each operation needs, the built-in roles, custom roles, and the rule that nobody hands out more access than they hold.
---

Every action in Telescope needs a permission, and permissions are handed out in
roles. This page answers both questions a reader brings:

- _I hold these permissions: what can I do?_ See
  [What each permission allows](#what-each-permission-allows).
- _I want to do this: which permission do I need?_ See
  [Which permission an operation needs](#which-permission-an-operation-needs).

The lists on this page are generated from the server's own catalogue, and a test
fails when they drift from it.

## How access is decided

A **role** is a named set of permissions on one kind of object. There are four
kinds: **global** roles apply to the whole server, and **source**,
**connection** and **service account** roles apply to the one object they are
granted on.

A role is granted to a **subject**: a person, a group or a
[service account](/concepts/service-accounts). A member of a group holds every
role granted to the group.

A subject holds a permission on an object when a role it holds there, directly
or through a group, gives it, or when a global permission stands for it on
every object of the kind: `global_read_source` is `read` on every source,
current and future. A permission on one source says nothing about another.

A [scoped token](/concepts/service-accounts) narrows its owner's permissions to
the ones its scope names, an admin's too. Three personal permissions are never
part of a role: `manage_own_tokens` (people only), `manage_own_saved_views` and
`view_own_history`. Every person has them; a token scope can narrow them away.

:::note[Global role changes need a page reload]
The web interface reads the signed-in user's global permissions once, when it
loads. After a global role is granted or revoked, directly or through a group,
the menu and the actions it offers catch up on the next reload. The server
enforces the change at once either way.
:::

## Built-in roles

Telescope comes with these roles. Their slugs start with `tlsc-`, a prefix no
custom role may use, and they cannot be changed: a new Telescope version may
give a built-in role more (the release notes say so), and only a major version
takes anything away. To start from one and change it, duplicate it.

<!-- generated: built-in roles -->

### Global

- **Admin** (`tlsc-admin`): Every global permission: full control of the installation. Gives `global_read_user`, `global_create_user`, `global_edit_user`, `global_reset_user`, `global_read_group`, `global_create_group`, `global_edit_group`, `global_delete_group`, `global_manage_members_group`, `grant_global_role`, `global_read_role`, `global_create_role`, `global_edit_role`, `global_delete_role`, `view_guardrail_usage`, `manage_system_guardrails`, `manage_system_settings`, `use_mcp`, `view_audit_log`, `global_create_source`, `global_read_source`, `global_edit_source`, `global_grant_source`, `global_raw_query_source`, `global_view_request_diagnostics_source`, `global_use_source`, `global_delete_source`, `global_manage_guardrails_source`, `global_manage_saved_views_source`, `global_create_connection`, `global_read_connection`, `global_edit_connection`, `global_grant_connection`, `global_use_connection`, `global_delete_connection`, `global_manage_guardrails_connection`, `global_retarget_connection`, `global_create_service_account`, `global_read_service_account`, `global_edit_service_account`, `global_delete_service_account`, `global_grant_service_account`, `global_manage_tokens_service_account`.
- **Auditor** (`tlsc-auditor`): Reads the whole audit log. Gives `view_audit_log`.
- **Connection manager** (`tlsc-connection-manager`): Creates connections. Gives `global_create_connection`.
- **Service account manager** (`tlsc-service-account-manager`): Creates service accounts. Gives `global_create_service_account`.
- **Source manager** (`tlsc-source-manager`): Creates sources. Gives `global_create_source`.

### On a source

- **Auditor** (`tlsc-auditor`): Sees the source and reads its history. Gives `read`, `view_history`.
- **Editor** (`tlsc-editor`): Changes and deletes the source, its guardrails and its shared saved views; does not query it. Gives `read`, `edit`, `delete`, `manage_guardrails`, `manage_saved_views`.
- **Owner** (`tlsc-owner`): Everything on the source, including granting roles on it. Gives `read`, `edit`, `delete`, `use`, `grant`, `raw_query`, `view_request_diagnostics`, `manage_guardrails`, `manage_saved_views`, `view_history`.
- **Raw query user** (`tlsc-raw-query-user`): Queries the source's logs, raw queries included. Gives `read`, `use`, `raw_query`.
- **User** (`tlsc-user`): Queries the source's logs. Gives `read`, `use`.
- **Viewer** (`tlsc-viewer`): Sees the source and its settings. Gives `read`.

### On a connection

- **Auditor** (`tlsc-auditor`): Sees the connection and reads its history. Gives `read`, `view_history`.
- **Editor** (`tlsc-editor`): Changes and deletes the connection and its guardrails. Gives `read`, `edit`, `delete`, `manage_guardrails`.
- **Owner** (`tlsc-owner`): Everything on the connection except retarget, including granting roles on it. Gives `read`, `edit`, `delete`, `use`, `grant`, `manage_guardrails`, `view_history`.
- **User** (`tlsc-user`): Binds sources to the connection. Gives `read`, `use`.
- **Viewer** (`tlsc-viewer`): Sees the connection and its settings. Gives `read`.

### On a service account

- **Auditor** (`tlsc-auditor`): Sees the service account and reads its history. Gives `read`, `view_history`.
- **Editor** (`tlsc-editor`): Changes or disables the service account and manages its tokens. Gives `read`, `edit`, `manage_tokens`.
- **Owner** (`tlsc-owner`): Everything on the service account, including its tokens and granting roles on it. Gives `read`, `edit`, `delete`, `grant`, `manage_tokens`, `view_history`.
- **Viewer** (`tlsc-viewer`): Sees the service account. Gives `read`.

<!-- end of generated built-in roles -->

The first person to sign up joins the `admins` group, which holds
`tlsc-admin`. Whoever creates a source, a connection or a service account
becomes its `tlsc-owner`.

## What each permission allows

<img src="/_assets/ui/access_control_light.png" alt="The permissions of the built-in Editor role of a source" class="shot-light" />
<img src="/_assets/ui/access_control_dark.png" alt="The permissions of the built-in Editor role of a source" class="shot-dark" />

<!-- generated: permissions -->

### Global

- `global_read_user`: See users.
  - List users and open a user's page
  - Read a user's history in the audit log
  - Pick users when granting a role or giving an override
- `global_create_user`: Invite users.
  - Invite a user: create a local account with a one-time invite code
- `global_edit_user`: Activate and deactivate users.
  - Activate and deactivate a user, when you cover every role the user holds
  - See which service accounts a user's deactivation would leave without an owner
- `global_reset_user`: Reset a user's sign-in (regenerate the invite), which lets one sign in as that user.
  - Issue a new invite code to a local user, which ends their sessions and revokes their tokens; whoever holds the code signs in as that user, so you must cover every role they hold
- `global_read_group`: See groups and their members.
  - List groups, open a group and list its members
  - Read a group's history in the audit log
  - Pick groups when granting a role or giving an override
- `global_create_group`: Create groups.
  - Create a group
- `global_edit_group`: Rename groups.
  - Rename a group
- `global_delete_group`: Delete groups.
  - Delete a group, when you cover every role it holds
  - See which service accounts a group's deletion would leave without an owner
- `global_manage_members_group`: Add members to groups and remove them.
  - Add members to a group and remove them, when you cover every role the group holds
- `grant_global_role`: Grant and revoke global roles, and see global role bindings.
  - See global role bindings, and the global roles of a user or a group
  - Grant and revoke a global role, when you hold every permission it gives
  - See the global roles in the catalogue
- `global_read_role`: See every role and its permissions.
  - See every role of every kind and its permissions
- `global_create_role`: Create custom roles.
  - Create a custom role, with grant on every object of its kind and every permission it gives
- `global_edit_role`: Change custom roles.
  - Change a custom role's name, description and permissions; a permission added or removed must be yours on every object of its kind, and every holder gets the change at once
- `global_delete_role`: Delete custom roles.
  - Delete a custom role and revoke every binding of it, with grant and every permission it gives on every object of its kind
- `view_guardrail_usage`: See the guardrail counters of every connection and source.
  - See the guardrails and the counters in use of every connection and source
  - See every override, of every subject
  - See the system guardrails and their overrides
- `manage_system_guardrails`: Manage the system guardrails and their overrides.
  - See and change the limits on calls to the API and to MCP
  - Create, change and delete the overrides of these limits, and pick who gets them
- `manage_system_settings`: Manage the system settings.
  - See and change who may use MCP
- `use_mcp`: Use MCP when it is open by permission.
  - Use MCP when the system setting opens it by permission; it is checked on the owner of the token, so it is not a token scope
- `view_audit_log`: Read the whole audit log.
  - Read the whole audit log, client addresses and user agents included
  - Read the history of any object
  - Count as view_history on every object when granting or changing roles
- `global_create_source`: Create sources.
  - Create a source on a connection you may use; you become its owner
- `global_read_source`: Read every source.
  - read on every source, current and future
- `global_use_source`: Query every source.
  - use on every source, current and future
- `global_raw_query_source`: Run raw queries on every source.
  - raw_query on every source, current and future
- `global_view_request_diagnostics_source`: See the details of your own requests to every source.
  - view_request_diagnostics on every source, current and future
- `global_edit_source`: Edit every source.
  - edit on every source, current and future
- `global_delete_source`: Delete every source.
  - delete on every source, current and future
- `global_grant_source`: Grant roles on every source.
  - grant on every source, current and future
  - See the source roles in the catalogue
- `global_manage_guardrails_source`: Manage guardrails and overrides of every source.
  - manage_guardrails on every source, current and future
- `global_manage_saved_views_source`: Manage the shared saved views of every source.
  - manage_saved_views on every source, current and future
- `global_create_connection`: Create connections.
  - Create a connection; you become its owner
- `global_read_connection`: Read every connection.
  - read on every connection, current and future
- `global_use_connection`: Bind sources to every connection.
  - use on every connection, current and future
- `global_edit_connection`: Edit every connection.
  - edit on every connection, current and future
- `global_delete_connection`: Delete every connection.
  - delete on every connection, current and future
- `global_grant_connection`: Grant roles on every connection.
  - grant on every connection, current and future
  - See the connection roles in the catalogue
- `global_manage_guardrails_connection`: Manage guardrails and overrides of every connection.
  - manage_guardrails on every connection, current and future
- `global_retarget_connection`: Point every connection at another server with its stored secrets, which is the same as reading them.
  - retarget on every connection, current and future
- `global_create_service_account`: Create service accounts.
  - Create a service account; you become its owner
- `global_read_service_account`: Read every service account.
  - read on every service account, current and future
- `global_edit_service_account`: Edit every service account.
  - edit on every service account, current and future
- `global_delete_service_account`: Delete every service account.
  - delete on every service account, current and future
- `global_grant_service_account`: Grant roles on every service account.
  - grant on every service account, current and future
  - See the service account roles in the catalogue
- `global_manage_tokens_service_account`: Issue and revoke tokens of every service account.
  - manage_tokens on every service account, current and future: act as any of them

### On a source

- `read`: See the source and its settings.
  - See the source in lists and open its page
  - Read its settings, columns and field metadata
  - Read its guardrails and the saved views shared on it
- `use`: Query the source's logs.
  - Query its logs and its histogram
  - See the limits that apply to you on it
- `raw_query`: Run raw queries on the source.
  - Run raw queries on it, where its kind supports them
- `view_request_diagnostics`: See the details of your own requests to the source.
  - See what Telescope sent to the source for your logs and graph: for ClickHouse, the SQL and the query id
- `edit`: Edit the source.
  - Change its settings
- `delete`: Delete the source.
  - Delete it, with its role bindings, guardrails and saved views
- `grant`: Grant roles on the source.
  - See who holds roles on it
  - Grant and revoke roles on it, when you hold every permission of the role here
  - Pick users and groups when granting
- `manage_guardrails`: Manage the source's guardrails and overrides.
  - Change its guardrails
  - Create, change and delete overrides on it, and pick who gets them
- `manage_saved_views`: Manage the source's shared saved views.
  - Create, change and delete the saved views shared on it
- `view_history`: Read the source's history in the audit log.
  - Read its history in the audit log

### On a connection

- `read`: See the connection and its settings.
  - See the connection in lists and open its page
  - Read its settings; secrets are never shown
  - Read its guardrails
- `use`: Bind sources to the connection.
  - Create sources on it and read its databases and tables for them
- `edit`: Edit the connection.
  - Change its settings and secrets; a change of its destination needs the secrets again
  - Test it, with the settings on screen; a changed destination needs the secrets again
- `delete`: Delete the connection.
  - Delete it, when no source uses it
- `grant`: Grant roles on the connection.
  - See who holds roles on it
  - Grant and revoke roles on it, when you hold every permission of the role here
  - Pick users and groups when granting
- `manage_guardrails`: Manage the connection's guardrails and overrides.
  - Change its guardrails
  - Create, change and delete overrides on it, and pick who gets them
- `retarget`: Point the connection at another server with its stored secrets, which is the same as reading them.
  - Change its destination (host, port, ssl, verify, CA certificate, server host name) and keep the stored password and client certificate key, for a save and for a test; each use is recorded in the audit log
- `view_history`: Read the connection's history in the audit log.
  - Read its history in the audit log

### On a service account

- `read`: See the service account.
  - See the service account in lists and open its page
  - See its roles elsewhere and its tokens; secrets are never shown
- `edit`: Edit or disable the service account.
  - Change its description
  - Disable and enable it
- `delete`: Delete the service account.
  - Delete it, with its tokens
- `grant`: Grant roles on the service account.
  - See who holds roles on it, its owners included
  - Grant and revoke roles on it, when you hold every permission of the role here
- `manage_tokens`: Issue and revoke the service account's tokens.
  - Issue and revoke its tokens: act as the account, with all of its access
- `view_history`: Read the service account's history in the audit log.
  - Read its history in the audit log

<!-- end of generated permissions -->

## Which permission an operation needs

<!-- generated: operations -->

### Global

- Activate and deactivate a user, when you cover every role the user holds: `global_edit_user`
- Add members to a group and remove them, when you cover every role the group holds: `global_manage_members_group`
- Change a custom role's name, description and permissions; a permission added or removed must be yours on every object of its kind, and every holder gets the change at once: `global_edit_role`
- Count as view_history on every object when granting or changing roles: `view_audit_log`
- Create a connection; you become its owner: `global_create_connection`
- Create a custom role, with grant on every object of its kind and every permission it gives: `global_create_role`
- Create a group: `global_create_group`
- Create a service account; you become its owner: `global_create_service_account`
- Create a source on a connection you may use; you become its owner: `global_create_source`
- Create, change and delete the overrides of these limits, and pick who gets them: `manage_system_guardrails`
- Delete a custom role and revoke every binding of it, with grant and every permission it gives on every object of its kind: `global_delete_role`
- Delete a group, when you cover every role it holds: `global_delete_group`
- delete on every connection, current and future: `global_delete_connection`
- delete on every service account, current and future: `global_delete_service_account`
- delete on every source, current and future: `global_delete_source`
- edit on every connection, current and future: `global_edit_connection`
- edit on every service account, current and future: `global_edit_service_account`
- edit on every source, current and future: `global_edit_source`
- Grant and revoke a global role, when you hold every permission it gives: `grant_global_role`
- grant on every connection, current and future: `global_grant_connection`
- grant on every service account, current and future: `global_grant_service_account`
- grant on every source, current and future: `global_grant_source`
- Invite a user: create a local account with a one-time invite code: `global_create_user`
- Issue a new invite code to a local user, which ends their sessions and revokes their tokens; whoever holds the code signs in as that user, so you must cover every role they hold: `global_reset_user`
- List groups, open a group and list its members: `global_read_group`
- List users and open a user's page: `global_read_user`
- manage_guardrails on every connection, current and future: `global_manage_guardrails_connection`
- manage_guardrails on every source, current and future: `global_manage_guardrails_source`
- manage_saved_views on every source, current and future: `global_manage_saved_views_source`
- manage_tokens on every service account, current and future: act as any of them: `global_manage_tokens_service_account`
- Pick groups when granting a role or giving an override: `global_read_group`
- Pick users when granting a role or giving an override: `global_read_user`
- raw_query on every source, current and future: `global_raw_query_source`
- Read a group's history in the audit log: `global_read_group`
- Read a user's history in the audit log: `global_read_user`
- read on every connection, current and future: `global_read_connection`
- read on every service account, current and future: `global_read_service_account`
- read on every source, current and future: `global_read_source`
- Read the history of any object: `view_audit_log`
- Read the whole audit log, client addresses and user agents included: `view_audit_log`
- Rename a group: `global_edit_group`
- retarget on every connection, current and future: `global_retarget_connection`
- See and change the limits on calls to the API and to MCP: `manage_system_guardrails`
- See and change who may use MCP: `manage_system_settings`
- See every override, of every subject: `view_guardrail_usage`
- See every role of every kind and its permissions: `global_read_role`
- See global role bindings, and the global roles of a user or a group: `grant_global_role`
- See the connection roles in the catalogue: `global_grant_connection`
- See the global roles in the catalogue: `grant_global_role`
- See the guardrails and the counters in use of every connection and source: `view_guardrail_usage`
- See the service account roles in the catalogue: `global_grant_service_account`
- See the source roles in the catalogue: `global_grant_source`
- See the system guardrails and their overrides: `view_guardrail_usage`
- See which service accounts a group's deletion would leave without an owner: `global_delete_group`
- See which service accounts a user's deactivation would leave without an owner: `global_edit_user`
- Use MCP when the system setting opens it by permission; it is checked on the owner of the token, so it is not a token scope: `use_mcp`
- use on every connection, current and future: `global_use_connection`
- use on every source, current and future: `global_use_source`
- view_request_diagnostics on every source, current and future: `global_view_request_diagnostics_source`

### On a source

- Change its guardrails: `manage_guardrails`
- Change its settings: `edit`
- Create, change and delete overrides on it, and pick who gets them: `manage_guardrails`
- Create, change and delete the saved views shared on it: `manage_saved_views`
- Delete it, with its role bindings, guardrails and saved views: `delete`
- Grant and revoke roles on it, when you hold every permission of the role here: `grant`
- Pick users and groups when granting: `grant`
- Query its logs and its histogram: `use`
- Read its guardrails and the saved views shared on it: `read`
- Read its history in the audit log: `view_history`
- Read its settings, columns and field metadata: `read`
- Run raw queries on it, where its kind supports them: `raw_query`
- See the limits that apply to you on it: `use`
- See the source in lists and open its page: `read`
- See what Telescope sent to the source for your logs and graph: for ClickHouse, the SQL and the query id: `view_request_diagnostics`
- See who holds roles on it: `grant`

### On a connection

- Change its destination (host, port, ssl, verify, CA certificate, server host name) and keep the stored password and client certificate key, for a save and for a test; each use is recorded in the audit log: `retarget`
- Change its guardrails: `manage_guardrails`
- Change its settings and secrets; a change of its destination needs the secrets again: `edit`
- Create sources on it and read its databases and tables for them: `use`
- Create, change and delete overrides on it, and pick who gets them: `manage_guardrails`
- Delete it, when no source uses it: `delete`
- Grant and revoke roles on it, when you hold every permission of the role here: `grant`
- Pick users and groups when granting: `grant`
- Read its guardrails: `read`
- Read its history in the audit log: `view_history`
- Read its settings; secrets are never shown: `read`
- See the connection in lists and open its page: `read`
- See who holds roles on it: `grant`
- Test it, with the settings on screen; a changed destination needs the secrets again: `edit`

### On a service account

- Change its description: `edit`
- Delete it, with its tokens: `delete`
- Disable and enable it: `edit`
- Grant and revoke roles on it, when you hold every permission of the role here: `grant`
- Issue and revoke its tokens: act as the account, with all of its access: `manage_tokens`
- Read its history in the audit log: `view_history`
- See its roles elsewhere and its tokens; secrets are never shown: `read`
- See the service account in lists and open its page: `read`
- See who holds roles on it, its owners included: `grant`

<!-- end of generated operations -->

One operation takes either of two permissions: the short lists of people and
groups that fill a grant or override dialog. They open with
`global_read_user` (people) and `global_read_group` (groups), or with `grant` on
any source, connection or service account, or with `manage_guardrails` on any
source or connection. `grant_global_role`, `global_manage_members_group` and
`global_reset_user` do not open them on their own: whoever holds them also
needs `global_read_user` and, for groups, `global_read_group`.

## Custom roles

A custom role is made from the permissions of one kind, under **Identity &
access → Roles**, or through `RoleService` in the [API](/api). It has:

- a **kind**, fixed at creation;
- a **slug**, its address: lowercase letters, digits and hyphens, starting with
  a letter, up to 63 characters, built from the name when left empty, never
  starting with `tlsc-`, and never changing. Bindings, the API and the audit
  log name the role by it;
- a **name** for people, unique among roles of its kind, up to 64 characters;
- an optional **description**, up to 512 characters;
- its **permissions**, from the catalogue of its kind.

A role gives at least one permission. A role on an object always gives `read`,
and `raw_query` comes only with `use`. A kind holds at most 200 custom roles.

**Who may make and change them.** Creating, changing or deleting a custom role
needs all three of:

1. the operation's own permission: `global_create_role`, `global_edit_role` or
   `global_delete_role`;
2. `grant` on every object of the kind, that is, globally:
   `global_grant_source`, `global_grant_connection`,
   `global_grant_service_account`, or `grant_global_role` for a global role;
3. globally, every permission the operation touches: all of the role's to
   create or delete it, the ones added and the ones removed to change it.
   `view_history` has no global form; `view_audit_log` stands for it.

A change reaches every holder of the role at once. Whoever grants a custom role
accepts its later changes: the rule below is checked when access is handed out,
not kept as a ceiling afterwards. Deleting a role revokes every binding of it,
and the audit log records each revocation. The audit log records `role.create`,
`role.update` and `role.delete` with what changed; reading it needs
`view_audit_log`.

**Who sees roles.** `global_read_role` sees every role. `grant_global_role` sees
the global ones. `grant` on any object of a kind, or globally, shows that
kind's roles. Every signed-in user can read the catalogue of permissions.

**Across versions.** A permission a new version adds does not join existing
custom roles; the release notes list the new ones. A permission a custom role
holds that the running version does not know, which happens only around an
upgrade or a downgrade, gives nothing, is marked as unknown in the interface,
and stops everyone from changing the role or its holders until the versions
agree again.

## Nobody hands out more than they hold

Telescope checks every change to who holds what against the person making it:

- **Granting or revoking a role** on an object needs `grant` there and every
  permission of the role there. A global role needs `grant_global_role` and
  every permission of the role globally. The same goes for a group as the
  recipient.
- **Adding a member to a group, removing one, or deleting the group** needs its
  own permission and every permission of every role the group holds, wherever
  it holds it.
- **Activating, deactivating, or resetting the sign-in of a user** needs its
  own permission and every permission of every role the user holds, their
  groups' roles and roles on service accounts included. Nobody changes their
  own account this way.

The person is measured through the credentials they act with: a scoped token
narrows them, an admin's too. The person or group on the other end is measured
as it is, without its tokens. A role or a permission unknown to the running
version, on the other end, refuses the change for everyone.

Outside the rule: the creator of a source, a connection or a service account
becomes its owner; the commands run on the server host
(`telescope user grant-admin`, `set-password`, `deactivate`) check nothing; and
an object's own life (deleting a source, disabling a service account) is
governed by its own permissions.

A refusal is `PERMISSION_DENIED` with the reason `EXCEEDS_CALLER_ACCESS` in the
API, and the same text in the interface. It names the role, the object and the
missing permissions only where the refused person may grant roles; elsewhere it
says only that more is missing. The audit log keeps the full reason, under
`not_covered`.

### What the rule does not promise

- It is a check at the moment of the change, not a lasting ceiling. A role
  granted within the rule can later grow: its author changes it, or a new
  Telescope version widens a built-in role.
- There is no way around it: nobody can grant a role whose permissions they do
  not hold, so "access is handed out by someone who cannot read the data" and
  "one person composes roles, another hands them out" are not supported.
- There is no separate permission to contain an incident. Whoever covers the
  account contains it, in practice an admin.

## What to know before granting

- **`use` is not a confidentiality boundary on its own.** `edit` on a
  connection and creating objects both lead to data: an editor runs queries with
  the connection's account, and the creator of a source becomes its owner.
  Whoever may edit a connection is trusted with the access it gives.
- **Editing a connection does not hand over its credentials.** On ClickHouse
  and StarRocks, a change of the destination (`host`, `port`, `ssl`, `verify`,
  the CA certificate or the server host name) needs the password and the client
  certificate key again, both to save and to test. Only who knows them can send
  them somewhere else. `retarget` lifts this: its holder moves the connection
  and the stored secrets go along, which is the same as reading them. Only the
  built-in `tlsc-admin` has it, as `global_retarget_connection`, and every use
  is recorded as a `connection.retarget` event. On Kubernetes in kubeconfig
  mode the kubeconfig runs as the server process: an `exec` plugin may run
  commands and read the server's files. In in-cluster mode the connection has
  the rights of the server pod. A switch into either mode needs
  `global_create_connection`, not only `edit`. See
  [Security model](/concepts/security).
- **Editing a ClickHouse or StarRocks source is writing SQL.** The source's
  `settings` value is appended to every generated query, so `edit` on a source
  reaches as far as `raw_query`. Put the real boundary in the database: give the
  connection an account with only the reads it needs.
- **A token scope keeps automation to the objects and permissions it names**,
  including away from the owner role its creator gets automatically. A promise
  of "no access to data" also needs connection `edit` and the right to issue
  tokens, other accounts' (`manage_tokens`) and one's own
  (`manage_own_tokens`), kept out of the scope. A new token is measured against
  its owner's permissions, not against the token that issues it: a narrow token
  with `manage_own_tokens` can issue a full one.
- **Resetting a sign-in is signing in as that account.** Whoever holds the new
  invite code opens the account's personal saved views and history, gets every
  role it later receives, and acts under its name in the audit log.
- **A service account's tokens outlive the role that issued them.** Revoking the
  last `manage_tokens` stops new tokens, but leaves the ones already issued,
  and any issued through them further down a chain (a token of account A that
  issued a token of account B). To close the access, revoke every token along
  the chain and remove the remaining ways to issue. The audit log records each
  issue under the account that made it; follow the chain step by step.

## Recovery

- **The last admin is gone.** `telescope user grant-admin <username>` on the
  server host adds the user to the `admins` group.
- **Nobody can change an account** because it holds a role or a permission the
  running version does not know. Bring the server to a version that knows it;
  in an emergency, `telescope user deactivate <username>` on the server host
  disables the account. A deactivated account can neither sign in nor use its
  tokens.

## Related

- [Authentication & authorization](/concepts/auth) – How people and tokens sign in
- [Service accounts and API tokens](/concepts/service-accounts) – Accounts for automation, and token scopes
- [Users and access](/ui/users) – The screens that manage users, groups, roles and grants
- [Audit log](/concepts/audit-log) – Who changed what, refusals included
