---
title: 'API'
description: 'The public API transport: the contract in api/, interceptors, errors, lists, updates and how to add a service.'
---

Telescope has a public API, and it is gRPC only: `internal/grpcapi` serves it
on `grpc.addr` (default `:9900`). What a client sees - services, methods,
authentication - is in [Public API](/api); this page is how the server
side is built. The place of the package among the layers is in
[Layers and import rules](/development/architecture/server/layering).

`internal/grpcapi` is a transport like `web`, and holds only what a transport
should: proto messages turned into domain structs and back, field masks, page
tokens, and the mapping of domain errors to status codes. No checks and no
logic - those are in the domain, where `web` and any other caller reach them
too.

## How it is built

- **Contract.** The `.proto` files and the generated Go code live in `api/`, a
  Go module of its own, so a client imports the stubs without the server.
  `server/go.mod` pulls it in with `replace => ../api`. `make proto` formats,
  lints and regenerates; the code is committed and CI fails when it drifts.
- **No store handle, no `auth`.** The server holds no `store.Store` and
  calls no store method; it imports `store` only for types (`store.AuditEvent`,
  the user kind constants). It gets its token check as a function
  (`grpcapi.Options.Authenticate`), wired in `app/deps_grpc.go` to
  `auth.AuthenticateAPIToken`, the only place a token is checked.
- **Interceptors**, outermost first: access log (one line per call: method,
  status, duration, caller - outside recovery, so a panicking call is still
  logged), panic recovery (`INTERNAL`, stack to the log), then authentication.
  Every refusal answers the same `UNAUTHENTICATED`, but logs its reason -
  missing header, wrong scheme, or the `auth.ErrToken*` cause (unknown,
  expired, owner disabled) with the token's display prefix, never the token.
  Health and reflection are the only services reachable without a token; the
  list is `publicServices` in `interceptors.go`. Last comes the system rate
  limit (`systemRateUnary` / `systemRateStream` in `guardrail_system.go`): one
  `guardrails.AcquireSystem` per authenticated call, `RESOURCE_EXHAUSTED` when
  it refuses and `INTERNAL` when the check itself fails. `/ui/v1` has the same
  check as a gin middleware right after `auth.RequireAuth`
  (`guardrailshandler.APIRateLimit`), on paths under `/ui/v1/` only, and it
  spends the same counter.
- **Shutdown** runs in parallel with the HTTP server's, under the same
  deadline, and closes the listener even when `Serve` was never reached.
- **Errors.** Each service has one `errorTable` (`connectionErrors`,
  `sourceErrors`, `rbacErrors`, `userErrors`, `serviceAccountErrors`): domain sentinel or error type → code, message, and for
  `FAILED_PRECONDITION` a reason. Reasons are `telescope.v1.ErrorReason`
  values from `errors.proto`, never strings in Go; an error that carries
  `ErrorInfo.metadata` implements `errorMetadata()`. `*listing.InvalidError`
  becomes `INVALID_ARGUMENT` on the request field (`q` → `query`). Anything the
  table does not know goes through `toStatus`: `INTERNAL`, generic message,
  original in the log.
- **Field errors.** The domain names fields as the UI form does (`host`,
  `data`). `fieldViolations` turns them into request paths
  (`connection.clickhouse.host`) through a per-service table in the
  converter; `TestFieldPaths_EveryDomainKeyHasAPath` lists the domain's keys.
- **Lists** (`paging.go`). `planList` reads `page_size`, `page_token` and
  `order_by` into the domain's `listing.Page` and `listing.Sort`; `next` builds
  `next_page_token` and `total_size` from the result. The token is base64url
  JSON of the offset plus a fingerprint of the method and every parameter but
  `page_size`, so a token from another query is refused. No signature: the
  token holds only an offset. Each service maps `order_by` names to domain sort
  keys (`create_time` → `created_at`).
