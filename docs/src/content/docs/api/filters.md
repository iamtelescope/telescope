---
title: API list filters
description: The fields every List call of the public API filters and sorts on.
---

Every `List` call of the [public API](/api) takes a `filter`, a
[FlyQL](/concepts/querying) expression, and an `order_by`:

```sh
grpcurl -plaintext -H 'authorization: Bearer tlsc_...' \
  -d '{"filter": "kind = \"CONNECTION_KIND_CLICKHOUSE\" and name ~ \"prod\"", "order_by": "create_time desc"}' \
  localhost:9900 telescope.v1.SourceService/ListSources
```

## Rules

- A field is named as it is in the response, a nested one with a dot:
  `subject.kind`, `invite.expired`.
- An enum is compared by the name of its value: `CONNECTION_KIND_DOCKER`,
  not `docker`. An unknown value is `INVALID_ARGUMENT` listing the ones there
  are.
- A time is compared as RFC 3339: `create_time > "2026-01-01T00:00:00Z"`.
- A field that is empty in the response matches `""` (or `0`, or `false`).
- An unknown field is `INVALID_ARGUMENT` listing the fields there are. A field
  the caller is not shown is unknown to that caller too.
- `order_by` is one field the filter takes, other than a list or JSON,
  optionally followed by ` desc`. Items with the same value keep a stable
  order.
- The filter is part of the page: a `page_token` is valid only with the
  `filter` and `order_by` of the page it came from.
- The filter narrows what the caller may see; it never shows more.
- At most 2048 characters.

Fields left out of a list below cannot be filtered on: durations, secrets,
and the settings of a source or a saved view.

## Fields

The list below is generated from the server's own definitions, and a test
fails when the two disagree.

<!-- generated: fields -->

### ListAuditEvents

Fields of `AuditEvent`:

- `id`: number
- `create_time`: time, RFC 3339
- `action`: string
- `category`: string
- `outcome`: string
- `reason`: string
- `actor_kind`: string
- `actor_id`: number
- `actor_name`: string
- `token_slug`: string
- `token_prefix`: string
- `via`: string
- `ip`: string
- `user_agent`: string
- `request_id`: string
- `target_kind`: string
- `target_id`: number
- `target_slug`: string
- `subject_kind`: string
- `subject_id`: number
- `subject_name`: string
- `changes`: JSON, by path
- `details`: JSON, by path

Without `view_audit_log`, `ip` and `user_agent` are not shown and cannot be filtered on.

### ListConnections

Fields of `Connection`:

- `slug`: string
- `uid`: string
- `name`: string
- `description`: string
- `kind`: one of `CONNECTION_KIND_CLICKHOUSE`, `CONNECTION_KIND_DOCKER`, `CONNECTION_KIND_KUBERNETES`, `CONNECTION_KIND_STARROCKS`
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `clickhouse`, `starrocks`, `docker`, `kubernetes`, `permissions`, `secret_states`.

### ListConnectionDatabases

Fields of `ConnectionDatabase`:

- `name`: string

### ListConnectionTables

Fields of `ConnectionTable`:

- `name`: string

Not filterable: `columns`.

### ListSources

Fields of `Source`:

- `slug`: string
- `uid`: string
- `name`: string
- `description`: string
- `kind`: one of `CONNECTION_KIND_CLICKHOUSE`, `CONNECTION_KIND_DOCKER`, `CONNECTION_KIND_KUBERNETES`, `CONNECTION_KIND_STARROCKS`
- `type`: one of `SOURCE_TYPE_GENERIC`, `SOURCE_TYPE_LOGS`
- `connection`: string
- `execute_query_on_open`: `true` or `false`
- `support_raw_query`: `true` or `false`
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `columns`, `clickhouse`, `starrocks`, `docker`, `kubernetes`, `permissions`.

`connection` is compared as the response shows it: empty for a connection the caller cannot read.

### ListSavedViews

Fields of `SavedView`:

