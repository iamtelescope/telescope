---
title: Connecting an MCP client
description: How to connect Claude Code, Cursor, Codex, Claude.ai, ChatGPT or your own agent to the Telescope MCP server, with OAuth or with an API token
---

Telescope has an MCP server at `<public_base_url>/mcp`, on the main HTTP port.
This page shows how to connect a client to it. In the examples the address is
`https://telescope.example.com/mcp`.

## Before you start

<img src="/_assets/ui/mcp_connect_light.png" alt="The Connect a client block in the settings" class="shot-light" />
<img src="/_assets/ui/mcp_connect_dark.png" alt="The Connect a client block in the settings" class="shot-dark" />

- **The transport.** Streamable HTTP, without sessions. The server speaks one
  revision of the protocol, `2026-07-28`. A client that does not know this
  revision gets `400` with the revision that works. Update the client.
- **Who may use MCP.** The system setting `mcp_access` can limit MCP to the
  people who hold `use_mcp`, or turn it off. A refusal is `403`.
- **Two ways to sign in.** Pick one:

| Way           | The client holds                                   | Use it for                                |
| ------------- | -------------------------------------------------- | ----------------------------------------- |
| **OAuth**     | an MCP connection that you allow in the browser    | a client that a person uses               |
| **API token** | a token that you make in **Settings → API tokens** | a robot, a script, a client with no OAuth |

OAuth is on when `http.public_base_url` is `https://`, or `http://` on a
loopback host. See
[OAuth for MCP clients](/setup/config#oauth-for-mcp-clients). With OAuth you
pick the permissions on the consent screen: see
[MCP connections](/concepts/mcp-connections).

**Settings → MCP connections** shows the commands for Claude Code and Codex
with the address of your server already in them, for OAuth or, when OAuth is
off, for an API token.

Telescope has no dynamic client registration. A client names itself in one of
two ways:

- **A program on your computer** uses the built-in client ID `telescope-mcp`.
  It returns to a loopback address, on any port.
- **A hosted client** uses an `https://` address as its client ID (a Client ID
  Metadata Document). Telescope fetches the document from that address.

For an API token, make a **scoped** token with only what the agent needs. A
token that reads the logs of two sources needs `read` and `use` on those
sources, and nothing else. See
[Service accounts and API tokens](/concepts/service-accounts#api-tokens).

:::caution
The menus and commands of the clients change. The steps below were correct
when this page was written. When a step does not match, use the documentation
of the client: you need "a remote MCP server over HTTP" with the address, and
OAuth with the client ID above or an `Authorization: Bearer` header.
:::

## Claude Code

With OAuth:

```bash
claude mcp add --transport http --client-id telescope-mcp telescope https://telescope.example.com/mcp
```

Then run `/mcp` inside Claude Code and sign in. The browser opens the consent
screen of Telescope.

With an API token:

```bash
claude mcp add --transport http telescope https://telescope.example.com/mcp \
  --header "Authorization: Bearer tlsc_…"
```

`/mcp` shows the state of the server. `claude mcp list` shows it from the
shell.

## Cursor

Add the server to `~/.cursor/mcp.json`, or to `.cursor/mcp.json` in a project:

```json
{
  "mcpServers": {
    "telescope": {
      "url": "https://telescope.example.com/mcp",
      "headers": { "Authorization": "Bearer tlsc_…" }
    }
  }
}
```

Without `headers` Cursor starts OAuth by itself.

## Codex

With OAuth:

```bash
codex mcp add telescope --url https://telescope.example.com/mcp --oauth-client-id telescope-mcp
codex mcp login telescope
```

With an API token, put the token in an environment variable and name the
variable in `~/.codex/config.toml`:

```toml
[mcp_servers.telescope]
url = "https://telescope.example.com/mcp"
bearer_token_env_var = "TELESCOPE_TOKEN"
```

`/mcp` in Codex shows the state of the server.

## Claude.ai

Claude.ai connects from the cloud of Anthropic, not from your computer. So
Telescope must be reachable from the internet, on HTTPS and port 443.

1. Open **Customize → Connectors**, then **Add custom connector**. In a Team
   or Enterprise plan an owner adds it in **Organization settings →
   Connectors**.
2. Give the address `https://telescope.example.com/mcp`.
3. For the sign-in method pick **OAuth** with the OAuth client of Claude
   (CIMD). To use an API token, pick **API key**, sent as
   `Authorization: Bearer`.
4. Select **Connect**. The consent screen of Telescope shows the name of the
   client and the host its description is on.

## ChatGPT

ChatGPT also connects from the cloud, so Telescope must be reachable from the
internet on HTTPS. ChatGPT signs in with OAuth only. It has no field for an
API token.

1. Add a custom MCP server in ChatGPT and give the address
   `https://telescope.example.com/mcp`.
2. Pick **OAuth** for the authentication.
3. Allow the connection on the consent screen of Telescope.

The connection works only when ChatGPT names itself with a client ID that is
an `https://` address. A client that needs dynamic client registration cannot
connect.

## Your own agent

An agent of your own sends the API token of a
[service account](/concepts/service-accounts) in each request:

```http
POST /mcp HTTP/1.1
Host: telescope.example.com
Authorization: Bearer tlsc_…
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2026-07-28
```

With the Go SDK (`github.com/modelcontextprotocol/go-sdk`):

```go
type bearer struct{ token string }

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
    req = req.Clone(req.Context())
    req.Header.Set("Authorization", "Bearer "+b.token)
    return http.DefaultTransport.RoundTrip(req)
}

session, err := mcp.NewClient(&mcp.Implementation{Name: "my-agent", Version: "1"}, nil).
    Connect(ctx, &mcp.StreamableClientTransport{
        Endpoint:             "https://telescope.example.com/mcp",
        HTTPClient:           &http.Client{Transport: bearer{token}},
        DisableStandaloneSSE: true,
    }, nil)
```

The server opens no stream by itself, so the client needs no standalone SSE
stream.

## When the connection does not work

| The answer                   | The cause                                                                            |
| ---------------------------- | ------------------------------------------------------------------------------------ |
| `404` on `/mcp`              | `mcp.enabled` is `false`                                                             |
| `400`                        | the client speaks another revision of the protocol                                   |
| `401`                        | no token, or a token that is unknown, expired or revoked                             |
| `403`                        | `mcp_access` does not let this user in, or the request has a foreign `Origin` header |
| `429`                        | the system MCP rate; `Retry-After` says when to try again                            |
| `404` on the OAuth addresses | OAuth is off: see [OAuth for MCP clients](/setup/config#oauth-for-mcp-clients)       |
| a tool is not in the list    | the token cannot use the tool on any object                                          |

The reason of a `401` is in the server log, not in the answer.

## What a client cannot do

- **No secrets.** No tool takes or returns a password, a token or a key. A
  connection that needs a password is made by a person in the web interface.
  An agent can then make sources on it.
- **No new users, invites or API tokens.**
- **No new target for stored secrets.** Through MCP a connection with stored
  secrets cannot be moved to another host.

See [MCP tools](/concepts/mcp-tools) for what the tools do, and
[Security](/concepts/security#mcp) for the checks on each request.