- **Updates are patches the domain applies** (`fieldmask.go`,
  `domain/patch`). The transport never reads the object to merge into: a
  read outside the domain's transaction lets a concurrent change be written
  back over - an edit of a description can re-enable an account that was
  disabled in between. `requestMask` checks the request alone - paths
  through `OUTPUT_ONLY` or `IMMUTABLE` fields (from
  `google.api.field_behavior`), a path into a `oneof` branch other than the
  one sent, a `REQUIRED` field named but sent empty; an empty mask means every
  populated writable field. The converter turns the request into the domain's
  input and the proto paths into a `patch.Mask` of domain paths
  (`clickhouse.host` → `data.host`, `clickhouse.password` →
  `secrets.password`). The domain's `Update` takes both; in one transaction
  it locks the row, builds the current input from it, copies only the masked
  fields (`applyPatch`, one explicit line per field), validates and
  authorizes the result, writes and audits. `/ui/v1` sends the whole form
  with `patch.All()`. `TestUpdateHandlers_NeverReadAndMerge` fails a handler
  that converts a read object to proto to merge into it.
- **Permission before validation.** A caller without the right gets
  `PERMISSION_DENIED` or `NOT_FOUND` whatever the request holds, so the
  handler does not check fields the domain checks after its permission check;
  it only shapes them (`subject.kind` or `subject.name`, `members[i].kind`).
  A handler validates only what decides which domain to call, such as the
  `resource` of `AccessService`, and the shape of the request itself, which
  reads nothing stored: `requestMask` refuses an `update_mask` with an unknown
  path before the domain checks permission, and the answer is the same for
  an object that exists and one that does not.
- **One service over several domains.** `AccessService` (`access.go`) serves
  role bindings on four kinds of resource, each owned by its own domain
  (`domain/rbac` for the global resource, `sources`, `connections`,
  `serviceaccounts`). `target` switches once on `resource.kind` and returns a
  `bindingTarget` - list, revision, grant, revoke, set, manager and the error
  table - so `ListRoleBindings`, `GrantRole`, `RevokeRole`, `SetRoleBindings`
  and `SetRoleBindingManager` are one code path. MCP has the same calls for the
  label as gRPC: the argument `manager` of the create and change tools,
  `set_user_manager` and `set_role_binding_manager`. `/ui/v1` can only remove a
  label.
  The domains share the binding shape through `domain/rolebinding`: the
  `Subject`, the list query and its store parameters, the subject lookup and
  the row conversion. There is no common domain service.
- **Tests.** `testutil.NewGRPC` serves the real interceptors over TCP to a
  generated client. `TestGRPC_EveryTelescopeMethodNeedsAToken` walks every
  registered `telescope.v1` method, so a new one is covered without being
  listed, and `TestGRPC_EveryTelescopeMethodHasARule` calls each one as a user
  with no rights and fails for a method missing from its `withoutRights`
  table.

## Adding a service to the gRPC API

1. **Domain first.** `List<X>` returns the same `<X>` as `Get<X>`; `Create`
   and `Update` return the object; a taken slug is a sentinel
   (`ErrSlugTaken`), not a field error; nothing transport-shaped (bytes of
   JSON, wire names) in or out.
2. **Contract.** A `.proto` in `api/proto/telescope/v1`: AIP standard methods,
   `slug` + `name`, `uid`, `create_time`/`update_time`, a `field_behavior` on
   every field, a comment on every message, field and method, new reasons in
   `errors.proto`. `make proto` runs `buf` and `api-linter`
   (`api/api-linter.yaml` lists every disabled rule and why).
3. **Converters** `<x>_convert.go`: proto ↔ domain, the `order_by` map, the
   field-path table.
4. **Handlers** `<x>.go`: caller from the context, convert, call the domain,
   convert back or through the service's `errorTable`. No checks. An object
   that can change takes `etag`, `validate_only` and `ignore_manager` and shows
   `manager`: the handler puts them into the context for the domain
   (`domain/conditional`, `managed.WithIgnore`), and an interceptor marks an
   update without an `update_mask` with `managed.WithImplied`. The rule of
   the label is in [Data access](/development/architecture/server/data-access).
5. **Wire** the domain service into `grpcapi.Options`, `app/deps_grpc.go` and
   `testutil.NewGRPC`.
6. **Tests**: converter round trips, a row per method in `withoutRights`, and
   integration tests in `server/integration`.
