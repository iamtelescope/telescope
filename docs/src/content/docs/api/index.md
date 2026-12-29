---
title: Public API
description: The gRPC API for automation - where it listens, how to authenticate, and where its contract lives.
---

Telescope's API for scripts, CI and tools such as a Terraform provider is
**gRPC** on its own port. The web UI talks to the server over a separate,
internal HTTP API that has no compatibility guarantees; build on this one
instead.

## Where it listens

`grpc.addr` in the [configuration](/setup/config#grpc), `:9900` by default. An
empty address turns the API off.

The port speaks plaintext HTTP/2 unless `grpc.tls.cert_file` and
`grpc.tls.key_file` are set. Put TLS in front of it - at an ingress, a load
balancer, or with those two options - before exposing it beyond the host.

## Authentication

Every call carries an [API token](/concepts/service-accounts) as metadata:

```
authorization: Bearer tlsc_...
```

A call made with a token can do what the token's owner can do, narrowed to the
token's scope.

The access token of a `telescopectl` sign-in works too. The program gets it
from the [OAuth server](/setup/config#oauth) of Telescope, for
the gRPC resource `<public_base_url>/grpc`, and the metadata at
`/.well-known/oauth-protected-resource/grpc` names the gRPC address in
`telescope_grpc_url`. This needs `grpc.public_url`; see
[grpc](/setup/config#grpc). Such a token works on the gRPC API only, and a
token of an MCP client does not work on it. A missing, malformed, expired or unknown token, or one whose
owner is disabled, gets `UNAUTHENTICATED`.

Two services need no token: the standard health check
(`grpc.health.v1.Health`) and server reflection, which lets tools discover the
API without a copy of the contract.

## Trying it

With [grpcurl](https://github.com/fullstorydev/grpcurl):

```sh
grpcurl -plaintext localhost:9900 list

grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  localhost:9900 telescope.v1.IdentityService/WhoAmi
```

## Services

| Service                 | Methods                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `IdentityService`       | `WhoAmi`, `GetVersion`                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `ConnectionService`     | `ListConnections`, `GetConnection`, `CreateConnection`, `UpdateConnection`, `DeleteConnection`, `TestConnection`, `ListConnectionDatabases`, `ListConnectionTables`, `GetConnectionTable`, `GetConnectionStatus`                                                                                                                                                                                                                                                                       |
| `SourceService`         | `ListSources`, `GetSource`, `CreateSource`, `UpdateSource`, `DeleteSource`, `GetSourceStatus`, `GetKubernetesMetadataStatus`                                                                                                                                                                                                                                                                                                                                                           |
| `SavedViewService`      | `ListSavedViews`, `GetSavedView`, `CreateSavedView`, `UpdateSavedView`, `DeleteSavedView`                                                                                                                                                                                                                                                                                                                                                                                              |
| `QueryService`          | `QueryLogs`, `QueryHistogram`, `QueryFacets`, `QueryColumnKeys`, `QueryScopeValues`, `QueryKubernetesScope`, `QueryKubernetesStreams`, `QueryDockerContainers`, `QueryColumnValues`, `ValidateQuery`, `TailLogs`                                                                                                                                                                                                                                                                       |
| `AccessService`         | `ListRoleBindings`, `GrantRole`, `RevokeRole`, `SetRoleBindings`, `SetRoleBindingManager`, `ListGrantableRoles`, `ListSubjects`                                                                                                                                                                                                                                                                                                                                                        |
| `RoleService`           | `ListRoles`, `GetRole`, `CreateRole`, `UpdateRole`, `DeleteRole`, `ListPermissions`                                                                                                                                                                                                                                                                                                                                                                                                    |
| `UserService`           | `ListUsers`, `GetUser`, `CreateUser`, `SetUserActive`, `SetUserManager`, `RegenerateInvite`                                                                                                                                                                                                                                                                                                                                                                                            |
| `GroupService`          | `ListGroups`, `GetGroup`, `CreateGroup`, `UpdateGroup`, `DeleteGroup`, `ListGroupMembers`, `AddGroupMembers`, `RemoveGroupMembers`, `SetGroupMembers`                                                                                                                                                                                                                                                                                                                                  |
| `ServiceAccountService` | `ListServiceAccounts`, `GetServiceAccount`, `CreateServiceAccount`, `UpdateServiceAccount`, `DeleteServiceAccount`, `ListServiceAccountTokens`, `CreateServiceAccountToken`, `DeleteServiceAccountToken`, `GetOrphanedServiceAccounts`                                                                                                                                                                                                                                                 |
| `TokenService`          | `ListTokens`, `CreateToken`, `DeleteToken`, `ListTokenPermissions`                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `GuardrailService`      | `GetGuardrails`, `GetDefaultGuardrails`, `UpdateGuardrails`, `ListGuardrails`, `ListGuardrailUsage`, `GetQuota`, `ListGuardrailOverrides`, `GetGuardrailOverride`, `CreateGuardrailOverride`, `UpdateGuardrailOverride`, `DeleteGuardrailOverride`, `GetSystemGuardrails`, `UpdateSystemGuardrails`, `ListSystemGuardrailOverrides`, `GetSystemGuardrailOverride`, `CreateSystemGuardrailOverride`, `UpdateSystemGuardrailOverride`, `DeleteSystemGuardrailOverride`, `GetSystemQuota` |
| `SystemSettingsService` | `GetSystemSettings`, `UpdateSystemSettings`                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `OAuthGrantService`     | `ListOAuthGrants`, `GetOAuthGrant`, `UpdateOAuthGrant`, `DeleteOAuthGrant`                                                                                                                                                                                                                                                                                                                                                                                                             |
| `AuditService`          | `ListAuditEvents`, `GetAuditFilterSchema`                                                                                                                                                                                                                                                                                                                                                                                                                                              |

Every object is addressed by its `slug`, which is set on create (or built from
`name` when left empty) and never changes. `uid` is a system identifier that a
deleted and re-created object does not keep.

An object the caller cannot read answers `NOT_FOUND` to every method, exactly
as if it did not exist - the message reads "not found or you have no
permission to read it". The one exception is `Create`: a taken slug is
`ALREADY_EXISTS` even when the caller cannot see the object that holds it.
`PERMISSION_DENIED` means the caller can see the object but may not do
this to it, or lacks a global permission such as `global_create_connection`.

A connection, a source, a saved view and a service account carry
`permissions`: what the caller may do with it, as the names of the
permissions it holds there, sorted. It is output only, and a client uses it to
show or hide an action without trying it first.

### Connections

The settings of a connection are one typed branch of `config` -
`clickhouse`, `starrocks`, `docker` or `kubernetes` - and the branch chosen on
create is the connection's kind for good. A Kubernetes connection has one
auth branch: `credentials`, `kubeconfig` or `in_cluster` (an empty message: the
cluster the server runs in, with the token of its pod).

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "connection": {
    "slug": "prod-clickhouse",
    "name": "Production ClickHouse",
    "clickhouse": {
      "host": "clickhouse.internal", "port": 8443, "user": "reader",
      "ssl": true, "verify": true, "password": "..."
    }
  }
}' localhost:9900 telescope.v1.ConnectionService/CreateConnection

grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"slug": "prod-clickhouse"}' \
  localhost:9900 telescope.v1.ConnectionService/TestConnection
```

`ssl` and `verify` must be set explicitly: leaving `verify` out never means
"do not verify the certificate".

**Credentials are write-only.** `password`, `client_cert_key`, `token`,
`client_key_data` and the kubeconfig `content` are accepted but never
returned; a response carries `password_set`, `client_cert_key_set`,
`token_set`, `client_key_data_set` and `content_set` instead, and
`secret_states` gives each set secret an opaque `revision` and its
`change_time`. A new value gets a new revision; the same value sent again keeps
it. `kubeconfig_hash` is deprecated and always empty.

`TestConnection` connects to the data source and saves nothing. What it tests
depends on the fields set:

- `slug` alone: the stored settings. Needs `edit` on the connection.
- `slug` and `connection`: the fields of `connection` over the stored
  settings, with the stored secrets where `connection` sends none. The rules
  of `UpdateConnection` apply: a new address needs the secrets again unless
  the caller has `retarget`, and the kind cannot change. Needs `edit` on the
  connection.
- `connection` alone: a draft, with the secrets in the request. Needs the
  global `global_create_connection` permission, as creating it does.

A response means the data source answered. For a Kubernetes connection it
names the contexts the connection's filter keeps, in `matched_contexts`, out
of `total_contexts`. When the data source does not answer, the call fails with
`FAILED_PRECONDITION`, reason `CONNECTION_TEST_FAILED`, and the data source's
error as the message. A secret of the request never comes back in a response
or an error.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "slug": "prod-clickhouse",
  "connection": {"clickhouse": {"host": "clickhouse-2.internal", "port": 8443,
    "user": "reader", "ssl": true, "verify": true, "password": "..."}}
}' localhost:9900 telescope.v1.ConnectionService/TestConnection
```

`GetConnectionStatus` and `SourceService.GetSourceStatus` show the state on
the replica that answers: the pool of connections to the data source, the
queries running now, and blocks of what the data source says about itself.
They need `edit` on the connection or the source. Each block and each chart in
a block has a `key` that does not change between versions; its `title` and
the `label` and `value` of its items are text for people, and can change. A
value missing from a chart series is `NaN`. A kind of connection with no
status is `FAILED_PRECONDITION`.

A ClickHouse or StarRocks connection can also be looked into before a source is
made on it. `ListConnectionDatabases` lists its databases (StarRocks: of the
`catalog`, `default_catalog` when empty), `ListConnectionTables` the tables of
one `database`, and `GetConnectionTable` the columns of one `table`, in the
shape a source takes them, with the column comment as `description`. All three need `use` on the connection, the
permission that binds a source to it, and read through the connection's own
user: what that user cannot see is not listed. ClickHouse has no catalogs, and a
Docker or Kubernetes connection has no databases at all; both are
`INVALID_ARGUMENT`. When the data source fails, the call fails with
`UNAVAILABLE`, reason `DATA_SOURCE_ERROR`.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"connection": "prod-clickhouse", "database": "logs", "filter": "name ~ \"^app_\""}' \
  localhost:9900 telescope.v1.ConnectionService/ListConnectionTables
```

### Sources

A source names its connection by slug and has a `config` branch of the same
kind as the connection. What is set in the branch depends on the kind:

- **ClickHouse and StarRocks** read a table you describe: the branch carries
  the table, its `columns`, `time_column`, optional `date_column` and
  `severity_column`, and `default_chosen_columns` - all set by the client.
- **Docker and Kubernetes** have fixed columns, the same for every source of
  that kind, with `time` as the time column. The branch has no columns to set;
  it carries `default_chosen_columns` (optional, with a default per kind),
  `severity_rules`, and `column_descriptions`: the description of each column
  by its name. Every column has a short default description; one you leave out
  or send empty gets it back. With `docker.column_descriptions` or
  `kubernetes.column_descriptions` in the update mask, the map you send replaces the stored one; a response always names
  every column.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": {
    "slug": "app-logs",
    "name": "Application logs",
    "connection": "prod-clickhouse",
    "clickhouse": {
      "database": "logs",
      "table": "app",
      "columns": [
        {"name": "ts", "type": "DateTime64(3)"},
        {"name": "body", "type": "String"}
      ],
      "time_column": "ts",
      "default_chosen_columns": ["ts", "body"]
    }
  }
}' localhost:9900 telescope.v1.SourceService/CreateSource

grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": {"name": "Containers", "connection": "local-docker", "docker": {}}
}' localhost:9900 telescope.v1.SourceService/CreateSource
```

`Source.columns` is output only: the columns a source works with, whatever its
kind - for ClickHouse and StarRocks the ones set in the branch, for Docker and
Kubernetes the fixed ones.

A ClickHouse or StarRocks source can have more. The fields are the same in
both branches; here they are in `clickhouse`:

- `type`: `SOURCE_TYPE_LOGS` (the default) or `SOURCE_TYPE_GENERIC`, a table
  that only holds values for the [scope](/concepts/source#scope) of other
  sources. It needs no `time_column`, and `QueryService` refuses to read it
  with `FAILED_PRECONDITION`. The type never changes.
- `clickhouse.scope`: the columns that choose what part of the table is read.
  The values of a field come from a `list`, from a `source` (a generic source
  and its `column`, with an optional `filter` and `letter_case`), or from
  neither: then any value is taken. With `letter_case`, `QueryScopeValues`
  returns the values already in that case. A read refuses a value that is not
  in a `list`, unless the field has `allow_other_values`. It does not compare
  a value with a `source`.
- `clickhouse.order_by`: the `ORDER BY` expression of the queries that read
  the rows, for a table whose sorting key is not the time column alone. It
  must give the newest rows first: see the
  [warning](/ui/source/clickhouse#step-3-settings).
- `clickhouse.graph_window` and `clickhouse.graph_parallel_queries`: how the
  explorer [splits its graph](/ui/explorer#a-long-time-range). They do not
  change `QueryHistogram`.

Every kind has `row_filter`, a condition that is added to every read of the
source: `clickhouse.row_filter` and `starrocks.row_filter` are SQL,
`docker.row_filter` and `kubernetes.row_filter` are FlyQL. A condition that does
not work is refused with `INVALID_ARGUMENT` on that field; for SQL the server
tries it on the table. See [Row filter](/concepts/source#row-filter).

The `scope` of a table looks like this:

```json
"scope": [
  {"column": "level", "list": {"values": ["info", "error"]}},
  {
    "column": "region",
    "required": true,
    "source": {"source": "log-filters", "column": "value", "filter": "key = 'region'"}
  }
]
```

Creating a source needs the global `global_create_source` permission and `use`
on the connection. In a response, `connection` is empty when the caller cannot
read that connection.

`GetKubernetesMetadataStatus` shows how far the server has got collecting the
pods of a Kubernetes source: the scope, the streams and the keys of `labels`
and `annotations` come from what it has collected. It counts the clusters that
are ready, pending and failed, names up to 20 of each, and says if the
collector runs (`KUBERNETES_COLLECTOR_STATE_RUNNING`), stopped reporting
(`..._STALE`) or is not there (`..._ABSENT`). It needs `read` on the source; a
source of another kind is `FAILED_PRECONDITION`.

### Access

Access is a role held by a subject on a resource:

- the **resource** is `{kind, name}`: `RESOURCE_KIND_GLOBAL` (the whole
  server: global roles, no name), or a source, a connection or a service
  account named by its slug;
- the **subject** is `{kind, name}`: a user by username, a group by slug, or a
  service account by slug;
- the **role** is a role's slug from the catalog of that kind of resource -
  see `RoleService`. Built-in roles start with `tlsc-`.

`AccessService` is the one place where roles are read and changed, for every
kind of resource:

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "resource": {"kind": "RESOURCE_KIND_SOURCE", "name": "app-logs"},
  "subject": {"kind": "SUBJECT_KIND_GROUP", "name": "sre"},
  "role": "tlsc-viewer"
}' localhost:9900 telescope.v1.AccessService/GrantRole

grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "resource": {"kind": "RESOURCE_KIND_GLOBAL"},
  "subject": {"kind": "SUBJECT_KIND_SERVICE_ACCOUNT", "name": "deploy-bot"},
  "role": "tlsc-connection-manager"
}' localhost:9900 telescope.v1.AccessService/GrantRole
```

A request says what the state should be, so a retry is always safe:
granting a role the subject already holds returns the existing binding with
its original `create_time` and `uid`, and revoking a role it does not hold is
`OK`.

Each grant has its own `uid`; a role revoked and granted again gets a new one.
A tool that must not take over a grant somebody else made sends
`require_new`: then a role the subject already holds is `ALREADY_EXISTS` with
the reason `ALREADY_EXISTS`, and nothing changes. `RevokeRole` with `uid`
revokes only that grant: when the role was revoked and granted again since,
the new grant stays.

`SetRoleBindings` makes the bindings of one resource exactly the list in the
request, at most 10000: it grants what is missing and revokes the rest, in one
transaction. Each change needs what `GrantRole` or `RevokeRole` needs.
`ListRoleBindings` returns the `revision` of the whole list; send it back, and
if the list changed meanwhile, the call is `ABORTED` with the reason
`REVISION_MISMATCH` and nothing changes. A list read in pages has a `revision`
on every page: send the one of the first page, so that a change between two
pages is noticed. With `validate_only` the response
says what would be granted and revoked, and nothing changes. A list that would
take away the caller's own right to change it is `FAILED_PRECONDITION` with
the reason `LOSES_ACCESS`.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "resource": {"kind": "RESOURCE_KIND_SOURCE", "name": "app-logs"},
  "role_bindings": [
    {"subject": {"kind": "SUBJECT_KIND_GROUP", "name": "sre"}, "role": "tlsc-viewer"}
  ],
  "revision": "...",
  "validate_only": true
}' localhost:9900 telescope.v1.AccessService/SetRoleBindings
```

Granting or revoking a role needs every permission the role gives, on the
resource or, for a global role, globally: nobody hands out more than they hold.
A refusal is `PERMISSION_DENIED` with the reason `EXCEEDS_CALLER_ACCESS`, and
`ErrorInfo.metadata` names the `role` and its `missing_permissions`. See
[Roles and permissions](/concepts/roles#nobody-hands-out-more-than-they-hold).

`ListRoleBindings` lists every binding on one resource. `subject_kind` narrows
it to one kind of subject, `subject` to one subject - "the global roles of
`deploy-bot`" is `{"resource": {"kind": "RESOURCE_KIND_GLOBAL"}, "subject":
{...}}`. Reading and changing the bindings of a resource needs `grant` on it;
for the global resource, the global `grant_global_role` permission.

Leave `resource` out and keep `subject` to see everything one subject holds:
its roles on every resource where you have `grant`, and its global roles when
you have `grant_global_role`. Roles on resources you may not grant on are left out
rather than refused.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "subject": {"kind": "SUBJECT_KIND_SERVICE_ACCOUNT", "name": "deploy-bot"}
}' localhost:9900 telescope.v1.AccessService/ListRoleBindings
```

`ListGrantableRoles` lists the roles of one resource and, for each, the
permissions the caller does not hold there: `grantable` is true when there are
none. It needs what `ListRoleBindings` needs. The list is by `role`, and takes
a [filter](/api/filters#listgrantableroles):

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "resource": {"kind": "RESOURCE_KIND_SOURCE", "name": "app-logs"},
  "filter": "grantable = true"
}' localhost:9900 telescope.v1.AccessService/ListGrantableRoles
```

`ListSubjects` lists the users, groups or service accounts to pick for a grant
or a guardrail override, by name only: `subject` and `display_name`. It needs
`global_read_user` (users and service accounts) or `global_read_group`
(groups), or else `grant` on at least one source, connection or service
account, or `manage_guardrails` on at least one source or connection. `kind` is required. The list is by `subject.name`, and
takes a [filter](/api/filters#listsubjects):

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "kind": "SUBJECT_KIND_GROUP",
  "filter": "display_name ~ \"^SRE\""
}' localhost:9900 telescope.v1.AccessService/ListSubjects
```

### Users, groups and roles

Each method of `UserService` and `GroupService` needs its own global
permission: `global_read_user` to read users, `global_create_user` to invite,
`global_edit_user` to activate and deactivate, `global_reset_user` to issue a
new invite; `global_read_group`, `global_create_group`, `global_edit_group`,
`global_delete_group` and `global_manage_members_group` for groups. Changing a
user, a group's members or deleting a group also needs every permission the
user or the group holds through its roles. Each method's comment in the proto
names its permission; [Roles and permissions](/concepts/roles) has them all.

`UserService` manages people; service accounts are not users here. Users are
never deleted, only deactivated with `SetUserActive`. `CreateUser` makes a
local user with a one-time invite code, and the code is in the response, in
`invite.code`. It is shown this once: `GetUser` and `ListUsers` show when the
invite expires, never the code. `RegenerateInvite` issues a new code the same
way. `SetUserActive` and `RegenerateInvite` take the user's `etag`; a sign-in
does not change it. `CreateUser` with `active` false makes a user who cannot
sign in, or use the invite code, until `SetUserActive` activates them.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"user": {"username": "carol", "first_name": "Carol"}}' \
  localhost:9900 telescope.v1.UserService/CreateUser
```

`GroupService` manages groups of users and service accounts; groups do not
nest. `AddGroupMembers` and `RemoveGroupMembers` take a list of subjects and
are all or nothing: when one member is not valid, nothing changes. Adding a
member who is already in the group changes nothing, or, with `require_new`,
is `ALREADY_EXISTS`. Each membership has its own `uid`, and
`RemoveGroupMembers` with `uids` removes only those memberships.
`SetGroupMembers` makes the members exactly the list, with a `revision` and
`validate_only` as `SetRoleBindings` has. It needs `global_read_group` as well
as `global_manage_members_group`, also with `validate_only`: the response names
the members. A list that takes away the caller's right to change the group,
including a role the caller holds through it, is `LOSES_ACCESS`. A group whose
members come from the `group_mapping` of an OIDC provider has `oidc_managed`:
the provider sets at every sign-in which of its users are in it. So
`AddGroupMembers` and `RemoveGroupMembers` refuse the users of that provider
with the reason `OIDC_MANAGED_GROUP`, and take service accounts, local users
and users of other providers as usual. `SetGroupMembers` refuses the whole
group with the same reason. A `default_group` is not refused, but a user of its provider
who is removed from it joins it again at the next sign-in. The groups of one user are `ListGroups` with `member`. A
group's roles are in `AccessService`.

`RoleService` is the catalog of roles: for each kind of resource, the built-in
roles and the custom ones, each addressed by `kind` and `slug`, with its name,
description, permissions and `binding_count`. `CreateRole`, `UpdateRole` (with
`update_mask`; `permissions` are sent whole) and `DeleteRole` make and change
custom roles; a built-in role is `FAILED_PRECONDITION` with the reason
`BUILTIN_ROLE`. `ListPermissions`, open to every signed-in caller, lists what a
role can give, with the operations each permission allows. Who may see and
change which roles is in [Roles and permissions](/concepts/roles#custom-roles).

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{"role": {
  "kind": "RESOURCE_KIND_SOURCE", "name": "Log readers",
  "permissions": ["read", "use"]
}}' localhost:9900 telescope.v1.RoleService/CreateRole
```

### Saved views

`SavedViewService` manages the saved views of a source: the same fields the
explorer saves, so a script can set up views for people to open in the UI.
Every call names the source in `source`; the view slug is built by the server
from the name on create. `start` and `end` take `now`, `now-15m` (units `d`,
`h`, `m`, `s`) or a time in RFC 3339. `columns` is one string in FlyQL
columns syntax, as in the explorer. The server checks `query`, `columns` and
`graph_group_column` against the source's columns, as
[`ValidateQuery`](#checking-a-query) does, and refuses a view that does not fit
the source. An update checks only the expressions it changes, so a view that
an older version of the source fits can still be renamed. Fields left empty
take the explorer's defaults. A personal view belongs to its creator, who alone changes it; a view
of the source (`SAVED_VIEW_SCOPE_SOURCE`) needs `manage_saved_views` on the source. To set
or change `raw_query`, the caller needs `raw_query` on the source.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "saved_view": {
    "name": "Errors",
    "scope": "SAVED_VIEW_SCOPE_SOURCE",
    "columns": "time, body",
    "query": "level='error'",
    "start": "now-1h"
  }
}' localhost:9900 telescope.v1.SavedViewService/CreateSavedView
```

### Reading logs

`QueryService.QueryLogs` reads the rows of a source, newest first. Say what to
read in one of two ways:

- `query`: a FlyQL `query`, a `raw_query`, the `columns` expression and the
  `context_columns`, the same fields a saved view keeps. Without `columns`,
  the source's default columns are used, as in the explorer.
- `saved_view`: the slug of a saved view of the source. Its columns, query,
  raw query, context columns and time range are used.

`context_columns` choose what part of the source is read. A Docker source has
`container`: names of containers separated by commas. A Kubernetes source has
`scope`, paths `context:namespace:workload:container` separated by commas with
`*` for any value, and `containers_flyql_filter`;
[`QueryKubernetesScope`](#scope-of-a-kubernetes-source) lists the paths. A ClickHouse source has its
scope fields, by column, with the values separated by commas: a read without a
`required` one is refused. In such a value, write a comma as `\,` and a
backslash as `\\`. [`QueryScopeValues`](#values-of-a-scope-field) lists
the values. A name the source does not
have is refused with `INVALID_ARGUMENT` on `context_columns`, and so is a
scope path that does not have four parts.

The time range is `start` (included) to `end` (not included), each `now`,
`now-15m` (units `d`, `h`, `m`, `s`) or an RFC 3339 time. Left empty, they are
the saved view's, or `now-5m` to `now`. `start` must be before `end`, and both
must be between 1970-01-01 and 2262-01-01; anything else is `INVALID_ARGUMENT`
on `start` or `end`. A saved view's own times are held to the same bounds: one
outside them cannot be saved, and one saved before the bounds existed is
refused the same way when it runs.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "query": {"columns": "time, level, body|firstline as line", "query": "level='error'"},
  "start": "now-1h",
  "page_size": 500
}' localhost:9900 telescope.v1.QueryService/QueryLogs
```

The response has the `columns` - each with its `name` (the alias, when the
expression gives one), a `type` and the column's `source_type` - and the
`rows`. A row has its `log_time` and one `Value` per column. A `Value` carries
its own kind: `string_value`, `int_value`, `uint_value` (a whole `UInt64`),
`double_value`, `bool_value`, `time_value`, `bytes_value`, `list_value`,
`map_value` or `null_value`. The column `type` is the kind the source's schema
promises; it is `VALUE_TYPE_UNSPECIFIED` for a key inside a JSON column and
whenever the server cannot know, so look at each value's kind then. Bytes that are
not valid UTF-8 - in a string, a map key or a histogram group - come as
U+FFFD (`�`), as in the web interface. When two keys of one map meet after
that, the key that was valid keeps its name and the others take `�#2`,
`�#3`, ... (in sorted order), so no value is lost.

Column transformers (`firstline`, `split`, `json`, ...) are applied by the
server, so a column comes back as the expression asks for it. Renderers
(`highlight`, `href`) are for the browser and are not applied. One
difference from the explorer: `fmt` and `format` leave SQL as it is.

#### Pages

Pages work as in [lists](#lists): send the same request again with
`page_token` set to the last `next_page_token`. On top of that:

- **The rows end only when `next_page_token` is empty.** A page shorter than
  `page_size`, or an empty one, that comes with a token is not the end.
- **A page never splits a timestamp.** All rows with the same time are in one
  page, so a page can hold a few rows more than `page_size`. A page also stops
  at about 3.5 MB - counted as sent, with the replaced bytes, the final key
  names, the column names and the warnings - and never goes above 10 000
  rows, so it fits the 4 MiB that gRPC clients receive by default.
- **`columns` is at most 16 KiB.** A longer list is `INVALID_ARGUMENT` on
  `query.columns`. Should a page still come out over 4 MiB, the server
  answers `RESOURCE_EXHAUSTED` with a message, instead of sending what the
  client would refuse; ask for a smaller `page_size` or fewer columns.
- **No row twice.** Each page reads the part of the window older than the
  last one, so pages never overlap.
- **The window is fixed on the first page.** A relative range (`now-1h`) is
  worked out then and kept in the token, so rows newer than the window never
  appear while you page.
- **Late rows are not held back.** Each page reads the data source as it is
  at that moment; Telescope keeps no snapshot. A row written after the first
  page with a time inside the window appears on a later page if its time is
  in the part not yet read, and is missed if it is in the part already read.
  For a complete picture of a window that may still be receiving rows, run
  the query again once they have arrived.
- A token with other parameters is `INVALID_ARGUMENT`; `page_size` may change
  between pages. If the saved view changed after the first page, the call is
  `ABORTED`: start again without `page_token`.

Docker and Kubernetes sources read the whole time range again for every page,
so for them a narrow range is much cheaper than many pages.

#### Warnings

`warnings` lists why the rows of a page may be incomplete. None means they are
complete.

| Code                                      | What happened                                                                                                |
| ----------------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| `QUERY_WARNING_CODE_STREAMS_FAILED`       | Some Docker containers or Kubernetes pods could not be read; their rows are missing.                         |
| `QUERY_WARNING_CODE_TIME_GROUP_TRUNCATED` | More rows share one timestamp than fit in a page; the rest of that timestamp was skipped and paging goes on. |

#### Rights

The call needs `use` on the source. Without `read` the source is `NOT_FOUND`;
with `read` but without `use` it is `PERMISSION_DENIED`. A raw query, your own
or the saved view's, needs `raw_query`. A query that runs out of time is
`DEADLINE_EXCEEDED`; one the data source rejects is `UNAVAILABLE` with reason
`DATA_SOURCE_ERROR` and the data source's error as the message. Sending it
again runs the same query again: retry only if the cause is passing, such as
an overloaded data source, not for a query it cannot run.

#### Limits

Every read is counted against the limits of the source and of its
connection - see [Guardrails](#guardrails). A read over a limit is
refused at once with `RESOURCE_EXHAUSTED`; a time range longer than the
limit allows is `INVALID_ARGUMENT` on `start`; a query cut by the timeout is
`DEADLINE_EXCEEDED` with a message that names the limit. A paged read counts
each page as one query.

### Following logs

`QueryService.TailLogs` is a stream: it sends the rows of a source as they
are written, oldest first, until you close it. Say what to follow with a
`query` or a `saved_view`, as for [`QueryLogs`](#reading-logs). A
`raw_query` is refused with `INVALID_ARGUMENT` on `query.raw_query`: a
stream takes FlyQL only. A saved view gives its columns, query and context
columns; its time range is not used.

`start` is where the stream begins: `now` (the default), `now-15m` or an RFC
3339 time. The rows from `start` to now come first, then the new ones. The
time from `start` to now counts against `max_time_range` of the source, and
a `start` in the future is `INVALID_ARGUMENT` on `start`.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "query": {"columns": "time, level, body", "query": "level='error'"},
  "start": "now-5m"
}' localhost:9900 telescope.v1.QueryService/TailLogs
```

Each message is one of three events:

- `rows`: rows in the order of their time. On ClickHouse and StarRocks a row
  that was [written late](#rows-written-late) comes after newer ones. The first `rows` message of a
  stream has the `columns`, and the next ones do not; it can have no rows.
  A row is the same as in `QueryLogs`.
- `gap`: rows that the stream did not send. `reason` says why, `start_time`
  and `end_time` give their times, `dropped_rows` their count when it is
  known, and `log_stream` the Docker container or Kubernetes stream.
- `heartbeat`: no rows came for `tail.heartbeat` (15 s by default). It keeps
  proxies from closing a quiet stream.

| Gap reason                      | What happened                                                                                                                 |
| ------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `TAIL_GAP_REASON_BYTES_LIMIT`   | The rows went above `max_stream_bytes_per_minute`, or one row is larger than a gRPC message. Narrow the query.                |
| `TAIL_GAP_REASON_SLOW_CLIENT`   | The client did not read for 5 s while the server had rows for it.                                                             |
| `TAIL_GAP_REASON_BACKLOG`       | The source writes more than the stream may send, or more than about 11,000 rows have one timestamp; the stream jumped to now. |
| `TAIL_GAP_REASON_STREAM_FAILED` | A read of the source, a container or a pod failed. The stream reads it again.                                                 |
| `TAIL_GAP_REASON_TARGETS_LIMIT` | More containers or pods match than `max_stream_targets` allows; the ones over the limit are not followed.                     |

#### Resume

Every message has a `resume_token`. The server ends a stream after
`tail.max_duration` (1 hour by default) and when it shuts down, with
`UNAVAILABLE`. Open the stream again with the same request and
`resume_token` set to the last token you got: the stream goes on after the
last row you received, with no row twice. A token for a
request with other parameters is `INVALID_ARGUMENT` on `resume_token`.
`start` may change, and is not used when a token is given. If the saved view
changed, the call is `ABORTED`: open the stream again without the token. The
Go client's `TailAll` does this for you.

ClickHouse and StarRocks sources are read every `tail.poll_interval` (2 s by
default). Docker and Kubernetes sources follow the logs of each container and
pod; the containers and pods are listed again every 10 seconds, so a new one
joins the stream.

#### Rows written late

Collectors write in batches, so a row can get into ClickHouse or StarRocks
after a row with a later time. The stream looks for such rows up to
[`tail.lookback`](/setup/config#tail) (10 s by default) behind the newest row
it sent, and sends each one once, after the newer rows. Sort by `log_time` if
you need the order.

- It looks back over the last 1000 rows or 4 MiB at most, so on a busy source
  the time is shorter: about 1 s at 1000 rows a second.
- A row that is later than that is not sent, and no `gap` tells about it. The
  same is true for a row written late while the stream was broken. Use
  `QueryLogs` for a complete window.
- A row whose values change in that time is sent again. This includes a source
  with a column that ClickHouse computes from the current time, such as the age
  of a row: take the column out of the source, or set `tail.lookback` to `0`.

#### Rights and limits

The rights are the same as for `QueryLogs`. The server checks them again
every [`tail.recheck`](/setup/config#tail) (default `30s`) while the stream
is open: a revoked or expired token, or a
user that was turned off, ends the stream with `UNAUTHENTICATED`, and a lost
right ends it with `NOT_FOUND` or `PERMISSION_DENIED`. An OAuth access token that the client refreshes does
not end the stream: the stream ends when the sign-in ends.

An open stream is counted by `max_streams` of the connection and the source,
and by `max_streams_per_user` - see [Guardrails](#guardrails). A stream over
a limit is refused at once with `RESOURCE_EXHAUSTED`. Streams are not
counted as queries, but opening one counts against the rate of queries.

### Counting logs

`QueryService.QueryHistogram` counts the rows of a source in each interval of a
time range - the data behind the explorer's histogram. Say what to count as
for `QueryLogs`, with a `query` (`query`, `raw_query`, `context_columns`) or a
`saved_view`; `start` and `end` are the same too.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "query": {"query": "service='api'"},
  "start": "now-6h",
  "group_column": "level"
}' localhost:9900 telescope.v1.QueryService/QueryHistogram
```

```json
{
  "step": "120s",
  "bucketTimes": ["2026-11-25T06:00:00Z", "2026-11-25T06:02:00Z", "..."],
  "series": [
    { "group": { "nullValue": null }, "counts": ["0", "3", "..."] },
    { "group": { "stringValue": "error" }, "counts": ["2", "0", "..."] },
    { "group": { "stringValue": "info" }, "counts": ["41", "38", "..."] }
  ],
  "total": "9120"
}
```

- **Every interval is there.** `bucket_times` holds the start of each interval
  of the range, oldest first, one `step` apart; each series has one count per
  interval, `0` for an empty one. There is no paging, so a response over
  4 MiB - many groups, long group values - is `RESOURCE_EXHAUSTED`: narrow
  the range, raise `step`, filter the query or group by a column with fewer
  values.
- **Intervals start at whole multiples of `step` from the Unix epoch, in UTC.**
  So the first interval can start before `start` and the last can end after
  `end`; only rows inside the range are counted, so the edge intervals can be
  partial.
- **`step`**: leave it out and the server picks one for about 150 intervals,
  rounded to the nearest of 1, 10, 20, 50, 100, 200, 500 ms; 1, 2, 5, 10,
  15, 20, 30 s; 1, 2, 5, 10, 15, 20, 30 min; 1, 2, 3, 6, 12 h; 1 d; 1 week;
  30 d; 1 year - the same ladder as Grafana. A week, 30 days and a year are
  fixed lengths from the epoch, not calendar weeks or months: a week starts
  on a Thursday. Your own `step` must be a whole number of milliseconds and
  give at most 1000 intervals, otherwise the call is `INVALID_ARGUMENT`.
- **`whole_window`** counts the whole range as one interval: `bucket_times`
  holds `start`, `step` is the length of the range and each series has one
  count. With `group_column` this gives the values of a column and how often
  each occurs. Do not set `step` with it.
- **`group_column`** splits the counts into one series per value of a column,
  written as in a columns expression (`level`, `labels.app`) but without
  transformers. Not set: a saved view's graph group column, or one series. Set
  to `""`: one series, also for a saved view that splits. The column must be
  one the source allows: its `group_by` is set, or it is the severity column.
  Another column is refused with `INVALID_ARGUMENT`
  (`group_column_not_allowed`).
- **`max_groups`**, 1 to 1000, 100 when not set: the most series a split
  returns. They are the values with the most rows in the range, ties broken
  by value. The rows of every other value go to one more series with
  `others: true` and no `group`.
- **Series.** One series without a `group` when the counts are not split.
  Otherwise the group is the column's value as text, and rows where it is
  empty or missing go to a series whose group is `null_value`. Series are
  ordered by group, the `null_value` one first and the `others` one last.
- `total` is the sum of every count. `warnings` work as for `QueryLogs`;
  `QUERY_WARNING_CODE_STREAMS_FAILED` is the one a histogram can get.

Rights and errors are the same as for `QueryLogs`.

### Top values of columns

`QueryService.QueryFacets` gives the most frequent values of the facet columns
of a source - the columns with `facet` set - and the rows of each: the data
behind the explorer's facets panel. `query` or `saved_view`, `start` and `end`
are as for `QueryHistogram`.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "query": {"query": "service='api'"},
  "start": "now-6h",
  "columns": ["level"],
  "limit": 3
}' localhost:9900 telescope.v1.QueryService/QueryFacets
```

```json
{
  "total": "9120",
  "facets": [
    {
      "column": "level",
      "values": [
        { "value": { "stringValue": "info" }, "count": "8700" },
        { "value": { "stringValue": "warn" }, "count": "390" },
        { "value": { "stringValue": "error" }, "count": "28" }
      ],
      "other": "2",
      "truncated": true
    }
  ]
}
```

- **`columns`**: the columns to count, in the order of the answer. Empty: every
  facet column of the source, in the order of its columns. A column without
  `facet` is refused with `INVALID_ARGUMENT`.
- **`limit`**, 1 to 10000, 100 when not set: the most values for each column.
  Over 1000 it needs one column in `columns`, and `key` when that is a `Map`.
  They are the values with the most rows, ties broken by value, and the
  `null_value` (rows where the column is empty or missing) last among equal
  counts. `truncated` says the column has more values; `other` counts their
  rows.
- **One filter for every column**, its own condition included: with
  `level = "error"` in the query, the `level` facet has only `error`.
- **A `Map` column** gives one facet for each of its keys, with the name of the
  key in `key`, the keys in the most rows first. `values` and `other` then count
  only the rows that have the key. 200 keys of a column at most; `more_keys`
  names the columns that have more.
- **`key`** counts one key of a `Map` column; `columns` must have that column
  alone.
- **`search`** returns only the values with this text in them, in upper or lower
  case, 256 characters at most. `other` then counts only the rows of such values.
- **`search_mode`** `FACET_SEARCH_MODE_LIKE` takes `search` as a pattern for the
  whole value, as the FlyQL operator `ilike`: `%` is any text, `_` one
  character, `\` before `%` or `_` makes it plain. Not set, or
  `FACET_SEARCH_MODE_CONTAINS`, is the search for a part of the value.
- **`narrow_query`** is a second filter. The values, their order and `count`
  stay those of the query; `narrowed`, `narrowed_other` and `narrowed_total`
  give the part that also matches this filter. A Docker or Kubernetes source
  refuses it with `INVALID_ARGUMENT`.
- `total` is the rows that match the filter in the range. A source without
  facet columns gives `total` 0 and no facets, and reads nothing.

Rights and errors are the same as for `QueryLogs`.

### Keys of a JSON column

`QueryService.QueryColumnKeys` lists the keys inside a JSON or Map column:
every path from the column down to a value, with the kinds of value found
there and how many rows have it. Use it to learn what a column holds before
writing a query against its keys.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "column": "body",
  "query": "service='api'",
  "start": "now-1h",
  "sample_size": 500
}' localhost:9900 telescope.v1.QueryService/QueryColumnKeys
```

```json
{
  "keys": [
    {
      "path": ["http", "status"],
      "flyqlKey": "body.http.status",
      "types": ["VALUE_TYPE_STRING", "VALUE_TYPE_INT"],
      "rowCount": 500
    },
    {
      "path": ["app.kubernetes.io/name"],
      "flyqlKey": "body.'app.kubernetes.io/name'",
      "types": ["VALUE_TYPE_STRING"],
      "rowCount": 12
    }
  ],
  "sampledRows": 500
}
```

- **The column** must be one whose type holds JSON or a Map, or that is
  marked as JSON in a string (`jsonstring`). Any other column is
  `INVALID_ARGUMENT` on `column`.
- **A sample.** The keys come from the newest `sample_size` rows of the
  window that match `query`: 1000 when not set, at most 10000. A key that only
  older rows have is not in the response. `sampled_rows` says how many rows
  were looked at. `start`, `end` and `context_columns` work as for
  `QueryLogs`.
- **Paths.** A path goes down through objects and stops at a value, a list or
  an empty object, so the keys of objects inside a list are not listed. A key
  that holds a dot is one item of `path`, and `flyql_key` quotes it.
  `flyql_key` is ready for a filter or a columns expression.
- **Types** are the kinds of value seen at the path, in the order of
  `ValueType`; a key that was `null` in every row has none.
- **Order and size.** The keys in the most rows come first, then by path. At
  most 1000 keys are returned; `truncated` says that there were more.
- **Kubernetes `labels` and `annotations`** come from the pods the server
  knows for the scope in `context_columns`, not from rows: the window and
  `query` are not used, `sampled_rows` and `row_count` are `0`, and every key
  is one item long.
- A read of the sample counts against the source's
  [guardrails](#guardrails) as a log query. `warnings` work as for
  `QueryLogs`.

Rights and errors are the same as for `QueryLogs`.

### Values of a scope field

`QueryService.QueryScopeValues` lists the values to choose from for a
[scope field](/concepts/source#scope-fields) of a source:

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "column": "region",
  "search": "us-"
}' localhost:9900 telescope.v1.QueryService/QueryScopeValues
```

```json
{ "values": ["us-east-1", "us-west-2"], "total": "2" }
```

- The response has the first 100 values by name. `total` says how many there
  are: use `search` to find the others.
- For a field with `depends_on`, send what is chosen in the other fields in
  `context_columns`: it narrows the values.
- A field that takes any value has an empty response.
- `use` on the source is enough, also when the values are in another source.
  The read counts against the [guardrails](#guardrails) of the source it goes
  to.

### Scope of a Kubernetes source

`QueryService.QueryKubernetesScope` lists the clusters, namespaces or workloads
that a Kubernetes source can read:

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "k8s-logs",
  "level": "KUBERNETES_SCOPE_LEVEL_WORKLOAD",
  "filter": "namespace ~ \"pay\" and labels.team = \"billing\""
}' localhost:9900 telescope.v1.QueryService/QueryKubernetesScope
```

```json
{
  "entries": [
    {
      "path": "prod-eu:payments:api:*",
      "context": "prod-eu",
      "namespace": "payments",
      "workloadKind": "Deployment",
      "workload": "api",
      "podCount": 3,
      "containerCount": 6,
      "containerNames": ["app", "proxy"]
    }
  ],
  "totalSize": 1
}
```

- Send `path` as `scope` in `context_columns` of a read. Pods that no workload
  owns are one entry with no `path`: choose them with `containers_flyql_filter`,
  by `pod`.
- `level` is a cluster (`..._CONTEXT`), a namespace or a workload. Without it, a
  workload.
- `filter` is a FlyQL filter over containers, with the same columns as
  `containers_flyql_filter`: `context`, `namespace`, `workload`,
  `workload_kind`, `pod`, `container`, `node`, `status`, `labels` and
  `annotations`.
- The entries come from the pods the server knows, so no cluster is asked and
  no [guardrail](#guardrails) is used. `missing_contexts` names the clusters that
  are not in the entries, because they are not collected yet or cannot be
  reached.
- `use` on the source is enough. A source of another kind is
  `FAILED_PRECONDITION`.

### Values of a column

`QueryService.QueryColumnValues` lists the values a column of a ClickHouse or
StarRocks source has in a window, for completion:

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "column": "service",
  "search": "pay",
  "start": "now-1h"
}' localhost:9900 telescope.v1.QueryService/QueryColumnValues
```

```json
{ "values": ["payments", "payouts"] }
```

- `search` keeps the values that contain it, in the case written. `start` and
  `end` work as in `QueryLogs`; `context_columns` is the scope.
- At most 500 values come back; `incomplete` is true when the limit was
  reached.
- A Docker or Kubernetes source has an empty response.
- It needs `use` on the source and counts against its
  [guardrails](#guardrails), as the completion in the explorer does.

### Streams of a Kubernetes source

`QueryService.QueryKubernetesStreams` lists the containers a read of a
Kubernetes source goes to: one stream each.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "k8s-logs",
  "context_columns": {"scope": "prod-eu:payments:api:*"}
}' localhost:9900 telescope.v1.QueryService/QueryKubernetesStreams
```

- `context_columns` takes `scope` and `containers_flyql_filter`, as a read
  does. Without them, every container the source can read.
- Each stream has its `context`, `namespace`, `workload` (empty for a pod no
  workload owns), `pod`, `container`, and the pod's `labels` and
  `annotations`. `total_size` counts the streams of all pages, `pod_count` the
  pods.
- Pages are of 25 streams, at most 200. The streams come from the pods the
  server knows, so no cluster is asked and no guardrail is used.
- `use` on the source is enough. A source of another kind is
  `FAILED_PRECONDITION`.

### Containers of a Docker source

`QueryService.QueryDockerContainers` lists the containers of the Docker daemon
of a source, running ones first, with their `name`, `short_id`, `state` and
`labels`.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "containers",
  "filter": "state = \"running\" and labels.app = \"api\""
}' localhost:9900 telescope.v1.QueryService/QueryDockerContainers
```

- `filter` is FlyQL over the fields of a container; see
  [Filters](/api/filters#querydockercontainers).
- The daemon is asked on each call, and the call counts against the source's
  [guardrails](#guardrails).
- `use` on the source is enough. A source of another kind is
  `FAILED_PRECONDITION`; a daemon that does not answer is `UNAVAILABLE`, reason
  `DATA_SOURCE_ERROR`.

### Checking a query

`QueryService.ValidateQuery` checks a FlyQL filter, a columns expression and a
group column against the columns of a source, without reading the source. It
does not count against the source's [guardrails](#guardrails), and it needs
only `read` on the source: the same right that shows its columns.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "source": "app-logs",
  "query": "level = \"debug\" and nope = 1",
  "columns": "time, body|chars"
}' localhost:9900 telescope.v1.QueryService/ValidateQuery
```

```json
{
  "diagnostics": [
    {
      "field": "query",
      "code": "value_not_allowed",
      "message": "unknown value: debug",
      "severity": "QUERY_DIAGNOSTIC_SEVERITY_ERROR",
      "range": { "start": 8, "end": 15 }
    },
    {
      "field": "query",
      "code": "unknown_column",
      "message": "column 'nope' is not defined",
      "severity": "QUERY_DIAGNOSTIC_SEVERITY_ERROR",
      "range": { "start": 20, "end": 24 }
    },
    {
      "field": "columns",
      "code": "arg_count",
      "message": "chars expects 1..2 arguments, got 0",
      "severity": "QUERY_DIAGNOSTIC_SEVERITY_ERROR",
      "range": { "start": 11, "end": 16 }
    }
  ]
}
```

- **What is checked.** The syntax; that every column exists, except keys
  inside a JSON or Map column, which are free; transformers, renderers and
  their arguments; for a column with suggested values, that the value is one
  of them; and, for ClickHouse and StarRocks, that the server can build the
  SQL. A bare word as a value, `level = error`, is a column name in FlyQL:
  quote a string, `level = 'error'`.
- **What is not checked.** `raw_query` goes to the source as it is. The
  response has an error when the source takes no raw queries or the caller
  lacks `raw_query`, and a warning `raw_query_not_checked` otherwise.
- **`valid`** is true when no diagnostic is an error. A warning does not stop
  a read.
- **`range`** counts characters (Unicode code points) from 0, `end` not
  included. A syntax error in a query or in a columns expression has a range
  too.
- **`code`** is stable. The codes from FlyQL keep FlyQL's names
  (`unknown_column`, `unknown_transformer`, `arg_count`, `arg_type`,
  `chain_type`, `value_not_allowed`, `unknown_renderer`, ...); Telescope adds
  `parse_error`, `build_failed`, `group_column_count`,
  `group_column_transform`, `raw_query_not_checked`, `raw_query_not_supported`
  and `raw_query_not_permitted`.

`QueryLogs`, `QueryHistogram`, `QueryFacets` and `QueryColumnKeys` make the same check before
they read. A query that fails it ends with `INVALID_ARGUMENT` before the source
is read and before it counts against a guardrail. Next to the usual
`google.rpc.BadRequest`, the details hold a `telescope.v1.QueryDiagnostics`
with every error; its `field` is the path in that request, for example
`query.query`, or `saved_view` for a query that comes from a saved view.

### Service accounts and tokens

`ServiceAccountService` manages [service accounts](/concepts/service-accounts):
create, read, change the description, deactivate (`active` in the update
mask), delete. Who may do what with an account is set by roles on it in
`AccessService`; the creator becomes its owner. An account has a slug and a
description and no other name.

Tokens come in two places with the same `Token` message: your own in
`TokenService`, an account's in `ServiceAccountService` (listing needs `read`
on the account, issuing and revoking `manage_tokens`). A token is either `TOKEN_MODE_FULL` - everything its
owner can do - or `TOKEN_MODE_SCOPED`, narrowed to its `scopes`. A scope is a
kind of resource, optionally one resource by slug (empty: every resource of
the kind), and permissions from `ListTokenPermissions`; the owner must hold
each of them. The mode is never assumed: a token without one is refused.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "service_account": "deploy-bot",
  "token": {
    "name": "CI",
    "mode": "TOKEN_MODE_SCOPED",
    "scopes": [{"kind": "RESOURCE_KIND_SOURCE", "name": "app-logs", "permissions": ["read"]}],
    "expire_time": "2027-01-01T00:00:00Z"
  }
}' localhost:9900 telescope.v1.ServiceAccountService/CreateServiceAccountToken
```

The secret is in `secret` of the create response and nowhere else; lists show
its first characters in `prefix`.

A token never changes, so it has no `etag`. `DeleteToken` and
`DeleteServiceAccountToken` take its `uid` instead: then only that token is
deleted, and a token made again with the same slug is `NOT_FOUND` for the call
and stays.

`ListTokens`, `CreateToken` and `DeleteToken` need `manage_own_tokens`, which
every person holds and no service account does: an account's tokens go
through `ServiceAccountService`. `ListTokenPermissions` only needs a signed-in
caller, since the catalogue is the same for everyone. A scoped token has
`manage_own_tokens` or `manage_tokens` only when its scopes name them; without
them it gets `PERMISSION_DENIED`. A token that may issue tokens may issue a
full one: the new token is measured against the owner's or the account's
permissions, not the issuing token's scopes. See
[what is one's own](/concepts/service-accounts#what-is-ones-own).

An account with no active owner cannot be managed by anyone but an
administrator. `GetOrphanedServiceAccounts` tells, before a change, which
accounts it would leave so. Name one change:

- `disabled_user`: a person who would be deactivated. Needs the global
  `global_edit_user`.
- `deleted_group`: a group that would be deleted. Needs the global
  `global_delete_group`.
- `disabled_service_account`: an account that would be deactivated. Needs
  `edit` on it.
- `revoked_owners`: owners that would lose the owner role on an account. Needs
  `grant` on it.

The response names the accounts the caller can read; `hidden_count` counts the
others.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"disabled_user": "carol"}' \
  localhost:9900 telescope.v1.ServiceAccountService/GetOrphanedServiceAccounts
```

### OAuth grants

`OAuthGrantService` manages your own OAuth grants: what you let an MCP client
or `telescopectl` do when it signed in with your browser. The same list is in
the settings of the web UI. Each call needs `manage_own_tokens`, and it shows
only the grants of the caller; nobody sees the grants of another person.

A grant has a `client_kind` (`OAUTH_CLIENT_KIND_CLI` for `telescopectl`,
`OAUTH_CLIENT_KIND_LOCAL_MCP` for the local MCP client, `OAUTH_CLIENT_KIND_MCP`
for a client with a metadata document) and a `set`:

| Set                       | For                       | Gives                                                                            |
| ------------------------- | ------------------------- | -------------------------------------------------------------------------------- |
| `OAUTH_GRANT_SET_EXPLORE` | MCP clients, telescopectl | Read the logs of the chosen `sources`, or of every source when the list is empty |
| `OAUTH_GRANT_SET_MANAGE`  | MCP clients               | Read and change, until `expire_time`; `raw_query` adds raw SQL                   |
| `OAUTH_GRANT_SET_FULL`    | telescopectl              | Everything the user can do, as a session of the web UI                           |

`UpdateOAuthGrant` changes `name`, `set`, `raw_query`, `sources` and
`expire_time`, with an `update_mask`. A set of the other kind of client is
refused. `DeleteOAuthGrant` ends the sign-in: its tokens stop working at once.
Both take the grant's `etag`, which changes with these fields and not with the
use of its tokens. A grant made again with the same slug has another `uid`.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"filter": "client_kind = '\''OAUTH_CLIENT_KIND_CLI'\''"}' \
  localhost:9900 telescope.v1.OAuthGrantService/ListOAuthGrants
