---
title: Running Telescope behind a reverse proxy at a subpath
description: How to serve Telescope under a URL subpath with http.public_base_url
---

By default, Telescope is served at the root path (`/`). To run it under a subpath —
for example `https://example.com/telescope/` — put the subpath in
`http.public_base_url`.

## Config changes

```yaml
http:
  addr: ':9898'
  public_base_url: 'https://example.com/telescope'
```

That single value is the whole configuration. It carries the public origin and
the subpath together, so the OAuth `redirect_uri` and the UI prefix are always
derived from the same source and cannot drift apart. Its scheme also decides the
`Secure` flag on the session and CSRF cookies: an `https://` URL sets it.

:::caution[Behind an HTTPS proxy, always set `public_base_url`]
Telescope cannot see that the proxy in front of it terminates TLS. Without an
`https://` `public_base_url`, the cookies go out without `Secure` and a browser
will send them over plain HTTP too. This holds at the root path as well, not
only under a subpath.

The value must be the exact address in the browser: the scheme, the host and
the port. Telescope refuses a request that changes things when it comes from a
page of another origin, and without a public address it takes the origin to be
`http://` with the `Host` of the request. So behind an HTTPS proxy without
`public_base_url`, every change in the web interface gets `403`.
:::

The path must start with `/` and must not have a trailing slash, percent-encoding,
`..` segments, a query, or a fragment.

:::note[Upgrading from an older release]
`frontend.base_url` still works and still means the same thing, so existing
configs keep running. It is deprecated: prefer `http.public_base_url`. Setting
both to _different_ values is a startup error rather than a silent surprise.
:::

## Reverse proxy configuration

The proxy must **strip the prefix** before forwarding. In nginx that is the
trailing slash on `proxy_pass`:

```nginx
location /telescope/ {
    proxy_pass http://127.0.0.1:9898/;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_http_version 1.1;
}
```

Note the trailing slash on **both** `location /telescope/` and
`proxy_pass http://127.0.0.1:9898/`. Without it nginx forwards `/telescope/...`
unchanged and every request 404s, because Telescope's routes are registered at
the root.

The `X-Forwarded-For` header above is ignored until you say which proxies may
set it. Without that, every request looks like it comes from the proxy, so
sign-in rate limiting buckets all users together and audit logs record one
address for everyone:

```yaml
http:
  trusted_proxies: ['127.0.0.1']
```

List the addresses or CIDRs of your own proxies only. Trusting a range wider
than that lets a caller forge the header and pick their own bucket.

Kubernetes liveness and readiness probes need no change: they reach the pod
directly, not through the proxy, so they keep using `/healthz` and `/readyz`.

## OAuth under a subpath

An MCP client that signs in with OAuth first reads a metadata document from the
server. Telescope serves it at every address the standards name:

| Document             | Addresses, as Telescope sees them                                                                                                    |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| Authorization server | `/.well-known/oauth-authorization-server`, `/.well-known/oauth-authorization-server/<anything>`, `/.well-known/openid-configuration` |
| Protected resource   | `/.well-known/oauth-protected-resource`, `/.well-known/oauth-protected-resource/<anything>`                                          |

With the `location /telescope/` block above, a client reaches them under the
prefix, for example
`https://example.com/telescope/.well-known/openid-configuration`. A client that
follows the MCP specification tries that address, so no more configuration is
necessary.

The first address of RFC 8414 is different: it is at the root of the host, with
the prefix at the end
(`https://example.com/.well-known/oauth-authorization-server/telescope`). The
`location /telescope/` block does not match it. If a client tries only that
address, add one more block. It forwards the path unchanged:

```nginx
location ~ ^/\.well-known/oauth-(authorization-server|protected-resource)/telescope {
    proxy_pass http://127.0.0.1:9898;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

OAuth is on only when `http.public_base_url` is set; see
[OAuth for MCP clients](/setup/config#oauth-for-mcp-clients).

## How it works

Telescope never sees the prefix — the proxy removed it. What changes is every
URL Telescope hands _back_ to the browser:

- **The SPA.** The server injects `<base href="/telescope/">` and
  `window.__TELESCOPE_BASE__` into `index.html` as it is served. The React
  bundle's assets are built with relative URLs, so `<base>` retargets them; the
  router takes its `basename` and the API client its request prefix from the
  global.
- **The auth pages.** The prerendered login, logout and signup pages render
  their form actions and logo through the same prefix.
- **Redirects.** Post-login landing, the `next` parameter on an unauthenticated
  redirect, and the OAuth post-callback landing all point through the prefix.
- **Cookies.** The session and CSRF cookies are scoped `Path=/telescope`, so a
  Telescope at a subpath does not collide with another app on the same host.
  The GitHub and OIDC flow cookies are scoped to the callback path _as the
  browser sees it_ — without this, the browser never sends them back and every
  SSO login fails with "oauth state expired".

Because the prefix is applied at request time rather than at build time, the same
prebuilt binary runs at the root or at any subpath with no rebuild.