- `slug`: string
- `uid`: string
- `name`: string
- `description`: string
- `scope`: one of `SAVED_VIEW_SCOPE_PERSONAL`, `SAVED_VIEW_SCOPE_SOURCE`
- `shared`: `true` or `false`
- `columns`: string
- `query`: string
- `raw_query`: string
- `owner`: string
- `updater`: string
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `start`, `end`, `time_zone`, `limit`, `graph_group_column`, `show_graph`, `context_columns`, `permissions`.

### QueryDockerContainers

Fields of `DockerContainer`:

- `name`: string
- `short_id`: string
- `state`: string
- `labels`: JSON, by path

Running containers come first; the order of the rest is the order of the Docker daemon.

### ListUsers

Fields of `User`:

- `username`: string
- `uid`: string
- `first_name`: string
- `last_name`: string
- `active`: `true` or `false`
- `provider`: string
- `invite.expire_time`: time, RFC 3339
- `invite.expired`: `true` or `false`
- `last_login_time`: time, RFC 3339
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`.

`invite.code` cannot be filtered on. `invite.expired` is false for a user without an invite.

### ListServiceAccounts

Fields of `ServiceAccount`:

- `slug`: string
- `uid`: string
- `description`: string
- `active`: `true` or `false`
- `creator`: string
- `token_count`: number
- `last_use_time`: time, RFC 3339
- `create_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `permissions`.

### ListServiceAccountTokens

Fields of `Token`:

- `slug`: string
- `uid`: string
- `name`: string
- `mode`: one of `TOKEN_MODE_FULL`, `TOKEN_MODE_SCOPED`
- `prefix`: string
- `expire_time`: time, RFC 3339
- `last_use_time`: time, RFC 3339
- `create_time`: time, RFC 3339

Not filterable: `scopes`, `secret`.

### ListTokens

Fields of `Token`:

- `slug`: string
- `uid`: string
- `name`: string
- `mode`: one of `TOKEN_MODE_FULL`, `TOKEN_MODE_SCOPED`
- `prefix`: string
- `expire_time`: time, RFC 3339
- `last_use_time`: time, RFC 3339
- `create_time`: time, RFC 3339

Not filterable: `scopes`, `secret`.

### ListTokenPermissions

Fields of `TokenPermission`:

- `kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `name`: string
- `description`: string

### ListOAuthGrants

Fields of `OAuthGrant`:

- `slug`: string
- `uid`: string
- `name`: string
- `client_id`: string
- `client_kind`: one of `OAUTH_CLIENT_KIND_CLI`, `OAUTH_CLIENT_KIND_LOCAL_MCP`, `OAUTH_CLIENT_KIND_MCP`
- `set`: one of `OAUTH_GRANT_SET_EXPLORE`, `OAUTH_GRANT_SET_FULL`, `OAUTH_GRANT_SET_MANAGE`
- `raw_query`: `true` or `false`
- `sources`: list of strings, with `has`
- `expire_time`: time, RFC 3339
- `create_time`: time, RFC 3339
- `last_use_time`: time, RFC 3339
- `refresh_expire_time`: time, RFC 3339

Not filterable: `etag`.

### ListGroups

Fields of `Group`:

- `slug`: string
- `uid`: string
- `name`: string
- `member_count`: number
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `oidc_managed`.

### ListGroupMembers

Fields of `GroupMember`:

- `subject.kind`: one of `SUBJECT_KIND_GROUP`, `SUBJECT_KIND_SERVICE_ACCOUNT`, `SUBJECT_KIND_USER`
- `subject.name`: string
- `create_time`: time, RFC 3339
- `uid`: string

### ListRoles

Fields of `Role`:

- `kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `slug`: string
- `name`: string
- `description`: string
- `permissions`: list of strings, with `has`
- `builtin`: `true` or `false`
- `binding_count`: number
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`.

### ListPermissions

Fields of `Permission`:

- `kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `name`: string
- `description`: string
- `operations`: list of strings, with `has`