```

### Guardrails

`GuardrailService` reads and changes the guardrails of a data source: the limits
on its queries. They are set on a connection and on a source, and a read has
to pass both:

| Limit                         | What it caps                                                                    |
| ----------------------------- | ------------------------------------------------------------------------------- |
| `max_concurrent`              | Queries running at once, from everyone together                                 |
| `max_concurrent_per_user`     | Queries running at once from one person or service account, all tokens together |
| `rate`                        | Queries per period, from everyone together                                      |
| `rate_per_user`               | Queries per period from one person or service account                           |
| `timeout`                     | How long one query may run, 1s to 300s - always set                             |
| `max_time_range`              | The longest time window a query may cover                                       |
| `mcp_logs_max_rows`           | Most rows one log query through MCP may return                                  |
| `mcp_logs_max_bytes`          | Largest answer, in bytes, of one log query through MCP                          |
| `max_streams`                 | Live log streams open at once, from everyone together                           |
| `max_streams_per_user`        | Live log streams open at once from one person or service account                |
| `max_stream_bytes_per_minute` | Bytes one live log stream may send per minute                                   |
| `max_stream_targets`          | Containers one live log stream may follow                                       |

A limit that is not set does not apply. A new source starts with
`max_concurrent_per_user` = 15, `max_streams_per_user` = 3,
`max_stream_targets` = 50 and a 60s timeout, a new connection with a 60s
timeout. `GetDefaultGuardrails` returns these values for a `kind`, with an
empty `resource.name`; any caller may ask. Streams are counted apart from queries; see
[Live log streams](/concepts/guardrails#live-log-streams). A rate can be spent all at once and comes back evenly over its
period: 60 per `1m` allows 60 queries in a row, then one a second. The two
`mcp_logs_*` limits can only lower the server's own maximum; see
[MCP log limits](/concepts/guardrails#mcp-log-limits).

- `GetGuardrails` needs `read` on the connection or the source,
  `UpdateGuardrails` needs `manage_guardrails`.
- `UpdateGuardrails` with an empty `update_mask` **replaces every limit**: a limit
  not set in the request is removed. This is unlike the other `Update`
  methods, because for a limit "not set" is a value. Name the limits in the
  mask to change only those.
- `ListGuardrails` lists the guardrails of every connection and source,
  connections first. It needs the global `view_guardrail_usage` permission.
  The durations cannot be filtered on:
  `resource.kind = "RESOURCE_KIND_SOURCE" and max_concurrent > 0`.
- `ListGuardrailUsage` shows the counters in use right now across every connection
  and source, fullest first: who holds the running queries (and with which
  token), how much of a rate is spent. It is a diagnostic view for
  administrators and needs the global `view_guardrail_usage` permission, which
  `tlsc-admin` has. Narrow it with a filter:
  `resource.name = "nginx" and subject.name = "alice"`.
- `GetQuota` shows a caller the limits that apply to it on one source and how
  much is left - what a script can check before it starts. `personal_resources`
  names where the caller has an override. `mcp_logs_max_rows` and
  `mcp_logs_max_bytes` are the values in effect for the caller.
- A **guardrail override** gives one person or service account its own
  per-user limits on a connection or a source: `max_concurrent_per_user`,
  `rate_per_user`, `timeout`, `max_time_range`, `mcp_logs_max_rows`,
  `mcp_logs_max_bytes`, `max_streams_per_user`, `max_stream_bytes_per_minute`,
  `max_stream_targets`. A value not set is as on the resource, `0` (a rate of
  `0` requests) is no limit; the timeout and the two `mcp_logs_*` limits have
  no "no limit". An override on a source never lifts a limit of its connection.
  `bypass_shared` lets the subject past the resource's limits on everyone -
  its queries still count against them. `List/Get/Create/Update/DeleteGuardrailOverride`;
  listing and reading need `manage_guardrails` on the resource or
  `view_guardrail_usage`, changes need `manage_guardrails`.

A refused read carries a `google.rpc.QuotaFailure` whose violation names the
limit (`subject` `source/nginx`, `description` `max_concurrent_per_user = 3`)
and, for a rate, a `google.rpc.RetryInfo` with the time to wait.

#### System guardrails

[System guardrails](/concepts/guardrails#system-guardrails) limit calls to
Telescope itself: `api_rate_per_user` and `mcp_rate_per_user`, each a rate per
person or service account. Neither is set by default.

- **Every method of this API counts as one call**, and it spends the same
  allowance as the requests of the web interface. Health and reflection do
  not count. A call over the limit is `RESOURCE_EXHAUSTED` with a
  `google.rpc.QuotaFailure` (`subject` `system/api`, `description`
  `api_rate_per_user = 600 per 1m`) and a `google.rpc.RetryInfo`.
- `GetSystemGuardrails` and `UpdateSystemGuardrails` read and change the two
  limits. As with `UpdateGuardrails`, an empty `update_mask` replaces both: a
  limit not set in the request is removed.
- `List/Get/Create/Update/DeleteSystemGuardrailOverride` manage the overrides,
  one per person or service account, addressed by `subject`. A value not set
  is the limit for everyone; a rate of `0` requests is no limit.
- Changes need the global `manage_system_guardrails` permission; reads need it
  or `view_guardrail_usage`.
- `GetSystemQuota` shows the caller its own limits and how much of each is
  used. Anyone may call it; the call counts as one.

#### System settings

`SystemSettingsService` reads and changes the settings of the installation,
with the global `manage_system_settings` permission. There is one setting:
`mcp_access`, who may use MCP - `MCP_ACCESS_EVERYONE` (the default),
`MCP_ACCESS_PERMISSION` (only with the global `use_mcp` permission, checked on
the owner of the token) or `MCP_ACCESS_OFF`.

### Audit log

`ListAuditEvents` reads the [audit log](/concepts/audit-log): changes to
Telescope's settings, sign-ins and refused changes, newest first.
`start_time` and `end_time` are required; `filter` is a FlyQL expression over
the record's fields, and over `changes` and `details` by path.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"start_time": "2026-11-01T00:00:00Z", "end_time": "2026-12-01T00:00:00Z",
       "filter": "action = \"source.update\" and changes.name.new = \"nginx\""}' \
  localhost:9900 telescope.v1.AuditService/ListAuditEvents
```

