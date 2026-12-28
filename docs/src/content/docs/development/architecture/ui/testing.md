---
title: 'Testing'
description: 'Unit tests for pure logic, Playwright for everything that needs a browser, and how components expose themselves to tests.'
---

Two kinds of test and nothing in between.

## Unit tests: pure logic only

`make test-ui` runs Vitest (`ui/vitest.config.ts`, a file of its own because
Vitest's config type and Vite's plugin types disagree).

- `src/**/*.test.ts`, next to the code they test.
- **Pure:** no jsdom, no Testing Library, no rendering. If a test needs a DOM,
  it belongs in the browser suite.
- What deserves one: logic where a silent change gives wrong results rather than
  a crash - URL parsing (`listState`, `useExplorerState`), request mapping,
  the source form's round trip (`sourceDraft`), path parsing, wording of counts.

To make logic testable, pull it out of the hook or component into a plain
function in its own module. `app/listState.ts` is that split for
`useServerList`.

## Browser tests: Playwright

`e2e/browser/specs/` runs against the real bundle and a real server, inside the
e2e suite (`make test-e2e`; the `browser_smoke` task). Specs:

| Spec                          | Covers                                                                                                                    |
| ----------------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| `smoke.spec.ts`               | the prerendered login signs in; the SPA boots and the explorer shows rows                                                 |
| `pages.spec.ts`               | every route renders; an unknown path gets the not-found page                                                              |
| `journey.spec.ts`             | an admin builds a source and grants a second user access; signup closes                                                   |
| `invite.spec.ts`              | an invited user trades the code for a password and signs in                                                               |
| `pagination.spec.ts`          | every paged table, every searchable picker, the page-size memory                                                          |
| `guardrails.spec.ts`          | limits saved, a query refused over them, overrides, the usage page                                                        |
| `audit.spec.ts`               | the audit log, a History tab and the Security log show a change and a sign-in; the order, the links, the default columns  |
| `oauth-consent.spec.ts`       | the consent screen in each of its states, on stubbed answers                                                              |
| `oauth-flow.spec.ts`          | the OAuth flow with nothing stubbed: sign-in, consent, code, tokens, refresh, revoke; the consent screen cannot be framed |
| `oidc.spec.ts`                | an OIDC provider signs users in, owns their mapped groups and refuses the others                                          |
| `api-to-ui.spec.ts`           | objects made through the gRPC API - a saved view, a user, a role, a group, a service account - show in the UI             |
| `api-to-ui-revoked.spec.ts`   | a role revoked through the API takes the source away                                                                      |
| `connection-form.spec.ts`     | each step of the connection form is checked on Next; a refused save lists every message                                   |
| `source-form.spec.ts`         | the same for the form of a source; a column opens from its whole header; the default severity mappings                    |
| `source-menu.spec.ts`         | the menu of the source in the explorer, for an admin and for a reader who may only use the source                         |
| `roles.spec.ts`               | a long list of permissions is folded; the page of a role says what each one allows                                        |
| `kube-contexts.spec.ts`       | the contexts of a kubeconfig: listed with no request to a cluster, the filter built from the rows, one or all tested      |
| `namespaces-preview.spec.ts`  | the namespaces that unsaved settings of a Kubernetes source keep                                                          |
| `collection.spec.ts`          | the Status, Collected and Collector tabs of a Kubernetes source, on the metadata that `create_demo_sources` fills in      |
| `provider.spec.ts`            | where an account signs in, in the list, on its page and in a group                                                        |
| `timestamp.spec.ts`           | one format of a moment, and what its tooltip says                                                                         |
| `connection-retarget.spec.ts` | a change of a connection's address asks for the secret again; who may move it with the stored one                         |
| `raw-query-link.spec.ts`      | a link with raw SQL waits for Execute; a link without it runs on open                                                     |
| `facets.spec.ts`              | the facets panel counts values, its `=` filters on one, the hidden panel stays hidden                                     |
| `load-more.spec.ts`           | older rows go under the ones on screen, for the query that ran; the end, an error, a new Execute, many rows at one time   |
| `status.spec.ts`              | the Status tab of a source and of its connection                                                                          |
| `system-guardrails.spec.ts`   | the System tab of the guardrails: the API and MCP rates, system overrides, who may use MCP                                |
| `shots.spec.ts`               | screenshots for the documentation and the website, both themes                                                            |

`oauth-flow.spec.ts` needs the OAuth server on, and it is on only behind https
or on a loopback address. The suite's server is configured as
`http://localhost:9898`; the spec opens that port inside the browser container
and forwards it to the server, and runs a small HTTP server on `127.0.0.1` as
the client. The suite's server also lets the origin of that client embed it
(`http.frame_ancestors`), which is what the framing test needs: a page of that
origin holds the frames. The page is on loopback too, because the browser does
not let a page of a public address put a loopback address in a frame.

A new feature that changes list behaviour adds its case to
`pagination.spec.ts`, which holds all of them; it seeds its rows through the API
and removes them afterwards.

`e2e/browser/README.md` covers running a spec headed against a running suite and
reading a failure's trace.

## Test hooks: `qa`

Gravity components take a `qa` prop and render it as `data-qa`; Telescope's own
components take the same prop (they extend `QAProps`). Tests find elements with
`page.getByTestId(...)` (`testIdAttribute: 'data-qa'` in
`e2e/browser/playwright.config.ts`).

- Put `qa` on what a test has to find: tables, filters, dialogs, primary
  buttons. A component that renders several marked parts derives them from one
  `qa` (`DataTableCard`: the card, its filter, its empty state, its pager).
- Use roles and visible text for things a person would read; `qa` for
  structure that has no stable text.
- Prefer one fixed `qa` over one built from data. `ConfirmDialog`'s buttons are
  the same on every dialog, because only one is ever open.