### ListRoleBindings

Fields of `RoleBinding`:

- `resource.kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `resource.name`: string
- `subject.kind`: one of `SUBJECT_KIND_GROUP`, `SUBJECT_KIND_SERVICE_ACCOUNT`, `SUBJECT_KIND_USER`
- `subject.name`: string
- `role`: string
- `create_time`: time, RFC 3339
- `uid`: string
- `manager`: string

### ListGrantableRoles

Fields of `GrantableRole`:

- `role`: string
- `name`: string
- `missing_permissions`: list of strings, with `has`
- `grantable`: `true` or `false`

### ListSubjects

Fields of `SubjectSummary`:

- `subject.name`: string
- `display_name`: string

Not filterable: `subject.kind`.

`subject.kind` is a field of the request. `subject.name` is the username of a person or a service account, or the slug of a group.

### ListGuardrails

Fields of `Guardrails`:

- `resource.kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `resource.name`: string
- `max_concurrent`: number
- `max_concurrent_per_user`: number
- `rate.requests`: number
- `rate_per_user.requests`: number
- `mcp_logs_max_rows`: number
- `mcp_logs_max_bytes`: number
- `max_streams`: number
- `max_streams_per_user`: number
- `max_stream_bytes_per_minute`: number
- `max_stream_targets`: number
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `timeout`, `max_time_range`.

`rate.period` and `rate_per_user.period` cannot be filtered on.

### ListGuardrailOverrides

Fields of `GuardrailOverride`:

- `resource.kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `resource.name`: string
- `subject.kind`: one of `SUBJECT_KIND_GROUP`, `SUBJECT_KIND_SERVICE_ACCOUNT`, `SUBJECT_KIND_USER`
- `subject.name`: string
- `max_concurrent_per_user`: number
- `rate_per_user.requests`: number
- `bypass_shared`: `true` or `false`
- `mcp_logs_max_rows`: number
- `mcp_logs_max_bytes`: number
- `max_streams_per_user`: number
- `max_stream_bytes_per_minute`: number
- `max_stream_targets`: number
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `timeout`, `max_time_range`.

`rate_per_user.period` cannot be filtered on.

### ListSystemGuardrailOverrides

Fields of `SystemGuardrailOverride`:

- `subject.kind`: one of `SUBJECT_KIND_GROUP`, `SUBJECT_KIND_SERVICE_ACCOUNT`, `SUBJECT_KIND_USER`
- `subject.name`: string
- `api_rate_per_user.requests`: number
- `mcp_rate_per_user.requests`: number
- `create_time`: time, RFC 3339
- `update_time`: time, RFC 3339
- `manager`: string

Not filterable: `etag`, `api_rate_per_user.period`, `mcp_rate_per_user.period`.

### ListGuardrailUsage

Fields of `GuardrailUsage`:

- `resource.kind`: one of `RESOURCE_KIND_CONNECTION`, `RESOURCE_KIND_GLOBAL`, `RESOURCE_KIND_SERVICE_ACCOUNT`, `RESOURCE_KIND_SOURCE`
- `resource.name`: string
- `counter`: one of `GUARDRAIL_COUNTER_CONCURRENT`, `GUARDRAIL_COUNTER_CONCURRENT_PER_USER`, `GUARDRAIL_COUNTER_RATE`, `GUARDRAIL_COUNTER_RATE_PER_USER`, `GUARDRAIL_COUNTER_STREAMS`, `GUARDRAIL_COUNTER_STREAMS_PER_USER`
- `subject.kind`: one of `SUBJECT_KIND_GROUP`, `SUBJECT_KIND_SERVICE_ACCOUNT`, `SUBJECT_KIND_USER`
- `subject.name`: string
- `used`: number
- `limit`: number
- `oldest_start_time`: time, RFC 3339
- `reset_time`: time, RFC 3339
- `has_override`: `true` or `false`

Not filterable: `token_slugs`, `period`.

<!-- end of generated fields -->