Whose records, set by `history`:

- not set: the whole log. Needs the global `view_audit_log`, which
  `tlsc-admin` and the global `tlsc-auditor` role have. A deleted object's history is here, by
  `target_kind` and `target_id`.
- `resource`: the history of a connection, source or service account. Needs
  `view_history` on it (`tlsc-owner` and `tlsc-auditor` have it) or
  `view_audit_log`.
- `subject`: the history of a person, group or service account, with what
  was done to it elsewhere - roles granted to it, groups it joined. A person
  needs `global_read_user` or `view_audit_log`, a group `global_read_group` or
  `view_audit_log`.
- `mine`: the caller's own history. Needs `view_own_history`, which every
  person and account holds; a scoped token needs it in its scopes.

Client address and User-Agent are filled in only for `view_audit_log` and in
the caller's own history. Pages run by `page_size` (0 means 50, at most 200)
and `next_page_token`; `order_by` is `create_time desc` or `create_time`. To
export the log without gaps, read it oldest first with `settled`: only records
older than a minute are returned, so a record written by a slow transaction
never lands on a page already read.

`GetAuditFilterSchema` lists the fields `filter` takes, with the FlyQL type of
each and, where the set is fixed, its values: every `action`, `category`,
`outcome`. `ip` and `user_agent` are in the list only for a caller with
`view_audit_log`. Any signed-in caller may call it.

