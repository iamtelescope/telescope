---
title: MCP connections
description: How an MCP client gets access to Telescope as you - the consent screen, the two sets of permissions, and how to change or revoke a connection
---

An MCP client - an assistant, an editor, a command-line tool - works in
Telescope **as you**. It gets its access through OAuth: the client sends your
browser to Telescope, you say what it may do, and Telescope gives the client
tokens of its own. The client never sees your password, and what it holds is
an **MCP connection** that you can end at any time.

:::note[When this is on]
The OAuth server is on when `http.public_base_url` is `https://`, or `http://`
on a loopback host. See
[OAuth](/setup/config#oauth).
:::

## The consent screen

<img src="/_assets/ui/mcp_consent_light.png" alt="The consent screen of an MCP connection" class="shot-light" />
<img src="/_assets/ui/mcp_consent_dark.png" alt="The consent screen of an MCP connection" class="shot-dark" />

The client opens Telescope in your browser. If you are not signed in, you sign
in first. Then Telescope shows one page with one question, and nothing of the
application around it.

The page says:

- **Who asks.** A client that names itself is shown by its name and by the
  host its description is on. The name is the client's own word; the host is
  not. Check that the host is the one you expect. A program on your own
  computer is shown as **A local program**: Telescope cannot tell one local
  program from another. Go on only if you started the connection yourself,
  just before.
- **Where the answer goes.** The full address the browser is sent to after
  your answer. For a local program this is an address on your computer
  (`http://127.0.0.1:…` or `http://localhost:…`).
- **Name.** How you tell this connection from your others. Give it one when
  you have more than one agent: every local program has the same name of its
  own. An empty field means the name of the client.
- **What it may do.** One of two sets of permissions - see below.
- **Access until.** When the connection ends.

**Allow** sends the browser back to the client with a one-time code. **Deny**
sends it back with a refusal. A request stays open for a short time and is
answered once. An old, answered or foreign request shows an explanation and no
form; start again from the client.

Telescope sends this page with a policy that forbids other sites to show it in
a frame. This holds for every spelling of the address, and also when
`http.frame_ancestors` lets a portal embed the rest of Telescope. The page
checks for a frame itself too: inside one it shows no request and no buttons.

## The two sets

You do not build a list of permissions. You pick a set, and Telescope makes the
list.

| Set         | The client can                                                                                                      | Sources                     | Access until                |
| ----------- | ------------------------------------------------------------------------------------------------------------------- | --------------------------- | --------------------------- |
| **Explore** | read sources and search their logs (`read`, `use`). It sees no connections and changes nothing                      | all, or the ones you choose | no end, or a time you pick  |
| **Manage**  | everything in Explore, and create, change and delete sources and connections, with their guardrails and saved views | all sources and connections | a time you pick, always set |

- **Manage always ends.** The form starts on 24 hours, and you can pick a
  longer time. The longest time is `oauth.manage_max_ttl` (default `720h`,
  30 days; an administrator can set up to one year).
- **Dangerous permissions are marked.** `edit` on a source is in Manage with a
  mark: a person who can edit a source can change what it reads.
- **Raw SQL is a separate choice.** `raw_query` is not in either set. It is a
  checkbox, off by default, and only Manage has it.
- **Never in a set:** granting roles, users, groups, roles, service accounts,
  API tokens, and moving a connection to another target (`retarget`).
- **What you do not hold, the client does not get.** A permission of the set
  that you do not hold is shown as such and is left out.

## What the connection can reach

The client cannot change what its connection may do. Only you can, in the
settings: see [Changing a connection](#changing-a-connection).

"All sources" follows you. On each request Telescope takes the permissions of
the connection and the permissions you hold at that moment, and the client
gets only what is in both. If you lose a role, the client loses it on the next
request. If you get access to a new source, an "all sources" connection reaches
it too.

## Changing a connection

**Settings → MCP connections** lists your connections, and the sign-ins of
`telescopectl` too: the name and the client, the set, what it reaches, when it was made, when it was last used, and
when it ends.

**Edit** opens the form of the consent screen with the values of the
connection. You can change its name, its set, raw SQL, its sources and the end
of access. Examples: add a new source to a connection that has chosen sources,
or move a connection from Explore to Manage for one hour.

- **The rules are those of the consent screen.** You cannot give what you do
  not hold, and Manage always has an end, not later than
  `oauth.manage_max_ttl` from now.
- **The client goes on working.** It keeps its tokens and does not connect
  again. It has the new permissions with its next request. When you take a
  permission away, it is gone with the next request too.
- **Access until.** **Keep** leaves the end as it is. Another choice counts
  from now.
- **The address does not change.** A new name does not change the slug of the
  connection.
- **Only a person changes a connection.** There is no MCP tool for it. The
  gRPC API has `OAuthGrantService`, but it needs `manage_own_tokens`, which no
  set of an MCP client holds: a client cannot give itself more.

## Revoking a connection

**Revoke** ends a connection at once. The client must ask for access again.

A connection also ends when:

- the time under **Access until** comes;
- the client does not use it for `oauth.refresh_token_ttl` (default
  `720h`);
- the client revokes it itself;
- an administrator resets your password with token revocation, or makes a new
  invite for you;
- a refresh token or a one-time code is shown a second time. Telescope reads
  this as a stolen token and revokes the connection.

While your account is disabled, your connections do not work.

Only you see, change and revoke your connections. An administrator does not see them;
their tools are the password reset and disabling the account.

The [audit log](/concepts/audit-log) records each approval, each connection
made, each change with what was before and after, and each one revoked, with
the reason.
