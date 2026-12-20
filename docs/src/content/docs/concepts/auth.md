---
title: Authentication & Authorization
description: Learn about authentication methods and RBAC permission model in Telescope
---

## Authentication

Telescope authenticates browsers with its own server-side sessions, and API clients with tokens. Both are stored in PostgreSQL; neither is a signed cookie you can forge offline.

The browser flow is:

- The user provides credentials (username and password) or logs in through GitHub or an OpenID Connect provider.
- The server verifies the credentials, creates a session row, and sets the `sessionid` cookie.
- Every subsequent request is checked against that row.

Details worth knowing:

- The session key is 32 random bytes; only its SHA-256 hash is stored, so a database dump does not hand out live sessions.
- Sessions last 14 days from login. There is no sliding renewal — the clock starts at login and does not move.
- Local passwords are hashed with argon2id (64 MiB, 2 passes).
- The `csrftoken` cookie is deliberately **not** HttpOnly: the frontend reads it and echoes it in the `X-CSRFToken` header. See [CSRF](#csrf) below.
- When `http.public_base_url` is an `https://` URL, every cookie of Telescope has the `__Host-` prefix: `__Host-sessionid`, `__Host-csrftoken` and the cookies of a sign-in through a provider. Another host of the same domain, such as a sibling subdomain, cannot set such a cookie, so it cannot sign a user in to its own account. With `http.base_path`, the names also end in a short hash of the path.

### First user

A fresh installation has no users, so `/signup` is open and creates the first account. That account is added to an `admins` group bound to the global **Admin** role (`tlsc-admin`) — there is no built-in superuser, only role bindings, so the group can be edited like any other. As soon as one user exists the route closes and redirects to `/login` — there is no self-service registration afterwards. Further users are invited by anyone holding `global_create_user`, or arrive through GitHub or an OIDC provider.

If every admin has lost access (the `admins` group was deleted, or its last member removed), restore one from the server host:

```bash
telescope user grant-admin <username>
```

It adds the user to the `admins` group, recreating the group and its Admin binding if either is missing. `telescope user create --admin <username>` does the same for a new local user.

### Supported Authentication Methods

#### Local Authentication

Username and password, verified against the local user table. Always available unless a provider is forced (see below).

#### GitHub OAuth

OAuth 2.0 against GitHub. Enable it under `auth.providers.github`:

- `enabled`: gates both the `/login/github` routes and the login-page button
- `client_id` / `secret`: the GitHub OAuth App's credentials
- `organizations`: optional allowlist — login succeeds only for active members of at least one listed organization
- `default_group`: optional [slug](/concepts/identifiers) of a group that every GitHub user joins on each login; the server creates it at startup if it does not exist

The callback URL to register with GitHub is `<public_base_url>/login/github/callback`.

#### OpenID Connect

Any provider with an OIDC discovery document: Keycloak, Authentik, Microsoft Entra ID, Google, Dex, Okta and others. `auth.providers.oidc` is a list, so several providers can work at the same time. Each entry has:

- `slug`: the address of the provider. It is in the routes (`/login/oidc/<slug>`) and in the key of each user (`oidc:<slug>` and the `sub` claim), so it must not change later
- `name`: the text of the login-page button, "Sign in with …"; the slug when it is not set
- `icon` / `button_text`: the picture and the whole text of the button, when the defaults do not fit
- `issuer_url`: the issuer, exactly as the discovery document of the provider names it
- `client_id` / `client_secret`: the credentials of the client registered at the provider
- `scope`: space-separated scopes, must include `openid` (default: `openid profile email`)
- `pkce_enabled`: PKCE, on by default
- `redirect_uri`: overrides the derived `<public_base_url>/login/oidc/<slug>/callback`; usually omit it
- `username_claim`: the claim that gives the username; by default `preferred_username`, then a verified `email`
- `required_claims`: claims that the ID token must carry for the sign-in to be accepted
- `default_group`: as for GitHub, the slug of a group every user of the provider joins on login, created at startup
- `groups_claim` / `group_mapping`: the claim with the groups of the user at the provider, and which of them gives which Telescope group

Each sign-in is checked with `state`, a `nonce` bound to the ID token and, unless turned off, PKCE. The ID token must be signed by a key of the provider and issued for this client. Telescope reads claims from the ID token only.

A sign-in that fails ends on the login page, with a sentence for the user and a closed block of details for the administrator: an error code, the provider, the status, the time and the request id of the server log.

`required_claims` is how access is limited for a provider that signs anybody in. Each claim listed must be equal to one of its allowed values or, for a list claim, contain one of them. A user who does not meet them is refused with `403`, and no account is made.

For the groups named in `group_mapping`, the provider owns the membership: each sign-in adds the user to the mapped groups that the claim gives and removes the user from the mapped groups that it does not give. Other groups are not touched. The server creates the groups of the mapping at startup, without roles; it never creates a group from a value of the claim.

[Sign in with an OIDC provider](/howto/oidc) has the steps and the settings for each common provider.

Group assignment on login is what makes provider users useful without hand-granting each one: bind roles to the groups once, and everyone arriving through the provider inherits them.

### Forced Authentication

Set `force_auth_provider` to `github` or to `oidc:<slug>` to auto-submit the login page to that provider and hide the local form. The named provider must be enabled.

This is a convenience control, not an access control: it saves ordinary users a click, and it does not close the local password endpoint. `POST /login` keeps accepting a correct local username and password whether or not a provider is forced. What narrows local access is `allowed_local_users`, below.

### Allowed Local Users

Whenever `force_auth_provider` is set, `allowed_local_users` is required and must be non-empty — the server refuses to start otherwise. Only the usernames it lists may sign in with a local password; every other local account is rejected before its password is even checked.

```yaml
auth:
  force_auth_provider: 'oidc:keycloak'
  allowed_local_users: ['telescope']
  local_login_path: 'emergency-abc123'
```

Usernames are matched exactly, including case, the same way Telescope stores them. The list is deliberately config-only: nothing reachable from inside the running application can extend it. The one exception is first-run setup — when the database has no users at all, `/signup` still creates the first account.

Note what this does and does not buy you. It shrinks local sign-in to the accounts you name, which is what makes an emergency account safe to keep. It cannot give you true SSO enforcement: an account on the list still authenticates with its own password, outside your provider's MFA and deprovisioning.

### Emergency Local Login

When a provider is forced the local form is hidden, and you may still need it — the provider is down, or the last admin is locked out. Configure `local_login_path` to serve that form at a path of your choosing:

```yaml
auth:
  force_auth_provider: 'oidc:keycloak'
  allowed_local_users: ['telescope']
  local_login_path: 'emergency-abc123'
```

The form is then reachable at `https://yourapp.com/login/emergency-abc123`.

This URL:

- Shows the standard username/password form
- Renders it without the forced provider's auto-submit
- Redirects to the regular login page if the path does not match or is not configured

The path is a convenience for reaching the form, not a credential. It grants nothing on its own: the same credentials work at the ordinary `/login` with or without it, and `allowed_local_users` plus the password are what actually decide the outcome.

### Sign-in Throttling

Every credential-checking endpoint — `/login`, `/login/<path>`, `/set-password` and `/signup` — is rate limited. Only **failed** attempts count, in a 15-minute window:

- 10 per username from one client address. Failures from one address refuse only that address, so an attacker on a single address cannot lock the owner out from another.
- 100 per username from all addresses together, a ceiling on guessing one account from many addresses. Reaching it refuses that username everywhere, the owner included, so an attacker with ten or more addresses can lock an account out until the window ends.
- 300 per client address, whatever the username.

The counters are checked before the password, so a full counter refuses the right password too: `429` with `Retry-After`, never a sign-in. The refusal ends with the window, and it never disables the account or touches sessions that are already open: someone signed in stays signed in. A successful sign-in clears that username's counter for its address and its overall ceiling. Charging successes too would mean ordinary use spent the allowance, which matters because everyone behind one NAT shares an address, and shares its per-username counter too: ten failures for a username from behind the NAT refuse it to everyone there.

Behind a reverse proxy without `http.trusted_proxies`, every client appears to have the proxy's address, so the per-address limits act on everyone at once: 10 failures for a username from anywhere refuse that username to all of them.

The counters live in Postgres, so the limit is a property of the installation rather than of one replica. If Postgres is unreachable the attempt is refused rather than waved through, with `503` "Sign-in is unavailable" rather than `429`; the cause is in the server log (`auth: login attempt lookup failed`). Independently, each server process caps how many password hashes it computes at once, which bounds the memory a burst of sign-ins can claim.

Both failed and successful attempts are logged with the username, client address and a reason. Behind a reverse proxy, set `http.trusted_proxies` or every attempt appears to come from the proxy — see [Running behind a reverse proxy](/howto/reverse-proxy).

### API tokens

Non-browser clients use the [gRPC API](/api) with an `authorization: Bearer tlsc_…` header instead of a session. A token belongs to a user or a [service account](/concepts/service-accounts), and carries at most its owner's permissions: a **full** token all of them, a **scoped** token only what its scopes list. Tokens can expire, record when they were last used, and are stored hashed like session keys. See [Service accounts and API tokens](/concepts/service-accounts).

`telescopectl login` signs a person in without a key: it opens the browser, the person signs in to Telescope as usual and chooses what the program may do, **Explore** (read sources and their logs) or **Everything you can do**. The program gets OAuth tokens for the gRPC API only, and refreshes them itself. Each sign-in is in **Settings → MCP connections** and in `OAuthGrantService`, where the person renames or ends it. This needs `grpc.public_url`; see [grpc](/setup/config#grpc).

`telescopectl login --device` does the same on a machine with no browser: the program shows a short code, and the person types it at `/oauth/device` in a browser on another machine. Such a sign-in always ends, at the latest after `oauth.device_flow.max_ttl`. It is off by default; see [Sign-in with a code](/setup/config#sign-in-with-a-code). A robot, such as a CI job, signs in with neither: it uses a key of a [service account](/concepts/service-accounts#the-first-token-from-the-command-line).

### CSRF

State-changing requests to the frontend API (`/ui/v1/`) must carry the `csrftoken` cookie's value in an `X-CSRFToken` header. The cookie is readable by JavaScript on purpose — that is the mechanism. The gRPC API takes no cookies, so it needs no CSRF header.

On `/ui/v1/` the token is read only from the header. A plain HTML form cannot set a header, so a form on another page cannot send such a request. The `_csrf` form field works only on the pages the server renders itself, such as sign-in.

The token pair is checked together with where the request came from. When a browser sends `Origin` (or, failing that, `Referer`) on an unsafe request, the whole origin must be Telescope's own: the scheme, the host and the port. When `http.public_base_url` is set, it is Telescope's own origin, and the only one: the `Host` of the request does not count. When it is not set, the own origin is `http://` with the host and port the request was sent to. Behind a proxy, set `http.public_base_url` to the exact address in the browser, with the scheme and the port. Another port or another scheme of the same host is another origin and is refused. To accept a page of another origin, list it in `http.csrf_trusted_origins`. An opaque origin is refused.

That second check is what a matching token pair cannot do on its own: the pair is a double submit with no server-side binding, so anything able to set a cookie on a parent domain — a compromised sibling subdomain, which `SameSite=Lax` does not isolate — could choose both halves. It cannot forge the origin.

Requests carrying neither header are not browsers, and fall through to the token check alone. Behind a proxy, forward the original `Host` (the nginx example in [Running behind a reverse proxy](/howto/reverse-proxy) does) or set `http.public_base_url`, or every request will look cross-origin.

## Authorization

Every action in Telescope needs a permission, and permissions come in roles:
**global** roles for the whole server, and **source**, **connection** and
**service account** roles for the one object they are granted on. A role goes
to a person, a group or a service account; a group's members hold its roles.
Telescope comes with built-in roles, whose slugs start with `tlsc-`, and lets
you make your own from the same permissions. Nobody can hand out, through a
role, a group or an account change, more access than they hold themselves.

[Roles and permissions](/concepts/roles) lists what each permission allows,
which permission each operation needs, the built-in roles, and how custom roles
and that rule work.

## Related Concepts

- [Roles and permissions](/concepts/roles) – Every permission, every built-in role, custom roles
- [Service accounts and API tokens](/concepts/service-accounts) – Accounts for automation, and how tokens are scoped
- [Users and access](/ui/users) – The screens that manage users, groups and grants
- [Connection](/concepts/connection) – Connection permission model
- [Source](/concepts/source) – Source permission model
