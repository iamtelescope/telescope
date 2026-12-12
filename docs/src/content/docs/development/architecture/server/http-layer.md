---
title: 'HTTP layer'
description: 'The gin engine, the middleware chain, the embedded frontend and the SPA fallback.'
---

Gin engine, baseline middleware, embedded React UI, SPA fallback. The whole HTTP surface is built in `internal/web/router.go`; the composition root passes in pre-constructed `*ui.Handler`, `*auth.Handler`, and a `common.Pinger` for the readiness probe.

## The engine

[`NewRouter`](https://github.com/iamtelescope/telescope/blob/main/server/internal/web/router.go)
takes a pre-constructed handler per area - auth, the providers, the UI, and one
per domain - plus the base path, the trusted proxies and a `common.Pinger`. The
parameter list is long by design: the router wires, it does not construct, and
everything it needs arrives already built from `internal/app`.

Web stays free of `pgx`/`pgxpool` imports - it accepts the `Pinger` interface for /readyz, and the auth handler and the domain services reach the database through `store.Store`. See [Layers and import rules](/development/architecture/server/layering) for why.

### `HandleMethodNotAllowed`

Set to `true` at engine construction:

```go
engine := gin.New()
engine.HandleMethodNotAllowed = true
```

Without this, `POST /healthz` (registered as GET-only) falls through to `NoRoute` and is served the SPA `index.html` with a 200 - a confusing response that some proxies and security scanners interpret as a successful write. With it on, unsupported methods on registered routes return 405 cleanly.

## Middleware stack

Order matters. Registered with `engine.Use(...)`:

```
otelgin → RequestID → AuditMeta → RoleBook → Recovery → BodyLimit → CSRF → Logging → Metrics → EnvelopeErrors → SessionMiddleware
```

Then the public routes are registered: `/healthz`, `/readyz`, the auth handlers, the GitHub and OIDC sign-in routes, and the public routes of every handler that implements `web.PublicRoutes` (the OAuth endpoints, `/mcp`).

Then `RequireAuth` is mounted via `engine.Use(...)` again, and after it `APIRateLimit`, the API rate of the system guardrails.

Then the handlers of `/ui/v1` register their routes, and the UI handler registers `/static/*` and `NoRoute`.

| Middleware          | What it does                                                                                                                                                                                                                                                                                                                  | Why this position                                                                                                                               |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| `otelgin`           | OpenTelemetry HTTP-server spans (`gin-gonic/gin/otelgin`); the `untraced` filter excludes `/healthz` and `/readyz` so probe traffic doesn't flood the exporter                                                                                                                                                                | Outermost so all downstream work (request-id, recovery, logging, handlers) is enveloped in the request span                                     |
| `RequestID`         | Generates an `X-Request-ID` if missing; validates client-supplied IDs against `^[A-Za-z0-9._-]{1,128}$` (rejects log forging / header injection)                                                                                                                                                                              | After otelgin so every downstream log line has a stable request id within the span                                                              |
| `AuditMeta`         | Puts `audit.Meta` in the request context: `via = ui`, the client address, the user agent and the request id                                                                                                                                                                                                                   | After `RequestID`, whose id it copies                                                                                                           |
| `RoleBook`          | Puts an empty role book in the request context (`rbac.WithRoleBook`), so the custom roles of a kind are read once per request                                                                                                                                                                                                 | Before anything that computes permissions                                                                                                       |
| `Recovery`          | `defer recover`s panics; logs stack at error; returns 500                                                                                                                                                                                                                                                                     | **Wraps** Logging - a panic that unwinds _through_ Logging without being caught would skip the access-log line for the panicked request         |
| `BodyLimit`         | Wraps the request body in `http.MaxBytesReader` at 2 MiB (`middleware.MaxBodyBytes`)                                                                                                                                                                                                                                          | Before every handler: most handlers bind JSON before they know whether the caller may touch the object                                          |
| `CSRF`              | Double-submit cookie enforcement. Safe methods (GET/HEAD/OPTIONS) ensure the cookie exists; unsafe methods (POST/PUT/PATCH/DELETE) require the `X-CSRFToken` header or the `_csrf` form field to match. Skips static/healthz paths; full semantics in [Auth and sessions](/development/architecture/server/auth-and-sessions) | Before `SessionMiddleware` so an unsafe-method request with a missing/bad token fails-fast 403 without paying the per-request session DB lookup |
| `Logging`           | Slog access log per request: method, path, status, duration, request_id                                                                                                                                                                                                                                                       | After Recovery so it sees the final 500 status if there was a panic                                                                             |
| `Metrics`           | Counts and times every request by route template (`telescope_http_*`)                                                                                                                                                                                                                                                         | Beside Logging, for the same reason                                                                                                             |
| `EnvelopeErrors`    | For `/ui/v1/` only: reads the first 16 KiB of a 200 answer and logs a warning when the envelope carries errors or a failed validation                                                                                                                                                                                         | A `/ui/v1` failure is HTTP 200, so the access log alone does not show it                                                                        |
| `SessionMiddleware` | Reads the session cookie, looks up the row, attaches `*common.UserInfo` to context if valid; clears stale cookies; bounds the DB call to 2s; never blocks the request                                                                                                                                                         | Last, so every route handler sees the auth context                                                                                              |

With `TELESCOPE_DEV_REQUEST_DELAY` set, a development-only middleware in front of all of them sleeps for that duration before every request, so loading states can be looked at. The server logs a warning when it is on.

After the public routes are registered, `RequireAuth` is mounted as middleware. Because gin's `engine.Use()` applies to routes registered _after_ the call, this gates everything that follows (the `/ui/v1` handlers and the UI handler's NoRoute fallback) without affecting the already-registered auth/healthz routes. See [Auth and sessions](/development/architecture/server/auth-and-sessions) for `RequireAuth` semantics.

