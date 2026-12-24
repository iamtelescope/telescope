---
title: 'Talking to the server'
description: 'The /ui/v1 envelope, validation, cancellation, CSRF and secrets, as the UI sees them.'
---

All requests go through `api/http.ts`. Pages call typed functions in
`api/<area>.ts`, never `fetch`.

## The envelope

`/ui/v1` answers HTTP 200 with:

```ts
interface UIResponse<T> {
  result: boolean
  data?: T
  errors: string[]
  messages: string[]
  validation: {
    result: boolean
    fields: Record<string, string>
    columns: Record<string, string>
    non_field: string[]
  }
  aborted?: boolean
  transportError?: boolean
  systemLimit?: SystemLimitRefusal
}
```

**Nothing throws.** Every path - network failure, non-2xx, bad JSON, abort -
resolves to a `UIResponse`. A caller distinguishes five outcomes:

| Outcome                             | How it looks                               | What to do                                   |
| ----------------------------------- | ------------------------------------------ | -------------------------------------------- |
| Success                             | `result: true`, `validation.result: true`  | use `data`; toast `messages`                 |
| Validation failure                  | `result: true`, `validation.result: false` | show `validation.fields` inline on the field |
| Application or infrastructure error | `result: false`, `errors` set              | toast the errors                             |
| Never reached a handler             | `result: false`, `transportError: true`    | "server unreachable", not "server said no"   |
| Cancelled                           | `aborted: true`                            | do nothing - it is not a failure             |

A form with steps checks a step on **Next** with the rules of the server
(`sourceValidation.ts` for a source, `connectionValidation.ts` for a
connection), so a save is not where the reader first
hears of them. A save that is refused all the same opens the step that owns the
field and lists the messages above it: a field that no control shows must not
go unsaid.

A form without steps has the same duty. It puts `validation.fields` on its
fields and then calls `toast(response, shown)` of `useResponseToast` with the
names of the fields it shows; the toast says the rest of the refusal. A form
with a place for a general error fills it from `unshownRefusals`
(`api/refusal.ts`) instead.

Check `aborted` before rendering an error: an aborted request has no message
and would otherwise show as an empty failure. `useResponseToast` already
ignores it.

### Over a system guardrail