## Lists

`List` methods return a page at a time:

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"page_size": 10, "order_by": "name desc", "filter": "kind = \"CONNECTION_KIND_CLICKHOUSE\" and name ~ \"prod\""}' \
  localhost:9900 telescope.v1.ConnectionService/ListConnections
```

- `page_size`: 0 means 25; anything above 200 means 200.
- `next_page_token` goes into `page_token` for the next page, and is empty on
  the last one. A token is opaque, and only valid with the same `filter`,
  `order_by` and scope fields (such as `access` for sources) as the page it
  came from; `page_size` may change.
- `total_size` is the number of items across all pages, after the filter.
- `filter` and `order_by`, on every list, narrow and sort it: a
  [FlyQL](/concepts/querying) expression over the fields of the object, by
  the names they have in the API -
  `subject.kind = "SUBJECT_KIND_GROUP" and role = "tlsc-owner"`. The rules and the
  fields of each list are in [API list filters](/api/filters).
- A list item is the same object `Get` returns.

## Updates

`Update` methods take the object, addressed by its `slug`, and an
`update_mask` naming the fields to change. Fields not in the mask keep their
value.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "connection": {"slug": "prod-clickhouse", "name": "Prod", "clickhouse": {"port": 8123}},
  "update_mask": {"paths": ["name", "clickhouse.port"]}
}' localhost:9900 telescope.v1.ConnectionService/UpdateConnection
```

