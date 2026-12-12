# ui

The React + Gravity UI frontend, and the only one. This is the bundle that
ships: `make build-release-server` (→ `server/Makefile` `ui`) builds it and copies it
into `server/internal/web/ui/dist`, which the Go binary embeds. The `Dockerfile`
builds it the same way for the image.

In development the Go server is a plain API layer and `vite` proxies to it, so
`make run-server` + `make run-ui` needs no bundle at all.

## Read first

`docs/src/content/docs/development/architecture/ui/` is the architecture
reference for this tree - read the page for the area you are changing, and
update it in the same change when you change a rule:

-   `index.md` - shape, principles, where things live, adding a page
-   `pages-and-components.md` - Gravity first, styling, the page frame, detail
    pages, skeletons, forms, permissions
-   `server.md` - the `/ui/v1` envelope, validation, cancellation, CSRF, secrets
-   `state.md` - URL vs `localStorage` vs component state, the explorer's URL
-   `lists.md` - `useServerList`, `useRemoteSearch`, `LoadMoreRow`
-   `testing.md` - Vitest (pure only) and the Playwright specs

## The rules, in one line each

1. **Gravity first.** Check `ui/node_modules/@gravity-ui/uikit/build/esm/components/`
   (and `@gravity-ui/navigation`, `@gravity-ui/icons`) and read the real
   `.d.ts` before writing a component. Custom markup says why.
2. **Tokens.** CSS Modules against `--g-*`; no utility classes, no new
   `[class*="g-…"]` overrides. Charts only through `components/chart/` (`Chart`; `TimeSeriesChart` for a dense time series).
3. **Detail pages are tabbed**, even with one tab; panels that fetch stay
   mounted once opened. **Skeletons are the real layout** - real tabs (the one
   in `?tab=`), headings and column headers.
4. **Nothing throws on the wire.** Branch on `result`, `validation.result`,
   `aborted`, `transportError`; validation errors go on the field, not in a toast.
   Fetch in `useAbortableEffect`, not a bare `useEffect`.
5. **Shareable state in the URL**, preferences through `app/storage.ts`.
6. **Lists are server-paged.** Tables on `useServerList` (unique `table` name),
   pickers on `useRemoteSearch`; never Select's `onLoadMore`.
7. **Tests are pure or in a browser.** No jsdom; DOM behaviour goes to
   `e2e/browser/specs/`.

## Commands

```bash
make run-ui        # vite dev server on 5174, proxies to the Go server
make typecheck-ui  # tsc --noEmit
make test-ui       # vitest, unit tests only
make build-ui      # production bundle
```
