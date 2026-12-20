---
title: 'Auth and sessions'
description: 'DB-backed sessions, service accounts, API tokens and their scopes, password hashing, CSRF, the sign-in throttle, and the OAuth and OIDC providers.'
---

DB-backed sessions, an opaque session key in an `HttpOnly` cookie, password hashing on the server, and login/logout/signup served as small HTML pages by Go itself (so auth doesn't depend on the frontend bundle being built).

User/password, CSRF, GitHub OAuth, OIDC providers, API tokens, OAuth for MCP clients and sign-in throttling each have a section below. SAML, MFA and password reset are not implemented - see **What's NOT here** at the end.

## The user model

The shape in the schema, trimmed to the columns that the constraints mention:

```sql
CREATE TABLE users (
    id                BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username          TEXT        NOT NULL,
    kind              TEXT        NOT NULL DEFAULT 'user',   -- 'user' | 'service_account'
    provider          TEXT        NULL,                      -- NULL only for service accounts
    provider_user_id  TEXT        NULL,
    password_hash     TEXT        NULL,
    invite_code_hash  TEXT        NULL,
    invite_expires_at TIMESTAMPTZ NULL,
    description       TEXT        NULL,                      -- service accounts only
    created_by        BIGINT      NULL REFERENCES users(id) ON DELETE SET NULL,
    is_active         BOOLEAN     NOT NULL DEFAULT TRUE,
    ...

    CONSTRAINT users_kind CHECK (kind IN ('user', 'service_account')),
    CONSTRAINT users_id_kind_key UNIQUE (id, kind),
    CONSTRAINT users_kind_fields CHECK (
        (kind = 'user' AND description IS NULL AND created_by IS NULL) OR
        (kind = 'service_account' AND description IS NOT NULL)
    ),
    CONSTRAINT users_provider_shape CHECK (
        (kind = 'user' AND provider = 'local' AND password_hash IS NOT NULL) OR
        (kind = 'user' AND provider = 'local' AND password_hash IS NULL
            AND invite_code_hash IS NOT NULL AND invite_expires_at IS NOT NULL) OR
        (kind = 'user' AND provider <> 'local' AND provider_user_id IS NOT NULL) OR
        (kind = 'service_account' AND provider IS NULL AND provider_user_id IS NULL
            AND password_hash IS NULL AND invite_code_hash IS NULL AND invite_expires_at IS NULL)
    ),
    CONSTRAINT users_username_key UNIQUE (username),
    UNIQUE (provider, provider_user_id)
);
```

- Local-password rows have `provider='local'` and either a `password_hash` or a pending invite.
- GitHub and OIDC rows have their provider (`github`, `oidc:<slug>`), a non-null `provider_user_id`, and no password.
- **Service accounts** are rows of `kind='service_account'`: no provider, no credential columns at all, a `description` and the `created_by` user. One table rather than a side table, so role bindings, group membership and API tokens point at a service account exactly as they point at a person.
- `users_id_kind_key` exists for composite foreign keys: a table that must reference one kind only declares `(x_id, x_kind) REFERENCES users(id, kind)` with a CHECK pinning `x_kind`. `service_account_role_bindings` pins its object to `service_account` and lets its subject be either kind, with `user_kind` stored next to `user_id`; a CHECK refuses the account as its own subject. The longer ways round - through a group, through a chain of accounts - are refused in the store, see **Service-account graph** below.
- `users_username_key` is **case-sensitive** and spans both kinds: an account cannot take a person's name or the other way round. A GitHub or OIDC login whose name is taken gets a suffix: `-github`, or `-<slug>` with the slug of the OIDC provider (see below).
- `store.User.Provider` is a `*string`; `ProviderName()` reads it as `""` for an account.
- There is no `email` column. Telescope sends no email, so nothing needs one.

### Service accounts never sign in

Three independent places make sure of it, so no single bug opens a session for one:

- `Store.GetUserByUsername` - what local login and the CLI use - looks only at `kind='user'`. An account's name is "invalid credentials", same as an unknown one.
- `CreateSession` inserts the row with `INSERT ... SELECT ... FROM users WHERE id = $2 AND kind = 'user'`, so a session for an account is never written whatever the caller passes.
- `LoadSession` refuses a session whose user is not `kind='user'`, alongside the inactive check.

Tokens are an account's only credential.

## The session model

```sql
CREATE TABLE sessions (
    id           TEXT        PRIMARY KEY,                          -- hash of the key in the cookie
    user_id      BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

- The cookie value is the session key: 32 random bytes, base64-url-no-pad → 43 chars. `id` is `common.HashSecret` of that key, never the key itself, so a copy of the table opens no session. `CreateSession` and `LoadSession` hash the key before they touch the store.
- `expires_at` is set at creation: `now() + 14 days`. **Fixed expiry, no sliding**: a sliding window adds a write per request and the security win is debatable.
- `last_seen_at` is set at creation and never updated. No code reads it.

Cookie name: `sessionid` (`__Host-sessionid` over HTTPS, see [Cookie names over HTTPS](#cookie-names-over-https)). Attributes: `HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` when `http.public_base_url` is an `https://` URL (`HTTPConfig.SecureCookies`; there is no separate switch). Behind a TLS-terminating proxy the server cannot see the scheme itself, so an HTTPS deployment without `public_base_url` sends the cookie without `Secure`. The cookie carries **only** the opaque key - no JWT, no signed claims, no session data. All authority lives in the DB row.

### Cookie names over HTTPS

A host can set a cookie for its parent domain, and the browser sends that cookie to every sibling: `evil.example.com` can plant `sessionid` (its own session) or the flow cookies of a sign-in it started, and the victim on `telescope.example.com` ends up signed in as the attacker. A cookie whose name starts with `__Host-` must be `Secure`, have `Path=/` and no `Domain`, so no other host can set it.

So when the cookies are `Secure`, every cookie of the server - the session, `csrftoken`, the GitHub state cookie and the OIDC flow cookies - is named `__Host-<name>` and has `Path=/`; one that arrives without the prefix is ignored. When `http.base_path` is set, the name also ends in `-` and the first 8 hex digits of the SHA-256 of the base path, so two installations under different prefixes of one host keep their own cookies. Over plain http (development) the names and paths stay as they were. Code: `CookieConfig.Name` and `CookieConfig.Path` in [`internal/auth/middleware.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/middleware.go).

The SPA cannot guess the CSRF cookie name, so the UI handler puts it into `index.html` as `window.__TELESCOPE_CSRF_COOKIE__`, next to `window.__TELESCOPE_BASE__`.

Code: [`internal/store/users.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/users.go), [`internal/store/sessions.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/sessions.go), [`internal/auth/session.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/session.go).

## Password hashing

`argon2id` via `golang.org/x/crypto/argon2`. Parameters:

| Param       | Value                                                       |
| ----------- | ----------------------------------------------------------- |
| time        | 2                                                           |
| memory      | 64 MiB                                                      |
| parallelism | 1                                                           |
| salt        | 16 bytes (crypto/rand)                                      |
| key length  | 32 bytes                                                    |
| encoding    | PHC string `$argon2id$v=19$m=...,t=...,p=...$<salt>$<hash>` |

Per OWASP 2024: a step above the floor (m=46 MiB / t=1), well below interactive-auth upper bounds. ~50-80 ms per `Verify` on a typical server CPU - slow enough to deter brute force, fast enough not to block the worker pool.

`Verify` does constant-time comparison (`subtle.ConstantTimeCompare`). On malformed hash, returns `(false, error)` - handlers log the error at WARN with `user_id` so a corrupted hash gets noticed instead of silently locking the user out.

A precomputed `dummyHash` is initialized at startup (`init()`); `VerifyDummy` runs the full `Verify` against it. Used in two places where login would otherwise short-circuit: unknown-username path and inactive/no-password user path. Keeps response time statistically indistinguishable so an attacker can't enumerate usernames by timing.

Code: [`internal/auth/password.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/password.go).

## The login flow

```
GET /login
  → if count(users) == 0 → 303 to /signup       (auto-redirect on first launch)
  → else render login.html (username + password form)

POST /login (form-encoded: username, password, next)
  → ParseForm (capped at 64 KiB via MaxBytesReader)
  → length & emptiness checks (silent rejection on too-long inputs)
  → store.GetUserByUsername
      ↘ ErrNotFound      → VerifyDummy (timing) → 401 generic
      ↘ infra error      → log at error → 500
      ↘ user found
          ↘ !IsActive or PasswordHash == nil → VerifyDummy → 401 generic
          ↘ Verify(*PasswordHash, password)
              ↘ verifyErr != nil → log at warn (corrupted hash)
              ↘ !ok            → 401 generic
              ↘ ok             → tx: LockUser, re-read the user
                                    ↘ inactive, or PasswordHash changed → 401 generic
                                    ↘ unchanged → CreateSession (new row, fresh key)
                                                → UpdateUserLastLogin
                                → setSessionCookie
                                → 303 to SafeNext(next) or "/"
```

Three security properties to notice:

1. **Session-fixation defense.** `CreateSession` always generates a fresh key - it never updates an existing row to point at the new user. An attacker who pre-seeds a victim's browser with a session cookie they know cannot inherit access after the victim logs in.
2. **Constant-time login.** Every "no good" path (unknown username, wrong password, inactive user) calls `VerifyDummy` and returns the same generic message. Response timing is statistically indistinguishable.
3. **A reset wins over a sign-in in flight.** The password is checked outside
   any transaction, because Argon2 is too slow to run under a row lock. The
   session is then created under `LockUser`, after re-reading the user and
   comparing its `password_hash` with the one that was checked. Every write
   that changes a local credential or ends sessions - `RegenerateInvite`,
   `SetPasswordBySystem`, deactivation - takes the same lock first, so the two
   serialise: a reset that commits first makes the sign-in fail
   (`credentials_changed` in the audit log and the metrics), and a sign-in that
   commits first has its session deleted by the reset. Without the re-check, a
   sign-in with a password the admin had just revoked created its session after
   the reset and kept it.

Code: [`internal/auth/handlers.go:postLogin`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/handlers.go).

### The sign-in throttle

`admitAttempt` takes a slot in up to three counters before the password is
checked, in this order, and stops at the first that is full:

| Counter     | Key                                | Limit per 15 minutes |
| ----------- | ---------------------------------- | -------------------- |
| `addr`      | `addr:<HMAC(addr)>`                | 300                  |
| `user_addr` | `useraddr:<HMAC(addr)>:<username>` | 10                   |
| `user`      | `user:<username>`                  | 100                  |

A refusal on a later counter hands back the slots taken in the earlier ones, so
a throttled username spends nothing of the address's allowance. A credential
that is presented and rejected keeps its slots (`chargeAttempt`); anything else
gives them back on unwind. A success clears `user_addr` for that address and
`user`, and marks both keys settled on the request, so the unwind does not
refund a counter that has already been reset.

`user_addr` is what keeps a stranger from locking the owner out: failures from
one address refuse only that address. `user` is a ceiling on a distributed
guess at one account; reaching it from outside takes at least ten addresses.
The address only ever reaches the database as an HMAC under the limiter key.

Code: [`internal/auth/ratelimit.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/ratelimit.go).

## The signup flow

`/signup` is open only when zero users exist. Once any user exists, both `GET /signup` and `POST /signup` return 403 (`signup_disabled.html`). The first user becomes an admin - not through a column but through a role binding: it is put in the `admins` group, which holds the global `tlsc-admin` role (`rbac.AdminGroupSlug`, `rbac.RoleGlobalAdmin`). There is no admin flag on a user; being an admin is a binding like any other.

The race: two concurrent POST `/signup` could both pass a count-then-insert check and both come out as admins. Solution: the `Store.CreateFirstUser` atomic primitive, called inside the transaction that also makes the group, the binding, the audit records and the session:

```go
// internal/auth/handlers.go:postSignup
err = audit.InTx(ctx, h.store, func(tx store.Store) error {
    user, err := tx.CreateFirstUser(ctx, store.CreateUserParams{...})
    if err != nil {
        return err
    }
    // ... the audit record of the new user ...
    if err := rolebinding.JoinWithGlobalRole(ctx, h.audit, tx, audit.SystemActor(), UserSubject(user),
        rbac.AdminGroupSlug, rbac.RoleGlobalAdmin, reason); err != nil {
        return err
    }
    sess, err = SignIn(ctx, h.audit, tx, user, store.ProviderLocal)
    return err
})
if errors.Is(err, store.ErrFirstUserExists) {
    h.renderSignupDisabled(c)
    return
}
```

The store protects the count-then-insert window with `pg_advisory_xact_lock` inside the transaction. Concurrent callers serialize at the advisory lock, which is held until the commit; the loser sees `count > 0` and gets `ErrFirstUserExists` → "signup is disabled" page. See [Data access](/development/architecture/server/data-access) for the implementation details.

Every other user creation (an admin adding a user through the UI or `telescope user create`) goes through `Store.CreateUser`, which does not serialize this way and grants nothing. `telescope user grant-admin <username>` is the way back in when no admin is left: it adds the user to the `admins` group, creating the group and the binding if they are missing. `telescope user deactivate <username>` deactivates a person with no checks, for an account nobody can deactivate through the API - one that holds a role or permission this server version does not know; the audit records it with `via = system`.

Code: [`internal/auth/handlers.go:postSignup`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/handlers.go); the store primitive at [`internal/store/postgres/store.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/postgres/store.go).

## The middleware pair

Two middlewares cooperate:

### `SessionMiddleware`

Runs on every request, last in the baseline middleware chain. Reads the cookie, validates its shape (length=43 + base64 decode) **before** any DB query (otherwise garbage cookies would generate a DB query per malicious request), looks up the session within a 2-second timeout, attaches `*common.UserInfo` to the request context if valid.

Never blocks the request - that's `RequireAuth`'s job. Stale or expired session cookies get cleared on the response. Infrastructure errors (DB down) are logged but the request proceeds without a `UserInfo` (so transient DB blips don't log out every user; `RequireAuth` will then redirect/401).

### `RequireAuth`

Runs after the auth routes are registered (so `/login`, `/signup`, `/logout` aren't gated by it). Public allowlist:

- **Exact paths** (no children inherit): `/login`, `/signup`, `/logout`, `/favicon.ico`, `/healthz`, `/readyz`
- **Prefixes**: `/static/` (the frontend bundle's assets), `/auth/assets/` (CSS + logo for the server-rendered login/signup pages)

For everything else: if no `UserInfo` in context, respond:

- **303 redirect to `/login?next=<path>`** for browser GETs (Accept: text/html or `*/*` or empty).
- **401 JSON**, the `/ui/v1` envelope with `errors: ["authentication required"]`, for a path under `/ui/` or `/api/` and for any client that doesn't accept HTML. No route is registered under `/api/`; the prefix is in the check all the same.

`next` is preserved only for GET (don't re-issue a POST/DELETE after login). It's passed through `SafeNext` (see below) so an attacker can't smuggle an open-redirect target.

Code: [`internal/auth/middleware.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/middleware.go).

### Deactivated users - session row is preserved, treated as absent

When `auth.LoadSession` finds a session whose user has `is_active=FALSE`, it returns `(nil, nil, nil)` - the same shape as "no such session". The middleware then clears the cookie. **The session row in the DB is intentionally NOT deleted.**

Why preserve it: if an admin deactivates and then re-activates a user, that user's existing browser sessions resume working without forcing a re-login. Deleting the row would force every device the user owns to log in fresh - which most teams don't want for routine deactivation/reactivation cycles (e.g. a 24-hour suspension).

Trade-off: a deactivated user's session **row** stays in the table after its expiry (14 days), because nothing deletes expired sessions on a schedule (see **What's NOT here**). Their access does not survive it: `LoadSession` rejects a session whose user is not active, so deactivation takes effect on that user's next request. Deleting the rows as well would only tidy the table.

## API tokens

Tokens are accepted by the gRPC API, as `authorization: Bearer <token>` metadata (see [API](/development/architecture/api)), and by the `/mcp` endpoint (see [The MCP layer](/development/architecture/server/layering#the-mcp-layer)). `/ui/v1` has no token path: it takes only a session, so a token sent there is ignored and the request is refused as unauthenticated. `auth.AuthenticateAPIToken` does the check described below; both transports get it as a function from `internal/app`.

```sql
api_tokens       (id, uid, user_id, slug, name, token, prefix, mode, origin, expires_at, last_used_at, created_at)  -- token = hash
api_token_scopes (id, token_id, kind, source_id, connection_id, service_account_id, service_account_kind, permissions TEXT[])
```

- **Format.** `tlsc_` + 40 hex characters (`common.IsAPITokenFormat`). The shape is checked before any query, so garbage costs nothing. `prefix` keeps the first 12 characters for display; the token itself is stored only as `common.HashSecret`, like a session key. Tokens without the prefix are refused by the format check.
- **Owner.** `user_id` is a person or a service account - the check does not care which. An inactive owner, or `expires_at` in the past, is "invalid token", the same answer as an unknown one.
- **Last used.** `TouchAPIToken` writes `last_used_at` only when the stored value is a minute old or more, so a busy token costs one write a minute, not one per request. A failed touch is logged and the request goes on.
- **Mode.** `full` tokens get `TokenScope == nil`. `scoped` ones get their `api_token_scopes` rows folded into a `common.TokenScope`: global permissions, and per kind (sources, connections, service accounts) an `All` list (the rows with no target id) plus `ByID`. A deleted source, connection or service account takes its scope rows with it (`ON DELETE CASCADE`; the account is referenced by the composite `(service_account_id, service_account_kind)` key).

The resulting `UserInfo` has `Method: AuthMethodAPIToken` and the owner's `Kind`; the full `store.User` rides along via `store.WithUser`.

The lookup takes only rows with `origin = 'key'`. An OAuth connection is a row of the same table with `origin = 'oauth'`, and the gRPC check never finds it - see [OAuth for MCP clients](#oauth-for-mcp-clients).

### How a scope narrows

Nothing in a handler or service checks the scope. `rbac` does, at the same points it computes permissions for anyone:

- **Per object** (`scopeObjectPermissions`): the owner's permissions on a source or connection, intersected with `All` + `ByID[id]` for that kind.
- **Lists** (`scopeVisibility`): unless the scope's `All` carries the permission the list filters on, `store.Visibility` gets `Restrict` and the IDs the scope names - so a scoped list pages correctly in SQL rather than being filtered after the fact.
- **Global** (`GlobalPermissionsFor`): the owner's global permissions intersected with the scope's global list.
- **Service accounts** (`ServiceAccountPermissionsFor`, `ServiceAccountVisibility`): the same intersection against the scope's `ServiceAccounts`. Who is asking - a person, a service account, a token - is not checked anywhere; only what they hold.

Because the intersection is taken on every request, a token follows its owner's roles as they change; there is nothing to recompute when a binding moves.

### Issuing

`domain/apitokens` issues tokens for the caller (`CreateFor`); `domain/serviceaccounts` issues them for an account after checking `manage_tokens` on it and refusing a disabled one. Both go through `resolveScopes`, which refuses a permission that is not in `rbac.TokenScopeCatalog` for that kind (`IsTokenScopePermission`), a named object - source, connection or service account - the owner cannot read (reported as "not found", so a scope cannot probe for slugs), a permission the owner does not hold on that object, and a global permission the owner lacks. A scope over every object of a kind is not checked up front; the intersection narrows it at use. The catalogue is served to the UI from `/ui/v1/auth/api-tokens/permissions`.

### Service-account graph

Any subject can hold a role on a service account, so accounts form a graph: an edge `A -> B` when account `A` holds a role on `B`, directly or through a group it is in. Two rules ride on that graph.

**No cycles.** An account that reaches itself could mint tokens for itself forever. Every write that adds an edge - `GrantServiceAccountRoleToUser` (when the subject is an account), `GrantServiceAccountRoleToGroup`, `AddUsersToGroup` - runs `serviceAccountCycle` first: a `WITH RECURSIVE` walk from the targets that gain an actor, looking for any of the new actors. A hit returns `*store.ServiceAccountCycleError{Actor, Target}`; the domains turn it into a field error with `rbac.CycleMessage`. All three take `pg_advisory_xact_lock(serviceAccountGraphLockKey)` in their transaction, so two opposite grants made at once cannot both pass the check; `TestServiceAccounts_ConcurrentGrantsCannotCloseACycle` holds that.

Global roles are not edges. One that carries `global_*_service_account` reaches every account, its holder included, by design.

**Who stands behind an account.** Not a permission - a hint, and the warnings before actions that could change it. `backedServiceAccounts` builds a recursive CTE: an account is backed when a `tlsc-owner` binding leads to an active person, to a group with an active person in it (accounts in a group do not count), or to an active account that is itself backed. The least fixpoint of that recursion leaves a cycle unbacked, so it needs no cycle handling of its own.

- `ServiceAccountHasActiveOwner(id)` feeds `has_active_owner`, on a single account only - never in a list, where it would be a recursion per row.
- `ListServiceAccountsOrphanedBy(OwnerLoss)` evaluates the CTE twice, as things are and with the loss applied, and returns the difference. `OwnerLoss` names the bindings to drop (`OwnerUserIDs`, `GroupIDs`, on `AccountID` or on every account) and a `MemberUserID` to treat as gone everywhere - deactivating a person, disabling an account.

Nothing is ever refused on these grounds. Deactivating, deleting a group, disabling an account and revoking owners all go through; the UI shows the warning in the confirmation, and the global `global_*_service_account` permissions are what takes an abandoned account over.

Code: [`internal/auth/token.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/token.go), [`internal/store/postgres/service_accounts.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/store/postgres/service_accounts.go), [`internal/rbac/scope.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/rbac/scope.go), [`internal/domain/apitokens/`](https://github.com/iamtelescope/telescope/blob/main/server/internal/domain/apitokens/).

## OAuth for MCP clients and telescopectl

Telescope is its own OAuth 2.1 authorization server, for MCP clients and for `telescopectl`: authorization code with PKCE `S256`, refresh, revocation, the metadata of RFC 8414 and RFC 9728, the resource binding of RFC 8707 and `iss` in the authorization response (RFC 9207). No OpenID Connect, no JWT, no client secrets.

- **Layers.** `domain/oauth` holds the rules (`Service`: `Authorize`, `Approve`, `Deny`, `Exchange`, `Refresh`, `Revoke`). `web/handlers/oauth` is the HTTP shape: it implements `web.PublicRoutes`, so the router mounts it before `auth.RequireAuth`. `auth.AuthenticateOAuthToken` is the check a transport calls, with the resource of that transport: the `/mcp` transport, `internal/mcpapi` (see [The MCP layer](/development/architecture/server/layering#the-mcp-layer)), and the gRPC authenticator in `app/deps_grpc.go`.
- **On or off.** `config.OAuthAddresses` gives the issuer (`http.public_base_url`) and the resource (`<issuer>/mcp`), or the reason there is none: no address, or `http://` on a host that is not loopback. Without them `app/deps_oauth.go` builds the handler with no service, and every OAuth route answers `404`. The gRPC resource (`<issuer>/grpc`) and the gRPC address are there only when `grpc.addr` is not empty and `grpc.public_url` is set; without them `Authorize` refuses `telescopectl` with `invalid_target`.
- **Two resources, one per client.** `resourceFor(clientID)` gives the gRPC resource to `telescopectl` and the MCP resource to every other client. `Authorize`, `Exchange` and `Refresh` compare the resource of the request with it, and the authenticator of each transport accepts only its own resource, so a token of one never works on the other. The resource metadata is served at `/.well-known/oauth-protected-resource` (MCP) and `/.well-known/oauth-protected-resource/grpc`, which adds `telescope_grpc_url`. The path is matched exactly, with or without the base path; anything else is `404`.
- **A connection is an `api_tokens` row** with `origin = 'oauth'`, `mode = 'scoped'`, or `mode = 'full'` for the `full` set of `telescopectl` (a `CHECK` ties `mode = 'full'` to `grant_set = 'full'`). `token` holds the hash of the access token, `refresh_hash` the hash of the current refresh token, `access_expires_at` and `refresh_expires_at` their ends. `expires_at` is the "access until" the user chose; a refresh does not move it, and the access token never outlives it. A `CHECK` keeps the OAuth columns filled on a connection and empty on a key. The key lists and the key delete take `origin = 'key'` only.
- **Formats.** `tlsc_at_` + 64 hex is an access token, `tlsc_rt_` + 64 hex a refresh token. `common.IsAPITokenFormat` accepts neither. The format is for people and secret scanners; what decides is `origin` in the lookup.
- **The request is stored** (`oauth_authorization_requests`): user, client, exact redirect URI, state, PKCE challenge, resource. `Pending`, `Approve` and `Deny` refer to it by id, belong to the user who started it, need a browser session, and decide it once.
- **The server builds the scopes, not the form.** `Approve` takes a `Grant`: the name of a set, the `raw_query` flag, a list of sources and an end of access. `domain/oauth/grants.go` holds the sets: `explore` and `manage` for an MCP client, `explore` and `full` for `telescopectl`; `sets(ctx, owner, cli)` gives the ones of the client, and a set of the other client is refused at the consent, at the exchange and in an update. `full` has no scopes: the row is a full token, with every permission of its owner, as a session. `explore` is `read` and `use` on sources, on all of them or on the chosen ones. `manage` adds `edit`, `delete`, guardrails and saved views on sources, the same on connections, and the right to create both if the owner holds it; it needs an end of access, at most `oauth.manage_max_ttl` away, and takes `raw_query` only when the flag is set. No set holds `grant`, `retarget`, users, groups, roles, service accounts or tokens. The scopes go through `apitokens.ScopeResolver`, as for an API key, and are stored with a one-minute code. The row keeps the name of the set in `grant_set` for the list of connections.
- **The name hint.** `telescopectl` sends `telescope_grant_name` ("telescopectl @ <host>") with the request. It is cleaned and kept in the request row, and the consent screen offers it as the name. Other clients get no hint.
- **The read-only ceiling.** `telescopectl login --read-only` sends `telescope_grant_set=explore` with the authorization or the device request. Only `telescopectl` may send it, and only that value. It is kept in the request row (`only_set`); the consent screen is offered that set alone, and an approval with another set is refused. The token answer names the set (`telescope_grant_set`) and the sign-in (`telescope_grant`), so the program checks what it got and revokes a sign-in that is wider.
- **A sign-in with no source left is ended.** The source scopes of a connection cascade with the source, so an `explore` connection limited to sources whose last one is deleted would keep no source scope, and a list of no sources means every source. `sources.Delete` first locks every OAuth connection that has a scope on the source (`ListOAuthConnectionIDsOfSourceForUpdate`, in id order, before the source row, the same order as an update of a connection), so two deletions of the last two sources of a connection run one after the other, and the second sees the first. It then ends such connections in the same transaction (`ListOAuthConnectionsOnlyForSource`, the revoke event with the reason). An update refuses a scoped connection with no source scope as not found. `UpdateConnectionWith` applies a change to the connection read under its lock, so a change of the name writes the scopes back as they are, and `WhoAmi` reads the grant and its set of the calling token on every call.
- **Consent over `/ui/v1/oauth`** (session, CSRF, the usual envelope): `GET requests/:id` gives the screen its data, `POST requests/:id/approve` and `.../deny` answer with the address to send the browser to, `GET connections` and `DELETE connections/:slug` are the user's own connections. Only the owner sees, changes or revokes a connection, and needs `manage_own_tokens` for it, so a scoped key or an MCP client cannot. The same four operations are `OAuthGrantService` on gRPC (`grpcapi/oauth_grants.go`), filtered in memory with `oauth.GrantFilter`. The page `/oauth/consent` is served with `frame-ancestors 'none'`, `X-Frame-Options: DENY` and `no-store`, whatever `http.frame_ancestors` allows for the rest. `isConsentPath` decides by the last two segments of the decoded path, without case and with any number of slashes, because the SPA fallback serves the same document for every such spelling. The page also refuses to work when `window.self !== window.top`: an embedded application can route to it with no new document.
- **Audit.** For `telescopectl` the actions are `user.cli_login.*`, with the same suffixes; `apitokens.GrantAction` picks one by the client id. `user.mcp_connection.approve` at the consent, `user.mcp_connection.create` at the exchange, `user.mcp_connection.update` when the owner changes the name or the permissions in the settings (before and after), `user.mcp_connection.revoke` with the reason (the user, the client, a password reset), `user.mcp_connection.replay` when a spent code or refresh token ended the connection. Each is written in the transaction that makes the change. A refusal at the consent is not an event.
- **The exchange is one transaction under the lock of the owner's `users` row** (`LockUser`), the lock that a password reset and a new invite take. In it the code is spent by an `UPDATE` with `consumed_at IS NULL` in its `WHERE`, before anything is compared, so a wrong verifier burns it; then the connection is made and written to the request. The connection is made at the exchange, not at the consent. A code shown a second time waits for the first exchange and deletes the connection it made. A slug taken meanwhile rolls the transaction back, code included, and the exchange runs again.
- **A full revoke also deletes the requests.** `DeleteAllAPITokensByUser` and `SetUserInvite` delete the user's `oauth_authorization_requests` with the tokens, so a code approved before a password reset is worth nothing after it. The user lock puts an exchange wholly before or wholly after the reset.
- **A refresh is one `UPDATE ... WHERE refresh_hash = <old>`** that also needs the same client, the resource that the configuration names, an active owner and an access that has not ended. The same statement writes the old hash to `oauth_refresh_generations`. Of two refreshes at once, one finds the row. A refresh that finds no row but finds its hash among the generations is a repeat. Inside `oauth.refresh_reuse_window` of that generation, `ReissueOAuthPair` gives the latest generation a new pair once more, if that pair was never used (`pair_used_at IS NULL`; `TouchAPIToken` sets it at the first use, a rotation clears it): a client whose answer was lost gets one, and the lost pair stops working. If the pair was used, the answer is `invalid_grant` and the connection stays. Outside the window the repeat deletes the connection: a spent token was shown again. The generations are kept as long as the connection lives, so this works for a token of any age.
- **Revocation deletes the row.** There is no list of revoked connections. The token may be the access token, the current refresh token, or any earlier refresh or access token of the connection (`oauth_refresh_generations` keeps both hashes): a client that lost its refresh token to a thief can still end the connection. The revoke first finds the id of the connection, then deletes by that id, so a refresh that changes the hashes meanwhile cannot make it miss. Known or not, the answer is `200`.
- **Clients.** `oauth.Clients` looks a client up by id. `BuiltinClients` knows `telescope-mcp` and `telescopectl`, which may return only to `http://` on `127.0.0.1`, `localhost` or `[::1]`, any port. `DocumentClients` adds the clients whose id is an `https://` address (Client ID Metadata Documents): `oauth.Documents` fetches the JSON document at that address. `app/deps_oauth.go` picks one by `oauth.client_documents.enabled`, and the server metadata says `client_id_metadata_document_supported` accordingly.
- **The fetch of a client document** (`domain/oauth/documents.go`, `addr.go`) is the one outgoing request of the OAuth server, and its address comes from the client. The id must be plain `https` on port 443 with a path. The dialer's `Control` hook checks the address of each connection (`isPublicAddr`: only global unicast, minus every special range), so the check is on what is connected to, not on a name resolved earlier. No redirect is followed, no proxy is used, keep-alive is off. One timeout covers the whole fetch; the body is read up to `max_bytes`. A semaphore limits fetches at one time, and a request above it gets `ErrClientsBusy`, not a place in a queue. Accepted documents are cached in memory for `cache_ttl`, refusals for a minute, both under one entry limit; what is cached is the parsed `Client`, not the body. The document must repeat its own address as `client_id`, must not name a secret, and gives the redirect URIs: `https` ones are compared whole, loopback `http` ones without the port, any other scheme is dropped.
- **Only `Authorize` looks a client up**, and only for a session user. It stores the name of the client in the request row (`client_name`). `Pending` and `Exchange` read the row: the consent screen and the connection carry the name the request was stored with, the exchange makes no network call inside its transaction, and an endpoint without a session cannot cause a fetch. A refused document, and a redirect URI that is not in the document, are recorded as `user.mcp_client.refuse` (outcome `denied`) and answered with a page, never a redirect.
- **Errors.** A parameter given twice is refused before anything is stored, on all three endpoints. A bad client or redirect URI gets a page, never a redirect (`*oauth.ClientError`). Every other refusal of `/oauth/authorize` redirects back with `error`, `state` and `iss` (`*oauth.RedirectError`). The token endpoint answers `400` with the RFC 6749 code (`*oauth.Error`).
- **Throttle.** `auth.Throttle` counts in `login_attempts`, like the sign-in throttle, under its own key names: 300 calls in 15 minutes for one address on `/oauth/token` and on `/oauth/revoke`, 100 in 15 minutes for one user on `/oauth/authorize`. Every call counts, not only the refused ones.
- **The device flow** (RFC 8628, `domain/oauth/device.go`, `web/handlers/oauth/device.go`) is for `telescopectl` and the gRPC resource only, and only when `oauth.device_flow.enabled` is set and the gRPC resource exists (`Service.DeviceFlow`). Off, `/oauth/device_authorization` answers `404`, the device grant gets `unsupported_grant_type`, and the server metadata names neither. `DeviceAuthorize` stores an `oauth_device_requests` row with the hashes of the device code (64 hex) and of the user code (8 letters of `BCDFGHJKLMNPQRSTVWXZ`, shown `XXXX-XXXX`), the name hint and the address the request came from; it lives 10 minutes. There is no `verification_uri_complete`: the code is always typed. `DeviceLookup` (`POST /ui/v1/oauth/device/lookup`, session only) normalises the typed code (case, `-`, spaces) and claims the row for the user in one `UPDATE` (`user_id IS NULL OR user_id = <caller>`), so a code one user opened cannot be opened by another; an unknown, used, expired or claimed code is the same validation error. Lookups are throttled per user (20 in 15 minutes) and per address (50). `DeviceApprove` and `DeviceDeny` (`POST /ui/v1/oauth/device/:id/approve|deny`) decide the claimed row once, with the same `Grant` and the same scope rules as the consent; the approval writes `access_until = min(until, now + max_ttl)` and the audit event, with `flow: device` and the address. The page `/oauth/device` is a SPA page under the same no-framing headers as the consent (`isConsentPath`). `DeviceToken` polls with one `UPDATE ... FOR UPDATE` that sets `polled_at` and, when the poll came before `poll_interval`, adds 5 seconds to it and answers `slow_down`; before a decision the answer is `authorization_pending`, after a denial `access_denied`, after 10 minutes `expired_token`. An approved row is consumed under the user lock, as a code at the exchange, and the connection gets `max_expires_at = decided_at + max_ttl`. A used device code shown again deletes the connection it gave (`user.cli_login.replay`, metric reason `device_code_replay`). A password reset deletes the user's device requests with the other requests.
- **`max_expires_at`** caps `expires_at` of a connection made by the device flow; a `CHECK` keeps it on OAuth rows only and `expires_at <= max_expires_at`. A refresh does not move `expires_at`, and `UpdateConnection` clamps a new end, or no end, to the cap. It is not a wall against a person who allowed `full`: such a sign-in can make keys. It keeps the sign-ins of a code from living for ever.
- **Configuration.** The keys are under `oauth:` (`config/oauth.go`). `mcp.oauth` is the old place: `resolveOAuth` copies it to `oauth`, `DeprecatedKeys` names it, and `NewApplication` logs a warning for it at each start; both set is a startup error. `refresh_reuse_window` and `device_flow` exist only under `oauth`. The config schema marks the old node `deprecated`.
- **Cleaning.** There is no worker. Creating a request deletes requests older than a day. Generations go with their connection (`ON DELETE CASCADE`).

`/oauth/authorize` without a session redirects to `/login?next=` with the whole query, which `SafeNext` accepts. With a session it stores the request and redirects to `/oauth/consent?request=<id>`, a page of the SPA.

## `common.UserInfo` - the cross-package contract

```go
// internal/common/userinfo.go
type AuthMethod string // AuthMethodSession | AuthMethodAPIToken | AuthMethodOAuth

type UserInfo struct {
    ID          int64
    Username    string
    Kind        string      // store.UserKindUser | store.UserKindServiceAccount
    Method      AuthMethod
    TokenScope  *TokenScope // nil unless the request came with a scoped token
    TokenID     int64       // the token of the request, for the audit log
    TokenSlug   string
    TokenPrefix string
}

func WithUserInfo(ctx context.Context, info *UserInfo) context.Context
func UserInfoFromContext(ctx context.Context) (*UserInfo, bool)
```

This lives in `common/` (NOT in `auth/`) so domains can read it without importing the auth implementation. The middleware sets it; everything else reads it. Domain services turn it into a `model.Principal` (`model.PrincipalFrom`), which is what `rbac` takes.

It carries identity and the narrowing a token applies, never a grant: permissions are looked up per object from the role bindings, so there is nothing here to keep in step with them. `TokenScope` can only take permissions away.

When `domain/sources` needs to know "who's making this request", it calls `common.UserInfoFromContext(ctx)`. It does **not** import `auth/`. Same for handlers, RBAC, audit logs, etc.

`store.User` (the full row) is richer. The auth code puts it in the context too (`store.WithUser`), but the contract between packages is the slim `UserInfo`.

## CSRF - double-submit cookie

Every state-changing request (POST/PUT/PATCH/DELETE) must present a matching pair: a `csrftoken` cookie AND a token in **either** the `X-CSRFToken` request header (SPA path) **or** the `_csrf` form field (server-rendered form path), constant-time-compared equal. Mismatch or missing → 403 before any handler runs.

### How it works

1. **Token generation.** Every safe-method (GET/HEAD/OPTIONS) request to a non-asset path runs through `auth.Handler.CSRFMiddleware()`. If the request has no valid `csrftoken` cookie, the middleware generates one (32 random bytes, base64-url-no-pad - same shape as session keys) and sets it on the response.
2. **Form rendering (server-side path).** The middleware exposes the token via `c.Set("csrf_token", ...)`. The auth handlers read it with `auth.CSRFToken(c)` and pass it into the page-data struct (`loginPageData.CSRFToken`, etc.). Templates render `<input type="hidden" name="_csrf" value="{{ .CSRFToken }}">` inside every `<form>`.
3. **SPA path.** The SPA reads the `csrftoken` cookie from `document.cookie` ([`ui/src/api/csrf.ts`](https://github.com/iamtelescope/telescope/blob/main/ui/src/api/csrf.ts)) and sets it as the `X-CSRFToken` request header on every unsafe-method JSON request ([`ui/src/api/http.ts`](https://github.com/iamtelescope/telescope/blob/main/ui/src/api/http.ts)).
4. **Verification.** `originAllowed` runs first: the whole origin of the request (scheme, host, port) must be an entry of `http.csrf_trusted_origins` or `http.public_base_url`. Only when no public address is set, the origin is compared with `http://` plus `Host`; nothing is taken from the `Origin` being checked. Then the token: under `/ui/v1/` (the path the server gets, after the proxy removed a base path) it is read only from the `X-CSRFToken` header, so a cross-origin form post cannot carry it; on the other paths `readCSRFField` checks the header first, falling back to the form field. Both candidates are shape-validated, then compared constant-time against the cookie. Failure → 403 (JSON envelope for a path under `/ui/` or `/api/` and for a client that does not accept HTML, an HTML page otherwise). As in `RequireAuth`, the `/api/` prefix is in the check although no route is registered under it.

### Cookie attributes

| Attribute | Value                              |
| --------- | ---------------------------------- |
| Name      | `csrftoken`, `__Host-` over HTTPS  |
| HttpOnly  | **false**                          |
| SameSite  | Lax                                |
| Path      | `/`                                |
| Secure    | `https://` `http.public_base_url`  |
| Max-Age   | 14 days (matches session lifetime) |

`HttpOnly=false` because the SPA must read the cookie value from `document.cookie` to send it back as `X-CSRFToken`. With HttpOnly=true, `document.cookie` skips this cookie, the header arrives as the literal string `"null"`, and every SPA mutation 403s.

XSS exfiltration of the CSRF token alone is not useful - the **session** cookie remains `HttpOnly` and is the actual credential. A script that can read the CSRF cookie can already act on behalf of the user via the same session-bearing request.

### Skip list

These paths bypass the middleware entirely (no cookie issued, no check enforced):

- `/healthz`, `/readyz` - machine probes; cookie pollution would break LB health checks
- `/static/`, `/auth/assets/`, `/favicon.ico` - cached static assets
- `/.well-known/`, `/oauth/token`, `/oauth/revoke`, `/oauth/device_authorization` - called by OAuth clients, which have no cookie; `/oauth/authorize` is NOT skipped

Auth and feature paths (`/login`, `/signup`, `/logout`, `/ui/v1/...`) are NEVER on the skip list.

### Why double-submit (and not other strategies)

| Strategy                          | Verdict       | Reason                                                                                                                 |
| --------------------------------- | ------------- | ---------------------------------------------------------------------------------------------------------------------- |
| Double-submit cookie (chosen)     | ✓             | Stateless on server; works for unauthenticated forms (no chicken-and-egg with session)                                 |
| Server-stored synchronizer token  | rejected      | Adds DB state for marginal security gain                                                                               |
| Origin/Referer header check alone | rejected      | Origin can be missing on some clients/setups; Referer can be stripped                                                  |
| Origin check + double-submit      | ✓ (what runs) | `originAllowed` refuses a foreign origin before the token is read; the token covers a request that carries no `Origin` |

### What this prevents (and what it doesn't)

**Prevents:**

- Forced logout via cross-site `<form>` POST to `/logout`
- Account-takeover during the first-user-signup race (cross-site POST during the unauth window)
- Any cross-site state mutation that relies on a same-site cookie

**Does NOT prevent:**

- Brute-force attacks on the login form - that is what the sign-in throttle is for, not CSRF
- XSS-derived attacks (XSS would let an attacker read the form-rendered token and submit a valid POST themselves)
- Replay of an intercepted token (HTTPS in transit is the answer)

## `SafeNext` - open-redirect defense

The login form's `?next=` parameter has been a constant source of open-redirect bugs in other apps. `SafeNext` rejects:

- Empty input
- Anything containing control characters or whitespace (closes `/ /evil.com`, `/\tevil.com`)
- Anything that parses as a URL with a non-empty `Scheme`, `Host`, `Opaque`, or `User`
- Anything whose path doesn't start with exactly `/` (rejects `//evil.com` protocol-relative)

Then reconstructs the safe path from parsed pieces, normalizing away backslash and percent-encoding tricks.

Code: [`internal/auth/safe_redirect.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/safe_redirect.go).

## GitHub OAuth

Operators who set `auth.providers.github.enabled: true` get a "Sign in with GitHub" path alongside local user/password. Code: [`internal/auth/github/`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/github/).

### Routes

- `GET /login/github` - initiates the OAuth handshake; 303-redirects the browser to GitHub.
- `GET /login/github/callback` - receives the GitHub redirect, exchanges the code for a token, fetches the profile, optionally verifies organization membership, upserts the user, issues a session via `auth.CreateSession`.

Both routes are registered **before** `engine.Use(auth.RequireAuth())` so unauthenticated callers reach them by registration-order - they never enter `RequireAuth`'s allowlist purview at all (which is why `/login/github` and `/login/github/callback` do _not_ appear in `publicExactPaths`; see [HTTP layer](/development/architecture/server/http-layer) for the registration-order-vs-allowlist distinction). When the provider is disabled, the router mounts two `disabledProvider` 404 handlers at the same paths - no leakage that the feature exists in the binary, and `RequireAuth` doesn't 303-redirect the unauth caller to `/login`.

### Flow

1. User reaches `/login/github` - either by clicking "Sign in with GitHub" on the `/login` page (the button renders only when the provider is enabled), or via the `force_auth_provider: github` auto-submit (see below).
2. Handler generates a 32-byte random state, sets it on a state cookie, and 303-redirects to GitHub's OAuth authorization URL with the same value echoed as the `state` query param.
3. GitHub redirects back to `/login/github/callback?code=...&state=...`.
4. Handler constant-time-compares the state cookie against the query param, clears the cookie on match (single-use), exchanges the code for an access token via `golang.org/x/oauth2`, fetches the GitHub user profile.
5. If `auth.providers.github.organizations` is non-empty, the handler verifies org membership (see below).
6. Handler upserts the user keyed on `(provider='github', provider_user_id=<github numeric ID>)` - NOT email (see below).
7. `auth.CreateSession` issues a session row + cookie; the user lands on the post-auth path (`/`).

### State cookie

| Attribute | Value                                         |
| --------- | --------------------------------------------- |
| Name      | `telescope_oauth_state`, `__Host-` over HTTPS |
| Value     | 32 random bytes, base64-url-no-pad (43 chars) |
| Path      | `/login/github`, `/` over HTTPS               |
| HttpOnly  | true                                          |
| SameSite  | `Lax`                                         |
| Max-Age   | 600 (10 minutes)                              |
| Secure    | same as the session cookie                    |

The state value lives in the cookie AND in the OAuth `state` query param; the callback constant-time-compares them and clears the cookie immediately on match. The 10-minute lifetime caps replay-window risk. The narrow `Path` scope keeps the cookie off every other request.

### Scopes

- `read:user` - always requested. Sufficient to read the public GitHub profile.
- `read:org` - requested only when `auth.providers.github.organizations` is non-empty. Required to check membership of private orgs.

The access token is consumed in-process (profile fetch + optional org check) and discarded. The Go server NEVER stores OAuth access or refresh tokens.

### Org allowlist semantics

When `organizations` is non-empty, the user must be an active member of **at least one** listed org (any-of). The handler iterates the orgs and:

- **Any positive (`state="active"` on `GET /user/memberships/orgs/{org}`)** → login proceeds.
- **All-4xx (every org returned 401/403/404)** → login rejected with 403; no DB writes.
- **All-5xx or all-transport-error** → login rejected with 502 (fail-closed); no DB writes.
- **Mixed non-positive (e.g. some 4xx + some 5xx, no `state="active"`)** → login rejected with 502 (fail-closed; we cannot rule out that a transient failure hid a positive answer).

If the allowlist is empty (default), every GitHub user with valid credentials is allowed in.

### Account upsert + username collision

The lookup key is `(provider='github', provider_user_id=<github numeric ID, decimal string>)` - never email. GitHub usernames can be reused after deletion, and emails can be private or changed; the numeric ID is the only stable identifier.

Three callback branches:

1. **Returning user (provider-key match)** - update `Name`, `AvatarURL`, `last_login_at`. Reject if `IsActive=false` - an admin-deactivated account cannot log back in via OAuth.
2. **First-time user** - INSERT with `IsActive=true`, `password_hash=NULL`, `provider='github'`, and no role binding of any kind. On `users.username` UNIQUE collision (a local user owns the GitHub login string), retry with `-github` appended to the username.
3. **Concurrent first-time race** - two callbacks for the same `provider_user_id` interleave; the loser sees `ErrUsernameTaken` and re-fetches by provider key to find the row created by the winner.

### `force_auth_provider` UX

When `auth.force_auth_provider: github` is set, the `/login` template additively emits an inline `<script>` that clicks `#github_submit` on `DOMContentLoaded`. The local username/password form and the "Sign in with GitHub" button are still rendered, but the browser navigates to GitHub almost immediately - the page is effectively non-interactive. This is the "operators of single-provider deployments don't want to see a login form" knob. With the value unset (default), `/login` renders the normal form with the GitHub button as a secondary action.

### Schema

A GitHub login uses two columns that a local user leaves empty:

- `users.avatar_url TEXT NOT NULL DEFAULT ''` - populated from the GitHub profile; empty string for local users.
- `users.provider_user_id TEXT NULL` - populated with the numeric ID.

The `users_provider_shape` CHECK constraint permits the GitHub shape (non-`local` provider + non-null `provider_user_id` + NULL `password_hash`).

## OIDC providers

`internal/auth/oidc/` serves every entry of `auth.providers.oidc`: one `Handler` per entry, built in `app/deps_oidc.go`, on `go-oidc` and `oauth2`.

- **Routes** - `GET /login/oidc/<slug>` and `GET /login/oidc/<slug>/callback` (or the path of `redirect_uri`). A slug that is not in the config answers 404.
- **Identity** - `provider='oidc:<slug>'`, `provider_user_id=<sub>`. The slug is in the key on purpose: two providers can issue the same `sub`.
- **Discovery is lazy** - the discovery document and the keys are read at the first sign-in and kept, so a provider that is down does not stop the server from starting.
- **Flow cookies** - state, nonce and the PKCE verifier, each named `telescope_oidc_<slug>_…` and scoped to the route of the provider, for 10 minutes (over HTTPS `__Host-` names with `Path=/`, see [Cookie names over HTTPS](#cookie-names-over-https)). The nonce is compared with the claim of the ID token; a token without one is refused.
- **Claims** - from the ID token only (`claims.go`). `unmetRequiredClaim` refuses before any write; `providerGroups` turns the groups claim and `group_mapping` into the managed and the granted group slugs.
- **Sign-in** - `auth.ProviderSignIn`, shared with GitHub: upsert, `default_group`, then `syncProviderGroups`, then the session, all in one transaction with their audit rows. `syncProviderGroups` adds and removes only the managed groups and never creates a group: `auth.EnsureMappedGroups` creates them at startup, next to `EnsureDefaultGroups`, so a group that an admin deleted does not come back at a sign-in.
- **A refused sign-in** - `auth.RefuseProviderSignIn` counts it in `telescope_logins_total` and, when the account exists, records `user.login.failed` with the reason `required_claims`.
- **Errors are pages** - every failure of the start or the callback, for GitHub too, goes through `auth.FailSignIn` to `Handler.RenderProviderError`: the login page with the status of the failure. A failure is a `SignInFailure` of `signin_failure.go`: a stable code and a sentence for the user. The page shows the sentence and, in a closed `<details>`, the code, the provider, the status, the time and the request id - never an error text of a library or a value of a token. The page is rendered without the auto-click of `force_auth_provider`, so a refused user is not sent to the provider in a loop.
- **Login page** - `auth.LoginProvider` per entry; the template loops over them. The icon is a file under `auth/assets/providers/` (the names are in `common/providericon.go`, a test keeps the two equal) or the `data:` image of the config, which the config check limits to four image types and 32 KiB before it may become a `template.URL`. `render.tsx` drops the image preload links that React hoists out of the loop. `force_auth_provider: oidc:<slug>` clicks the button of that entry.

## The shape of an external provider

Every external provider fits the user model with no schema change:

- GitHub OAuth: `provider='github'`, `provider_user_id=<github user id>`, `password_hash=NULL`.
- An OIDC provider: `provider='oidc:<slug>'`, `provider_user_id=<sub claim>`, `password_hash=NULL`.

Each provider has the same parts:

- Its own handler routes (`GET /login/github`, `GET /login/github/callback`; `GET /login/oidc/<slug>`, `GET /login/oidc/<slug>/callback`).
- The shared sign-in path: `auth.ProviderSignIn`, which ends in `auth.SignIn` and `auth.CreateSession`.
- A rule for a username that is taken: the suffix described above. There is no account linking.

The `internal/auth/` subsystem is the single owner of session creation; only "how the user got authenticated" varies.

## What's NOT here

| Capability                        | Why not                                                                                                                                                      |
| --------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| SAML                              | Not planned. OIDC covers the providers that matter                                                                                                           |
| MFA                               | Not implemented. Nothing in the schema or the login flow anticipates a second factor                                                                         |
| Password reset by the user        | Not implemented. An admin regenerates an invite, or `telescope user set-password` does it from the host - both need someone trusted, and neither needs email |
| Email verification                | Not implemented. Telescope sends no email at all, by design                                                                                                  |
| Password complexity rules         | Minimum length only, by design                                                                                                                               |
| Account lockout                   | By design: a throttle refuses attempts inside a window and then forgets them. Nothing latches, so nothing needs unlocking                                    |
| Session sliding expiry            | Out by design - a sliding window costs a write per request, and the security win is debatable                                                                |
| Periodic session cleanup          | `store.DeleteExpiredSessions` exists and nothing calls it on a schedule. An expired session is refused on sight, so this is about table size, not access     |
| Sessions list / revoke per device | Not implemented. A password change revokes every session of that user, which is the blunt version                                                            |