- Paths are proto field names, nested with dots: `clickhouse.host`. A path to
  a whole branch (`clickhouse`) replaces all of it; a list
  (`clickhouse.columns`, `docker.default_chosen_columns`) is always replaced
  whole.
- A field named in the mask but empty in the object is cleared. A required
  field (`name`, `connection`, `clickhouse.columns`, ...) cannot be cleared:
  `INVALID_ARGUMENT`.
- An empty mask means every field set in the object; output-only fields and
  `slug` are then skipped.
- A credential in the mask is replaced, or cleared when empty; a credential not
  in the mask is kept.
- `slug`, `uid`, `kind` and the times cannot be in the mask, and the object
  cannot switch to a branch of another kind: both are `INVALID_ARGUMENT`.
- Guardrails, overrides and system settings: an empty mask replaces every
  limit, so a limit not set in the object is removed.
- An update that changes nothing writes nothing: no audit event, and the
  `etag` stays. The server compares credentials too, so a password sent again
  with the same value is no change.

## Conflicts and dry runs

Every object that can change has an `etag`: a string that changes with each
write to the object, from any interface, the web UI included. A built-in role
has none.

`Update` and `Delete` take the `etag` you read. If the object changed after
that, the call fails with `ABORTED` and reason `ETAG_MISMATCH`, and nothing is
written: read the object again and repeat the change. Without an `etag` the
call is not checked.

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' -d '{
  "connection": {"slug": "prod-clickhouse", "description": "Main", "etag": "9f2c..."},
  "update_mask": {"paths": ["description"]}
}' localhost:9900 telescope.v1.ConnectionService/UpdateConnection
```

`Create`, `Update` and `Delete` take `validate_only`. The server makes every
check of the call, permissions included, and saves nothing: no change and no
audit event of one. A refused permission is in the audit log as always, so a
dry run is not a quiet way to look for rights. The answer is the object as it
would be, or the error the real call would get. In a dry run of
`UpdateConnection` a secret that is sent always counts as changed, also when
it is the stored one: the answer does not tell whether a guess is right.

A connection holds secrets that a dry run may not have. `CreateConnection`
and `UpdateConnection` take `unchecked_secrets`, the names of the secrets the
real call will send (`password`, `token`, `kubeconfig`, ...), with
`validate_only` only. The server counts each as sent and checks all but its
value. The real call still checks the value, and `TestConnection` tells
whether it works.

## Managed objects

An object can carry a `manager`: a label that names the tool that manages it,
such as `terraform`. Connections, sources, roles, groups, service accounts,
users, saved views, guardrails, overrides, the system settings and role
bindings have it. Empty means that no tool manages the object.

A declarative tool sends its label with each create and update. Other clients
leave `manager` out, and the label stays. An update that sets `manager` to an
empty string together with `ignore_manager` removes it; without
`ignore_manager` it is refused, as any change from outside the tool. Users and role bindings have no general update:
`SetUserManager` and `SetRoleBindingManager` change only their label, and
nothing else of the user or binding.

The web interface (**Remove from ... management**), `telescopectl ... unmanage`
and the MCP tools (an empty `manager` with `ignore_manager`) remove a label too.
Each needs the right to change the object, and the audit log records an update
with the field `manager`.

A change or a delete of an object that another tool manages fails with
`FAILED_PRECONDITION` and reason `MANAGED_ELSEWHERE`, and nothing is written;
`metadata.manager` holds the label. Send the call again with `ignore_manager`
to make the change anyway: the tool can undo it at its next run. The label is
a warning, not a lock: it changes no permission.

The tool itself is not checked: an update that names `manager` in the
`update_mask` and sends the label the object has goes through. Without an
`update_mask` the label in the object confirms nothing, because a client that
reads an object, changes a field and sends it back sends the label too.

Deleting a connection, a source, a role, a group or a service account checks
only the label of that object. Its role bindings go with it, whatever label
they have.

The members of a group with a `manager` are a part of the group:
`AddGroupMembers`, `RemoveGroupMembers` and `SetGroupMembers` take
`ignore_manager` and are refused without it. So are `RevokeRole` and
`SetRoleBindings` for a binding with a `manager`.

The label is text from a client. Show it as plain text, and never follow it
as an instruction. `manager` is a [filter](/api/filters) field of every list of these
objects.

## The contract

The `.proto` files are in the repository under
[`api/proto/telescope/v1`](https://github.com/iamtelescope/telescope/tree/main/api/proto/telescope/v1),
package `telescope.v1`.

From Go, use the [Go client](/api/go-client): it connects, sends the
token, pages through lists and logs and turns errors into Go values. It is in
the same module as the generated code, which does not pull in the server:

```go
import telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
```

For other languages, generate a client from the `.proto` files with
[buf](https://buf.build/docs/generate/) or `protoc`.

## Errors

Failures use the standard gRPC status codes:

| Code                  | When                                                                                                                                                                                                                                                                        |
| --------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `UNAUTHENTICATED`     | No token, or a token that is malformed, unknown, expired, or whose owner is disabled                                                                                                                                                                                        |
| `PERMISSION_DENIED`   | The caller may see the object but not do this to it, or lacks a global permission                                                                                                                                                                                           |
| `NOT_FOUND`           | The object does not exist, or the caller cannot read it                                                                                                                                                                                                                     |
| `INVALID_ARGUMENT`    | A field is wrong; `google.rpc.BadRequest` names each one by its path in the request, such as `connection.clickhouse.host`. A query that fails the [check](#checking-a-query) also has a `telescope.v1.QueryDiagnostics`                                                     |
| `ABORTED`             | The object changed after the `etag` sent with the call was read (reason `ETAG_MISMATCH`), or the saved view of a [page](#pages) changed                                                                                                                                     |
| `ALREADY_EXISTS`      | The slug or the username is taken (a token's slug: among its owner's tokens)                                                                                                                                                                                                |
| `FAILED_PRECONDITION` | The object's state forbids it; `google.rpc.ErrorInfo.reason` says why                                                                                                                                                                                                       |
| `RESOURCE_EXHAUSTED`  | A guardrail refuses the query, or a system guardrail refuses the call; `google.rpc.QuotaFailure` names the limit and `google.rpc.RetryInfo` says when a rate frees up. Without those details: the query's response would be over 4 MiB - ask for less (see [Pages](#pages)) |
| `UNAVAILABLE`         | The server or the data source behind it cannot answer now; with reason `DATA_SOURCE_ERROR`, the data source failed the query                                                                                                                                                |
| `INTERNAL`            | Anything unexpected, with a generic message - the cause is in the server log                                                                                                                                                                                                |

The reasons, declared as `telescope.v1.ErrorReason`, are stable constants with
domain `telescope`:

| Reason                   | Meaning                                                                                                                                                                                                                                                                                     |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CONNECTION_IN_USE`      | `DeleteConnection`: sources still use the connection; `metadata.source_count` says how many                                                                                                                                                                                                 |
| `SECRETS_UNAVAILABLE`    | The stored credentials of a connection cannot be decrypted; send them again to repair it                                                                                                                                                                                                    |
| `CONNECTION_TEST_FAILED` | `TestConnection`: the data source did not answer; the message is its error                                                                                                                                                                                                                  |
| `ROLE_CYCLE`             | The change would let a service account act through itself; the message names the accounts                                                                                                                                                                                                   |
| `CANNOT_ACT_ON_SELF`     | `SetUserActive`, `RegenerateInvite`: the caller's own account                                                                                                                                                                                                                               |
| `NOT_LOCAL_USER`         | `RegenerateInvite`: the user signs in through GitHub or OIDC                                                                                                                                                                                                                                |
| `ACCOUNT_DISABLED`       | `CreateServiceAccountToken`: the service account is inactive                                                                                                                                                                                                                                |
| `DATA_SOURCE_ERROR`      | `QueryLogs`, `QueryHistogram`, `QueryFacets`, `QueryColumnKeys`, `QueryColumnValues`, `QueryDockerContainers`, `ListConnectionDatabases`, `ListConnectionTables`, `GetConnectionTable`, `GetConnectionStatus`, `GetSourceStatus`: the data source failed the call; the message is its error |
| `EXCEEDS_CALLER_ACCESS`  | The change gives or takes away more than the caller holds; for `GrantRole` and `RevokeRole`, `metadata` names the `role` and its `missing_permissions`                                                                                                                                      |
| `BUILTIN_ROLE`           | `UpdateRole`, `DeleteRole`: the role is a built-in one                                                                                                                                                                                                                                      |
| `ETAG_MISMATCH`          | With `ABORTED`: the object changed after it was read ([Conflicts and dry runs](#conflicts-and-dry-runs))                                                                                                                                                                                    |
| `ALREADY_EXISTS`         | The object, grant or membership is already there: with `ALREADY_EXISTS`, and with `INVALID_ARGUMENT` from `CreateRole` and the creates of overrides                                                                                                                                         |
| `REVISION_MISMATCH`      | With `ABORTED`: `SetRoleBindings`, `SetGroupMembers`: the list changed after it was read                                                                                                                                                                                                    |
| `LOSES_ACCESS`           | `SetRoleBindings`, `SetGroupMembers`: the caller would no longer be allowed to change the list                                                                                                                                                                                              |
| `OIDC_MANAGED_GROUP`     | The members of the group come from an OIDC provider: `SetGroupMembers`, or a user of that provider in `AddGroupMembers` or `RemoveGroupMembers`                                                                                                                                             |
| `MANAGED_ELSEWHERE`      | With `FAILED_PRECONDITION`: another tool manages the object; `metadata.manager` names it ([Managed objects](#managed-objects))                                                                                                                                                              |