Every `/ui/v1` route can refuse a request because the caller is over the API
rate of the [system guardrails](/concepts/guardrails#system-guardrails). The
refusal is an ordinary `result: false` with `data.limit.kind: "system"`. It is
handled in one place, not by each caller:

- `http.ts` reads it into `systemLimit` and reports it to `systemLimitGate`
  (`api/systemLimit.ts`). `main.tsx` listens there and shows one warning toast
  with the server's sentence: which limit, and when to retry.
- The gate holds the next refusals back until that toast closes. A page over
  the limit has every request refused, the polls included; without the gate
  each of them would add a toast.
- `useResponseToast` skips a response with `systemLimit`, so the error is not
  shown a second time. A caller that renders `errors` itself checks
  `systemLimit` first.

A refusal by a connection's or a source's guardrail has `data.limit.kind`
`connection` or `source` and is not part of this: the explorer handles it,
with `limitRefusal` from `api/guardrails.ts`.

### An object that another tool manages

A change or a delete of an object with a `manager` label, such as one that
Terraform manages, is refused with `result: false` and
`data.managed.manager`. It too is handled in one place:

- `http.ts` reads the label (`managerOf`, `api/managed.ts`) from the answer to
  a `POST`, `PATCH` or `DELETE` and waits for `managedGate.confirm`.
  `ManagedConfirm`, mounted once in `main.tsx`, asks the person.
- A yes sends the same request again with the header
  `X-Telescope-Ignore-Manager: true`; the caller gets the answer of the second
  request. A no gives the caller `aborted: true` and no errors: the person has
  decided, so the caller shows nothing.
- No page sends the header itself.
- Every object shows its label before the person starts: `ManagedAlert` on the
  page, form or dialog of one object, `ManagedLabel` in a table where each row
  is an object of its own, such as a role binding, an override or a saved view.
  One page has at most one `ManagedAlert` in view for one object.
- Removing the label is a call of its own, `POST .../unmanage` or
  `.../unmanage-role` (`api/unmanage.ts`), with no gate: its own dialog has
  asked. The server changes the label and nothing else, with the right that an
  edit of the object needs. `UnmanageControl` holds the dialog, and the form
  under it keeps what was typed.

`validation.fields` is one message per field, not an array. `fields` and
`columns` carry the same content; read `fields`.

## Paths and the base prefix

Callers pass paths as the Go router registers them (`/ui/v1/sources`).
`http.ts` adds the deployment prefix (`withBase`). Do not add it yourself and do
not build absolute URLs.

Query strings for lists are built with `withListParams` from `api/listing.ts`,
which leaves out unset values.

## CSRF

Mutating methods send `X-CSRFToken`, read from the `csrftoken` cookie, which is
deliberately **not** HttpOnly. Without the cookie the request is not sent at
all: it would only come back as a CSRF rejection that names the wrong cause.

Over HTTPS the cookie is `__Host-csrftoken` (with a suffix when there is a
base path). The server puts the exact name into `index.html` as
`window.__TELESCOPE_CSRF_COOKIE__`, and `api/csrf.ts` reads that cookie; with
no injected name (the Vite dev server) it reads `csrftoken`.

## Cancellation

A component that fetches owns an `AbortSignal` through `useAbortableEffect`
(`app/useAbortableEffect.ts`):

```ts
useAbortableEffect(
  (signal) => {
    void getSource(slug, signal).then((response) => {
      if (response.aborted) return
      // ...
    })
  },
  [slug],
)
```

- It runs only when the dependencies really change, so StrictMode's double
  mount does not fire the request twice.
- A superseded request - another slug, another page - is aborted, so a slow old
  response cannot overwrite a newer one.
- A request can outlive its component's unmount; guard state updates that would
  matter.

Plain `useEffect` + `AbortController` is the wrong shape here: in development
it fetches twice on every page open.

## Wire types

Wire types live next to the calls in `api/<area>.ts` and keep the server's
snake_case names. Convert only where the UI needs a different shape - the
whoami user (`toUser`), the source wizard's column array (`sourceDraft.ts`) -
and do it at that boundary, once.

## Secrets

Secrets are write-only. A GET returns which secrets are set, never their values.
A PATCH is sparse: **absent = keep, a value = replace, `''` = clear.**
`pages/connections/SecretField.tsx` implements this for the connection forms.

In the form, clearing is its own action, never an empty input. Erasing what was
typed takes the key out of the patch again (keep); only the **Clear** button
puts `''` in it. An input emptied by accident must not wipe a credential.

A connection whose destination changes (host, port, ssl, verify, CA
certificate, server host name; on a Kubernetes connection with cluster
credentials: server, CA certificate, TLS server name) needs its stored secrets
in the request, unless the caller holds `retarget`. `pages/connections/retarget.ts` mirrors the server's
rule: `secretReentry` tells each `SecretField` to ask for the value again, or to
say that the stored one goes to the new address. `RetargetAlert.tsx` says the
same above the fields, where it cannot be missed: red without `retarget`, yellow
with it, and a **Restore the address** action. It links to the section "A new
destination needs the secrets again" of `concepts/connection.md` by its anchor:
rename that heading and the link breaks. The server decides; the form
only says it before the request.

A Kubernetes connection keeps only the secrets of its auth mode, and a
kubeconfig read from `kubeconfig_path` keeps none. `secretKeys(kind, data)` in
`api/connections.ts` gives them for the data on screen, and the payload drops a
secret typed for the other mode, which the server would refuse.

The app config carries `kubeconfig.enabled` and `kubeconfig.allowed_paths` from
the server config, and `in_cluster`: whether the server runs in a pod with a
ServiceAccount token. The form hides the kubeconfig and in-cluster modes when
they are off (a saved connection in one shows that it does not work) and lists
the masks under the path field; the server checks all of it again on save.

## Bootstrap

Before the router renders, `BootstrapProvider` loads whoami and the app config.
An anonymous user is sent to the server-rendered `/login`. An unreachable server
gets a retry screen instead, because `/login` lives on the same server and
redirecting there would strand the user on a proxy error. A whoami refused by
the API rate of the system guardrails gets the same screen, with "Too many
requests" and the server's sentence: over a limit is not signed out.

The app config also carries the server's maximum for an MCP log query
(`mcp_logs`), which the Guardrails forms name in their hints.
