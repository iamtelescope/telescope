---
title: 'UI architecture'
description: 'How the React frontend is put together: its shape, the rules a change to it has to respect, and where things live.'
---

The frontend - everything under `ui/`. When a change breaks one of these rules
on purpose, update the page in the same change.

## Shape

- **Stack:** React 19, `@gravity-ui/uikit` + `@gravity-ui/navigation`,
  react-router (data router), Vite, CSS Modules, TypeScript.
- **One bundle, embedded.** `make build-release-server` builds `ui/` and embeds
  it into the Go binary. In development `make run-ui` serves it on 5174 and
  proxies `/ui/v1` and the auth paths to the Go server
  (`ui/vite.config.ts`), so the browser sees one origin.
- **Any subpath.** The bundle is built with `base: './'`; the server injects the
  prefix at request time (`window.__TELESCOPE_BASE__`). `app/basePath.ts` reads
  it once; the router's `basename` and the fetch client use it. Never hard-code
  a leading `/` into an `href` or `fetch` outside those two.
- **The login pages are not the SPA.** `src/login/` is prerendered to static
  HTML by a separate SSR build (`vite.login.config.ts`, `make login-template`)
  into `server/internal/auth/templates/`, which are committed. The SPA itself
  never renders for an anonymous visitor.

## Core principles

1. **Gravity first.** Check what `@gravity-ui/uikit` ships before writing a
   component; custom markup is the exception and says why. See
   [Pages and components](/development/architecture/ui/pages-and-components).
2. **Tokens, not frameworks.** CSS Modules against `--g-*` tokens. No utility
   classes, no second design system.
3. **Nothing throws on the wire.** Every request resolves to a `UIResponse`;
   callers branch on `result`, `validation.result`, `aborted` and
   `transportError`. See [Talking to the server](/development/architecture/ui/server).
4. **The server decides, the UI explains.** Permissions are enforced by the
   server. The UI hides or disables what the caller cannot do, from the
   `permissions` the server sends, so nobody meets a control that fails.
5. **The URL is the state worth sharing.** What a person would paste into
   chat - a list's page and filter, the explorer's query, the open tab - lives
   in the query string. Preferences live in `localStorage`. See
   [State](/development/architecture/ui/state).
6. **Lists are paged by the server.** Tables run on `useServerList`, pickers on
   `useRemoteSearch`. No component loads a whole table to filter it locally. See
   [Lists](/development/architecture/ui/lists).
7. **A loading page is the page.** Skeletons mirror the real layout - the real
   tabs, headings and column headers - and the one loading signal is the
   spinner after the breadcrumbs.
8. **Tests are pure or in a browser.** Vitest covers pure logic; anything that
   needs a DOM goes to the Playwright suite. See
   [Testing](/development/architecture/ui/testing).

## Reading order

1. [Pages and components](/development/architecture/ui/pages-and-components) -
   the page frame, detail pages, skeletons, the shared components
2. [Talking to the server](/development/architecture/ui/server) - the envelope,
   validation, cancellation, permissions
3. [State](/development/architecture/ui/state) - what goes in the URL, in
   storage, in the component
4. [Lists](/development/architecture/ui/lists) - paged tables and searchable
   pickers
5. [Testing](/development/architecture/ui/testing) - unit and browser tests

## Where things live

