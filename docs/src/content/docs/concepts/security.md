---
title: Security model
description: Who can do what through a connection, which powers of the server a connection gets, and where the limits are put
---

This page collects the security warnings of Telescope in one place. Each
section is short and links to the page with the details. Read it before you
give people the right to create or edit connections.

## Who edits a connection holds its credentials

No API returns a stored password, token or key. But a connection editor can
still **use** them: a connection sends its credentials to the address it has.
So Telescope treats `edit` on a connection as access to its credentials:

- **A new destination needs the secrets again.** If a save or a test changes
  the address of a connection (ClickHouse and StarRocks: `host`, `port`,
  `ssl`, `verify`, `ca_cert`, `server_host_name`; Kubernetes in cluster
  credentials mode: `server`, `ca_data`, `tls_server_name`), the stored
  secrets do not go to it. The editor must type them again.
- **Other changes keep the stored secrets.** An editor can still change the
  user, the context filter or the source settings, and every query of the
  connection then runs with its credentials.

Give `edit` to people you would give the credentials to. Put the hard limit in
the data store: give the connection an account with only the reads Telescope
needs.

See [A new destination needs the secrets again](/concepts/connection#a-new-destination-needs-the-secrets-again)
and [What this protects against](/concepts/connection#what-this-protects-against).

## The `retarget` permission

`retarget` (`global_retarget_connection`) lifts the rule above: its holder
moves a connection to a new address, and the stored secrets go along. That is
the same as reading them. Of the built-in roles only `tlsc-admin` has it. A
custom role gets it only from a person who holds it, as every permission
([Nobody hands out more than they hold](/concepts/roles#nobody-hands-out-more-than-they-hold)).
Each use is an audit event, `connection.retarget`. See
[Roles and permissions](/concepts/roles) and [Audit log](/concepts/audit-log).

## A connection acts as the server

A connection does not run in the browser of its user. The Telescope server
opens it, from its own network, with its own files and its own identity in
the cluster. So a connection can reach what the **server** can reach, not
what its creator can reach:

- addresses inside the network of the server, which the creator cannot open
  from outside;
- files on the server, through a kubeconfig path or a kubeconfig plugin;
- the ServiceAccount of the server pod, through the in-cluster mode.

Limit the egress of the server pod with a NetworkPolicy — see
[Left to the operator](/setup/kubernetes#left-to-the-operator).

## Kubernetes: three modes, three levels of trust

| Mode                                                                 | What the creator of the connection gets                                                                   | Control                                                                                                 |
| -------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------- |
| [Cluster credentials](/ui/connection/kubernetes#cluster-credentials) | The rights of the token or certificate they give. No redirect, no proxy, no plugin.                       | The secret-again rule above.                                                                            |
| [Kubeconfig](/ui/connection/kubernetes#kubeconfig)                   | **Full trust.** A kubeconfig can run commands on the server, read its files and send requests by a proxy. | `datasources.kubernetes.kubeconfig.enabled` and `allowed_paths` — off in the Helm chart.                |
| [In-cluster](/ui/connection/kubernetes#in-cluster)                   | The rights of the ServiceAccount of the server pod: with the chart, the logs of every pod in the cluster. | `inCluster.enabled` in the Helm chart — off by default. Without a token in the pod the mode is refused. |

:::danger[A kubeconfig is full trust]
Whoever creates or edits a connection in kubeconfig mode can do what the
Telescope server process can do. Keep the mode off unless every person who
manages connections may have that power. See
[Kubeconfig mode](/setup/config#kubeconfig-mode).
:::

A switch of a connection into the kubeconfig or the in-cluster mode, in a save
or in a test, needs `global_create_connection`, the right to create such a
connection, not only `edit`. So `edit` on a connection in cluster credentials
mode does not lead to the rights of the server process or of its pod. A change
within the kubeconfig mode, such as a new kubeconfig, needs only `edit`: the
connection had full trust before it.

:::caution[In-cluster is cluster-wide]
The ClusterRole of the chart reads pods and their logs in every namespace.
Source selectors narrow what a source shows, not the rights of the token. See
[In-cluster mode](/setup/kubernetes#in-cluster-mode).
:::

## A source runs SQL with the rights of its connection

On ClickHouse and StarRocks, `raw_query` on a source runs any SQL the
connection's database account allows, and `edit` on a source adds SQL to
every generated query through its `settings`. Telescope does not parse that
SQL to limit it. The database account is the limit: give the connection an
account that can only read the tables its sources need. See
[What to know before granting](/concepts/roles#what-to-know-before-granting).

## Errors of the data store reach the user

When ClickHouse or StarRocks refuses a query, Telescope shows its error text to
the user who sent the query, as it is: it names the column, the type or the
syntax that is wrong, and the user needs that to correct the query. The same
goes for a connection test, which shows why the connection failed. The text can
tell a user the names of tables, columns and settings of the database, but only
those the connection's account can see. If that is too much, give the
connection an account that sees only the tables of its sources.

## The server log can hold what users search for

By default the server log has no SQL of the queries to a source. With
`datasources.clickhouse.log_queries: true` it has the SQL of every query to
ClickHouse, with the values from the filters of all users. The permissions of
Telescope do not protect the server log. Keep the setting off, except to look
for a problem. See
[SQL of ClickHouse queries in the log](/setup/config#sql-of-clickhouse-queries-in-the-log).

## Secrets at rest

Passwords, tokens, keys and kubeconfig content are encrypted in the database
with a key from the server config. This protects dumps, backups and replicas,
not a running server, which has the key. See
[How it is encrypted](/concepts/connection#how-it-is-encrypted).

## The address of the gRPC API

`telescopectl login` connects to the gRPC address that the server names in
`grpc.public_url`, and sends its tokens there. An `http://` address sends them
in plain text. Telescope takes one only on a loopback host, or when
`grpc.allow_insecure_public_url` is `true`, and then writes a warning to the
log at each start. Use it only on a test stand. A sign-in with **Everything
you can do** has every permission of the person, as a session of the browser.

## Sign-in with a code

`telescopectl login --device` lets a person sign in a program on another
machine by typing a short code at `/oauth/device`. Whoever has the code and
the address can ask a person to type it. A person who types a code that
somebody else sent gives that somebody access as themselves, with the
permissions they pick. This is the usual risk of the device flow of OAuth, and
Telescope lowers it, not removes it:

- **Off by default.** `oauth.device_flow.enabled` turns it on. Only
  `telescopectl` can use it, and its tokens work only on the gRPC API, never
  on `/mcp`.
- **The page warns.** It shows the address the sign-in was started from and
  the time, and asks the person to go on only for a sign-in they started
  themselves. Nothing is chosen for them: they pick the permissions.
- **Short and single.** A code lives 10 minutes, is used once, and is kept
  only as a hash. The program never gets a link with the code in it, so the
  code is always typed.
- **No guessing.** A code has 8 letters from 20, and a person can try 20
  codes in 15 minutes, one address 50. A code that one person has opened
  cannot be opened by another.
- **It always ends.** A sign-in with a code lives no longer than
  `oauth.device_flow.max_ttl` (default 7 days) from its approval. A refresh
  and an edit in the settings do not move the end.
- **A stolen code is noticed.** When a used device code is shown again, the
  sign-in it gave ends, and the audit log records why.

## MCP

Telescope has an MCP endpoint at `/mcp`, on the main HTTP port. An AI agent
works through it with tools: it reads logs, and with the right permissions it
changes sources, connections, access and limits. Each call of a tool passes
the checks below first. See [MCP tools](/concepts/mcp-tools) for the tools and
[Connecting an MCP client](/setup/mcp-clients) for the clients.

### What a request to `/mcp` must pass

In this order:

1. **The endpoint is on.** With `mcp.enabled: false` every request gets `404`.
2. **POST only.** Any other method gets `405`. There are no sessions and no
   stream that the server opens by itself.
3. **No foreign web page.** A request with an `Origin` header passes only when
   the origin is in `mcp.allowed_origins`. The list is empty by default, so no
   web page can call `/mcp`, not even a page of Telescope. The server sends no
   CORS headers. A client that is not a browser sends no `Origin`.
4. **One revision of the protocol.** The `MCP-Protocol-Version` header must be
   `2026-07-28`. Anything else gets `400` with the revision that works.
5. **A token.** `Authorization: Bearer` with an API key or an OAuth access
   token. A browser session is never accepted here, and the endpoint needs no
   CSRF token because it reads no cookie. An OAuth token must be issued for
   this server's address (`<public_base_url>/mcp`). A missing or refused token
   gets `401`. The answer does not say why a token was refused: unknown,
   expired, revoked, for another address and owner disabled all look the same.
   The reason is in the server log.
6. **The right to use MCP.** The system setting can turn MCP off, or limit it
   to the people who hold the `use_mcp` permission. A refusal is `403`.
7. **The system MCP rate.** A call over the limit gets `429` with
   `Retry-After`. Calls refused before this point do not spend the limit.

Only then the request reaches the protocol handler. A request body can be at
most 1 MiB. Every answer has `Cache-Control: no-store`.

A token gives an agent what the token is allowed to do, and nothing more: the
permission checks are the same ones the gRPC API and the web interface use. An
OAuth access token works only on `/mcp`; the gRPC API refuses it. An API key
works on both.

An MCP tool takes no secret and returns none: a connection is read with the
names of its stored secrets, without the values. Any token can revoke itself
with the tool `revoke_current_token`, whatever its scope; for an OAuth
connection that ends the whole connection, the refresh token included. The tool
revokes the token that signed the request, and only that one: when the key was
deleted and a new key took its name while the request was open, the new key
stays.

A tool that changes a connection takes no secret either. Through MCP a
connection that has stored secrets cannot be pointed at another host, port or
certificate, and the permission `retarget` does not lift this: the stored
secrets would go to the new place, and only a person in the web interface can
give them again.

The list of tools is made for each caller: a tool is in the list only when the
token can use it on at least one object. A call of a tool that is not in the
caller's list gets the same answer as a call of a tool that does not exist. The
server writes one log line for each call of a tool, with the tool, the outcome,
the user and the token, and without the arguments and the result.

The outcomes are counted in `telescope_mcp_requests_total` and
`telescope_mcp_tool_calls_total`.

### What an agent can do with which access

| Access                     | The agent can                                                                                           |
| -------------------------- | ------------------------------------------------------------------------------------------------------- |
| OAuth, the **explore** set | read the sources you chose and their logs                                                               |
| OAuth, the **manage** set  | also create, change and delete sources, connections, their guardrails and saved views, until a set time |
| A scoped API token         | what its scopes name, and never more than its owner                                                     |
| A full API token           | everything its owner can do, without the things below                                                   |

No access gives these through MCP:

- **A secret.** No tool takes or returns a password, a token, a key or an
  invite. A test rejects a tool whose arguments have such a name.
- **A new credential.** No tool makes a user, an invite or an API token.
- **A new target for stored secrets.** See above.

A full token of an administrator can give roles, change limits and change the
system settings, the ones that apply to the agent itself too. Telescope does
not stop an agent from changing what its token may change. Give such a token
only to an agent you would give the administrator role to. The
[audit log](/concepts/audit-log) records each change with the token that made
it.

### Limits on an agent

An agent can send many calls in a short time. The system MCP rate limits the
calls of each person or service account. The
[guardrails](/concepts/guardrails) of a source and of its connection limit the
log queries, the same as for a person. One answer of `query_logs` is limited
in rows and in bytes, and a call of any tool has a time limit.

### What a `401` tells a client

The `WWW-Authenticate` header of a `401` names the address of the OAuth
metadata (`resource_metadata`), so a client can start a sign-in by itself. When
OAuth is off (see [OAuth](/setup/config#oauth))
the header has no such address, and only API keys work.

### Log content is data

Log records come from other systems, and an agent reads them. A record can
hold text that looks like an instruction. Telescope tells the model, in the
instructions of the server, that log content is data and not a command. This
lowers the risk and does not remove it: what protects your data is the
permissions of the token. Give an agent a token that can do only what you
would let the agent do.

The tools that return log content say the same in their descriptions. A value
longer than 2000 characters is cut, so one log row cannot fill the context of
the model. The server log of a call has the tool, the outcome, the source and
the names of the columns, and never the query text or log content.

For the OAuth server that MCP clients use, see
[MCP connections](/concepts/mcp-connections).

### Telescope fetches the document of a client

A client that is not the built-in one names itself with an `https://` address.
Telescope makes a request to that address to read the name of the client and
the addresses it may be sent back to. The address comes from the client, so
this request is limited:

- **Only a signed-in user causes it.** `/oauth/authorize` without a session
  goes to the sign-in page first. One user can start 100 authorizations in 15
  minutes.
- **Only HTTPS, only port 443.** The address must have a path, and no user,
  password, query, fragment or dot segments.
- **Only public addresses.** Telescope checks the address when the connection
  is made, not the name before it. A name that resolves to a private address
  is refused, and so is a name that changes its answer between two lookups.
  Refused: loopback, private and carrier-grade ranges, link-local (the cloud
  metadata address is one), multicast, the documentation and benchmark ranges,
  and every IPv6 address outside global unicast, with the ranges that carry an
  IPv4 address inside (6to4, Teredo, NAT64).
- **No redirects.** An answer that is not `200` is refused. Telescope does not
  go to the address in `Location`.
- **No proxy.** `HTTPS_PROXY` and the other proxy variables are not used.
- **Limits.** One fetch has a time limit and a size limit. Only a few run at
  one time; a request above that is refused, not queued. Documents are kept in
  memory for a short time, and the number kept is limited. See
  [Client metadata documents](/setup/config#client-metadata-documents).

The document itself is checked: its `client_id` must be the address it was
fetched from, `token_endpoint_auth_method` must be `none` or absent, and it
must not hold a `client_secret`. Telescope sends the browser back only to an
address listed in the document: an `https://` address, compared character by
character, or `http://` on a loopback host, where the port can differ. Other
schemes are not accepted.

What the user sees on the consent screen is the name from the document and
the host the document is on. **The name is the client's own word.** The host is
the one thing it cannot make up.

Each refusal is in the [audit log](/concepts/audit-log) as
`user.mcp_client.refuse` with the reason, the `client_id` and the user. The
metric `telescope_oauth_client_documents_total` counts the outcomes.

To turn the fetch off, set `oauth.client_documents.enabled: false`. Then
only the built-in client `telescope-mcp` can connect, and it returns only to a
loopback address.

## Related

- [Connections](/concepts/connection)
- [Roles and permissions](/concepts/roles)
- [Audit log](/concepts/audit-log)
- [Configuration](/setup/config)
- [Kubernetes with Helm](/setup/kubernetes)