Code: middleware is in [`server/internal/web/middleware/`](https://github.com/iamtelescope/telescope/blob/main/server/internal/web/middleware/); the auth middlewares live in [`server/internal/auth/middleware.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/auth/middleware.go).

## Long reads and the write deadline

`http.Server.WriteTimeout` (60s, `app.go`) runs from the end of the request headers to the end of the response, so it covers the handler's own work - a read from ClickHouse included. It stays 60s for every route. The `/ui/v1` read routes (data, graph data, combined, autocomplete, JSON keys, context columns, metadata status) push it out at the top of the handler with `http.NewResponseController(c.Writer).SetWriteDeadline(now + guardrails.MaxTimeout + 30s)` (`extendWriteDeadline`): the ceiling, not the query's own timeout, because the handler runs before `Acquire` has read the limits. The real timeout is the domain's `ctx`.

`ResponseController` reaches the connection through `Unwrap()`. Any middleware that swaps `c.Writer` for a wrapper must give the wrapper an `Unwrap() http.ResponseWriter` - `gin.ResponseWriter` as an interface does not carry one, so embedding it is not enough. `EnvelopeErrors`'s `bodyCapture` has one, and `TestEnvelopeErrors_KeepsTheWriteDeadlineReachable` holds it. Without it the deadline silently stays at 60s; the read handlers log `cannot extend the write deadline of a read` when that happens.

`ReadTimeout` (30s) needs nothing: once the body is read, `net/http` clears the read deadline for its background read.

## `/user` - auth smoke-test page

Inline handler in `web/router.go` (`userPage`). It reads `*common.UserInfo` from the request context (set by `SessionMiddleware`) and renders a small HTML page with the username, the user ID and a Sign-Out button that posts to `/logout`. Protected by `RequireAuth`.

It is a smoke-test surface, not a profile page: it shows that the auth chain (login → session → context propagation → guarded route) works in a browser with no frontend bundle built. The SPA does not link to it. Don't add features to this handler.

## Health and readiness

```
GET /healthz → 200 "ok"   (no DB touch; liveness probe)
GET /readyz  → 200 "ok" or 503 "not ready"  (pings DB through Pinger; the error goes to the log)
```

Both bypass `RequireAuth` via the public allowlist (see auth doc).

`/readyz` bounds the ping with `context.WithTimeout(ctx, 2*time.Second)` so a starved or locked pool surfaces as 503 - Kubernetes marks the pod not-ready rather than killing it for a liveness timeout. This avoids the cascade where a slow DB query blocks readiness, which blocks rolling restart, which keeps the slow query going.

The handler uses `common.Pinger`, not `*pgxpool.Pool` directly. App wires a `common.Readiness` as the implementation: it pings the store, and answers `common.ErrDraining` once the process is shutting down, which the router does not log. A health endpoint that needs another dependency follows the same interface-supplied-by-app pattern.

## Embedded UI

```
internal/web/ui/
  embed.go              # //go:embed all:dist
  handler.go            # Handler, NewHandler, RegisterRoutes
  dist/
    placeholder.html    # committed; served when no bundle was built
    .gitkeep            # so the dir survives clean-ui
    index.html, static/ # the bundle, copied in by `make -C server ui`; ignored by git
```

`embed.go` uses `//go:embed all:dist` - the `all:` prefix matters: without it, hidden and underscore-prefixed files the bundler may emit are silently skipped, manifesting as missing assets at runtime rather than build failure.

`placeholder.html` is committed so the package compiles on clean checkouts (no Node.js required for backend-only CI). `make -C server ui` copies the real bundle next to it; `make -C server clean-ui` removes the bundle again. The handler serves `index.html` and falls back to `placeholder.html` when there is none.

### Routes the UI handler registers

| Route                       | Behavior                                                                                                            |
| --------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| `GET /static/*filepath`     | Serves from `dist/static/` via `engine.StaticFS`, wrapped in `noDirFS`. Registered only when the bundle is embedded |
| `NoRoute` (everything else) | See below. Files at the root of `dist/`, `/favicon.ico` included, are served from here                              |

**`noDirFS`** wraps the static FS so `http.FileServer` cannot auto-generate HTML directory listings of `/static/`. Listings would expose every embedded asset name (chunk hashes, vendor library versions, source map URLs) - a free fingerprinting vector for attackers.

### NoRoute classification

`NoRoute` runs only when no other handler matched. The classification is:

1. **Method check**: non-GET/HEAD → 404 JSON. (POST `/dashboard` returning SPA HTML 200 would mislead proxies and scanners.) Every 404 JSON here is the `/ui/v1` envelope: `result: false` with `errors: ["not found"]`.
2. **Excluded prefix**: paths matching `/ui` or `/ui/...`, or `/api` or `/api/...` (case-insensitive, `noRouteExclusions`) → 404 JSON. `/ui` is the prefix of the UI's API, so a misrouted client gets a clear 404 instead of a confusing HTML body. No route is registered under `/api`; a request there gets the same JSON 404 and never the SPA.
3. **Try root file**: the bundler emits some files at `dist/` root (favicon, Monaco workers like `editor.worker.js`/`json.worker.js`). `tryServeRootFile` looks them up in `distFS` and serves with `mime.TypeByExtension`. Without this, Monaco editor breaks in production.
4. **Asset-shaped 404**: if the last URL segment contains a `.` (looks like a file), 404 JSON instead of SPA HTML. SPA routes don't have file extensions; serving `index.html` for `/missing.css` would mask real 404s and confuse devtools.
5. **SPA fallback**: serve `dist/index.html` so the client-side router takes over.

Code: [`server/internal/web/ui/handler.go`](https://github.com/iamtelescope/telescope/blob/main/server/internal/web/ui/handler.go).

## Public vs guarded routes

The auth subsystem's `RequireAuth` middleware enforces auth on everything not in this allowlist:

```go
// internal/auth/middleware.go
var publicExactPaths = map[string]struct{}{
    "/login":       {},
    "/signup":      {},
    "/logout":      {},
    "/favicon.ico": {},
    "/healthz":     {},
    "/readyz":      {},
}
var publicPathPrefixes = []string{
    "/static/",      // the frontend bundle's assets
    "/auth/assets/", // CSS + logo for the server-rendered login/signup pages
}
```

**Children do not inherit bypass.** `/login/admin/settings` does NOT match `/login` and therefore IS gated by RequireAuth. A prefix match on these paths would be a bypass into the SPA: the fallback serves `index.html` for any unknown path.

Routes registered before `RequireAuth` - the provider sign-in routes, the OAuth endpoints, `/mcp` - are public by registration order and are not in this list.

`/static/` and `/auth/assets/` are the two entries that intentionally allow children, because the built-asset tree and the assets of the sign-in pages are public.

When you add a new public endpoint, add it to one of these two collections in `auth/middleware.go`. When in doubt, prefer `publicExactPaths`.

## Metrics and OpenTelemetry

The main port serves no metrics: `/metrics` lives on the ops address, a separate server outside this router - see [Observability](/development/architecture/server/observability). `middleware.Metrics` counts every request here by route template.

OTel tracing: `/healthz` and `/readyz` are excluded from tracing so probe traffic doesn't flood the exporter - see [Observability](/development/architecture/server/observability) for the OTel exporter setup and the `untraced` filter.

## Framing

`web.FrameAncestors` wraps the whole engine in `app.go`, outside gin, so every response of the main port carries the framing headers - the SPA, `/ui/v1`, the sign-in pages, static assets and 404s alike. With `http.frame_ancestors` empty (the default) it sends `Content-Security-Policy: frame-ancestors 'none'` and `X-Frame-Options: DENY`. With a list it sends `frame-ancestors` with those origins and no `X-Frame-Options`, which cannot express a list. The config loader accepts only `'self'` or a bare `scheme://host[:port]` origin, so nothing can break out of the directive. This is the only CSP Telescope sends; a full policy (`default-src` and the rest) is not set.

## What's NOT here

- **A general rate-limit middleware**: there is none. Two specific limits exist: the sign-in and OAuth endpoints throttle themselves against a counter in Postgres (see [Auth and sessions](/development/architecture/server/auth-and-sessions)), and `APIRateLimit` applies the API rate of the system guardrails to `/ui/v1` (see [API](/development/architecture/api)).
- **Per-route authz**: `RequireAuth` either passes or 401/redirects, and that is all the HTTP layer decides. Authorization is not a route attribute here - it is enforced per object in the domain services (`rbac.RequireGlobalPermission`, `RequireConnectionPermission`, `RequireSourcePermission`), because the answer usually depends on _which_ source or connection the request names, which the router does not know.
- **A second JSON envelope**: the response package owns `UIResponse` for the SPA's endpoints. The public API is gRPC, with its own error model - see [API](/development/architecture/api). `/mcp` answers in JSON-RPC, as its protocol says.