| What          | Where                                                                                                                                                                                                                                                                              |
| ------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Entry         | `src/main.tsx` - `StrictMode` → theme → toaster → `ErrorBoundary` → `BootstrapProvider` → router                                                                                                                                                                                   |
| Bootstrap     | `app/BootstrapProvider.tsx` - whoami + config before anything renders; `useCurrentUser`, `useAppConfig`                                                                                                                                                                            |
| Routes        | `app/routes.tsx` - one `AppShell` layout route; `RequirePermission` gates whole pages. Objects are addressed by slug; create pages live under `/-/new`. One route sits outside the shell: `/oauth/consent`                                                                         |
| Slugs         | `api/slug.ts` - `SLUG_PATTERN` (the server's format), `slugify` (the name-to-slug rule the server uses), `slugError` for the field                                                                                                                                                 |
| Shell         | `app/AppShell.tsx` - the aside navigation; `app/settings/` - the settings panel (appearance, API tokens, MCP connections, security log)                                                                                                                                            |
| Transport     | `api/http.ts` (envelope, CSRF, abort), `api/csrf.ts`, `api/listing.ts` (`Page<T>`, `ListParams`)                                                                                                                                                                                   |
| API clients   | `api/<area>.ts` - one per server area, wire types next to the calls                                                                                                                                                                                                                |
| App hooks     | `app/useAbortableEffect.ts`, `app/useServerList.ts`, `app/useRemoteSearch.ts`, `app/useResponseToast.ts`, `app/storage.ts`, `app/theme.tsx`                                                                                                                                        |
| Page frame    | `components/layout/Page.tsx` (action bar, crumbs, tabs, loading), `components/layout/Section.tsx`                                                                                                                                                                                  |
| Shared pieces | `components/table/DataTable.tsx` (the one table); `components/common/` - `DataTableCard`, `TablePagination`, `TableSkeleton`, `LoadMoreRow`, `CrumbSwitcher`, `ConfirmDialog`, `SubmitButton`, `TopProgress`, …                                                                    |
| Forms         | `components/form/` - `FormField` (label above the control), FlyQL fields                                                                                                                                                                                                           |
| Access tab    | `components/rbac/AccessControl.tsx` - role bindings for a source or a connection                                                                                                                                                                                                   |
| Audit log     | `audit/` - `AuditLog` (filter, window, cursor pages, record drawer), `HistoryPanel` for an object's History tab, `changes.ts` flattens a record's diff                                                                                                                             |
| Charts        | `components/chart/` - `Chart` (`@gravity-ui/charts`) and `TimeSeriesChart` (yagr)                                                                                                                                                                                                  |
| Pages         | `pages/{sources,connections,rbac,serviceaccounts,guardrails,logs,audit,oauth}/`                                                                                                                                                                                                    |
| Explorer      | `explorer/` - the log explorer; `useExplorerState.ts` owns its URL state                                                                                                                                                                                                           |
| Transformers  | `explorer/flyqlRegistries.js` - FlyQL transformers and renderers, applied in the browser. The server keeps a Go copy of the transformers for the API; both run the shared cases in `tests-data/transformers/`, so a new transformer goes into both registries and into those files |
| FlyQL glue    | `sdk/` - serialisation, validation, time ranges                                                                                                                                                                                                                                    |
| Login pages   | `login/` - prerendered, not part of the SPA bundle                                                                                                                                                                                                                                 |
| Browser tests | `e2e/browser/specs/`                                                                                                                                                                                                                                                               |

## Adding a page

1. **API client:** typed calls in `api/<area>.ts` returning
   `Promise<UIResponse<T>>`, taking an `AbortSignal` for reads.
2. **Route:** in `app/routes.tsx`; wrap it in `RequirePermission` if the whole
   page needs a global permission. An object page is `/<things>/:slug`; a page
   that is not about one object never sits beside `:slug` - it goes under `-`
   (`/<things>/-/new`), which no slug can be. A create form fills the slug from
   the name until it is edited by hand; an edit form shows it disabled.
3. **Frame:** render inside `Page` with crumbs. A list page puts its table in
   `DataTableCard` on `useServerList`; a detail page is tabbed, even with one
   tab.
4. **Loading:** `Page loading`, plus a skeleton built from the page's own
   headings and columns.
5. **Mutations:** `SubmitButton`, `useResponseToast` for the envelope, inline
   field errors from `validation.fields`, `ConfirmDialog` for anything
   destructive.
6. **Test hooks:** `qa` on what a test has to find.
7. **Tests:** pure logic in a `*.test.ts` beside it; the page's behaviour in a
   Playwright spec.
