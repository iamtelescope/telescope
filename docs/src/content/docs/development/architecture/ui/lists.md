---
title: 'Lists'
description: 'Paged tables on useServerList, searchable pickers on useRemoteSearch, and the rules both follow.'
---

The server pages, filters and orders every list - see
[List endpoints](/development/architecture/server/list-endpoints) for the
contract. The UI never loads a whole table to filter it locally. Two hooks
consume the contract:

| Where                                       | Hook              | Shape                                  |
| ------------------------------------------- | ----------------- | -------------------------------------- |
| A table on a page                           | `useServerList`   | pager, page size, sortable headers     |
| A dropdown, a breadcrumb switcher, a drawer | `useRemoteSearch` | type to search, scroll to load 20 more |

An API client for a list returns `Promise<UIResponse<Page<T>>>` and takes
`ListParams` plus its own filters; build the query with `withListParams`
(`api/listing.ts`).

## Tables: `useServerList`

`app/useServerList.ts`; the pure parsing and arithmetic is in
`app/listState.ts`, with its tests.

```ts
const list = useServerList({ table: 'sources', fetch: listSources, defaultSort: 'name', sortKeys: SORT_KEYS })

<DataTableCard
    qa="sources-table"
    loading={list.loading}
    refreshing={list.refreshing}
    columns={columns}
    isEmpty={list.items.length === 0}
    search={list.search}
    onSearch={list.setSearch}
    pagination={{
        page: list.page,
        pageSize: list.pageSize,
        pageSizeOptions: list.pageSizeOptions,
        total: list.total,
        onPageChange: list.setPage,
        onPageSizeChange: list.setPageSize,
    }}
    ...
>
    <DataTable
        data={list.items}
        columns={columns}
        getRowId={(source) => source.slug}
        sortState={list.sortState}
        onSortStateChange={list.setSortState}
        disableDataSorting
    />
</DataTableCard>
```

Every table is `components/table/DataTable.tsx`: `@gravity-ui/table` at size
`s`, behind a column shape (`id`, `name`, `width`, `template`, `meta.sort`)
that keeps TanStack types out of the pages. `disableDataSorting` says that the
rows arrive in order; without it the table sorts what it holds. `selectedIds`
adds the column of checkboxes. A column without a `width` takes what the
others leave. `DataTableCard` draws the loading and empty states from the same
`columns`, so its skeleton has the metrics of `DataTable` - change the two
together. A table wider than its place scrolls sideways in a frame of its own;
the page around it never does. For a table that also scrolls down in place, give
that frame a `max-height` through `scrollClassName` and set `stickyHeader`. Do not import a table from `@gravity-ui/uikit/legacy`.

- **`table`** names the table. Its remembered page size is stored under it, so
  it must be unique and stable - renaming it forgets what people picked.
- **`fetch`** must be stable (`useCallback`); a new function is a new query.
- **`sortKeys`** are the table's sortable column ids and must equal what the
  endpoint accepts. A URL naming any other key falls back to the default rather
  than asking the server for something it refuses.
- **`inUrl: false`** when the list does not own the page: the API tokens table
  in the settings panel, which opens over another page, and the two
  role-binding tables that share an access tab.

Behaviour:

- Page, filter, sort and size live in the URL
  (`?page=&q=&sort=&order=&size=`). Paging pushes a history entry; typing a
  filter and changing the size replace it.
- The size is written when it differs from the viewer's remembered one, and
  always past page 1: `?page=2` names different rows at 25 per page than at 100.
- Invalid page, sort, order and size values fall back to defaults. The filter
  text is passed through; the server checks its length.
- The filter is debounced and resets to page 1. A superseded request is
  aborted.
- `loading` is true only until the first page lands (skeleton); later requests
  set `refreshing` and keep the old rows up (`TopProgress`).
- A page past the end (rows deleted elsewhere) moves to the last page.
- A failed request clears the rows instead of leaving the previous page's rows
  under the new page number; the error is toasted.
- Page sizes are 5 / 25 / 50 / 100 / 200, default 25. The last size picked is
  remembered per table in `localStorage`
  (`telescope-list-page-size:<table>`). A size in the URL wins and does not
  overwrite the remembered one. Changing the size keeps the first visible row on
  screen.

`DataTableCard` given `pagination` draws `TablePagination` inside the card
frame, always - one page, no rows, or loading - so the count and the size
selector never move.

Existing table names: `sources`, `logs`, `connections`, `users`, `groups`,
`group-members`, `role-bindings-user`, `role-bindings-service-account`,
`role-bindings-group`, `api-tokens`, `service-accounts`,
`service-account-tokens`, `service-account-grants`, `guardrails`, `guardrail-usage`,
`guardrail-usage-entity`, `guardrail-overrides`, `subject-guardrail-overrides`,
`roles`, `collected-pods`.

## The audit log: paged within a fixed window

The audit log (`audit/AuditLog.tsx`) is not on `useServerList` - its controls
work like the explorer's, below - but its pager is the usual `TablePagination`:
the endpoint answers a page by `offset` with the `total`. Offsets are stable
because the time window is resolved to instants once per Execute and every page
reads inside it, so records written since cannot shift the pages. (The public
`ListAuditEvents` pages by cursor instead, for exporting.)

Its controls copy the explorer's: **Execute**, **Rows** (the page size), the
explorer's `DatetimePicker` with day-sized presets, and a FlyQL filter below.
As in the explorer, the controls are edited locally and nothing runs until
**Execute** (or Enter in the filter), which applies them and writes them to
the URL; until then Execute shows the controls have drifted from the rows on
screen. The order is the exception: a click on a header applies at once, like a
page, and is in the URL as `sort` and `order`. Every field of a record is its own column;
**Columns** (Gravity's `TableColumnSetup`) shows and hides them. The page size
and the columns are preferences in `localStorage`
(`telescope-audit-page-size`, `telescope-audit-columns`); the filter and the
window are in the URL (`filter`, `from`, `to`, `tz`, prefixed `h` on a History
tab), except in the settings panel's Security log, which keeps them in the
component (`inUrl: false`). The window is resolved to instants in the browser
(`resolveBound`), since the endpoint takes absolute times.

## Pickers: `useRemoteSearch`

`app/useRemoteSearch.ts`. Where a pager would be out of place, it fetches 20
rows matching what is typed and the next 20 when the list is scrolled to its
end.

```ts
const search = useRemoteSearch(
    async (q, offset, signal) => {
        const r = await listConnections({ q, offset, access: 'use', kind, limit: REMOTE_SEARCH_LIMIT }, signal)
        return r.result && r.data ? r.data : null
    },
    [kind],
    (c) => c.slug,
)

<Select
    {...search.selectProps}
    options={search.withMore(options)}
    renderOption={renderWithLoadMore(search, renderConnection)}
/>
```

- `selectProps` wires the Select's filter to the server and turns off the
  Select's own matching - the server already filtered, possibly on a field the
  option does not show.
- `withMore` appends a disabled placeholder while more rows exist;
  `renderWithLoadMore` (`components/common/LoadMoreRow.tsx`) draws it as a
  spinner whose coming into view loads the next page.
- `find(key)` returns any row seen in this picker's life, so a picked value
  keeps its label after a new search leaves it out.
- The loader returns `Page<T> | null` (null on failure); the second argument is
  its dependencies - a change starts the search over.
- `enabled: false` holds the first request - `CrumbSwitcher` loads on first
  hover, not on mount.
- An appended page that belongs to an older filter is dropped.
- The next page's offset counts rows the server returned, not rows kept: a row
  that shifted between requests arrives twice and is dropped, and an offset from
  `items.length` would then fetch the same rows again.
- Key rows by a unique id (`keyOf`), never by something two records can share;
  a saved view's slug is unique only within its source.
- A failed further page stops `loadMore` (`hasMore` turns false) until
  `retryMore()`. An end-of-list marker still on screen would otherwise refire
  at a failing server forever. The drawer shows a Retry button; a Select drops
  its load-more row, and typing starts over.

**Do not use Gravity Select's `onLoadMore`.** Its loading row reads its element
from a ref during render, which is null on the first render and never rendered
again, so it never observes and never fires. `LoadMoreRow` uses a callback ref.

A drawer list (the saved-views drawer) uses the same hook with a sentinel
element at the bottom of the list instead of a Select row.

The log table of the explorer does not use `LoadMoreRow`. Each load there is a
query that counts in the guardrails, so the reader asks for it with a button
(`explorer/LoadMoreBar.tsx`).

Used by: the source and connection breadcrumb switchers, the source wizard's
connection picker (`access=use`, and on edit the source's `kind`), the
access-control subject pickers, the "add user to group" and "add to group"
pickers, and the saved-views drawer.

## Adding a list

1. Server side: the steps in
   [List endpoints](/development/architecture/server/list-endpoints#adding-paging-to-an-entity).
2. A `list<Entity>(params, signal)` in `api/<area>.ts` returning
   `UIResponse<Page<T>>`.
3. A table on `useServerList` with a new `table` name and `sortKeys` equal to
   its sortable column ids, inside `DataTableCard` with `pagination`; or a
   picker on `useRemoteSearch` with `withMore` and `renderWithLoadMore`.
4. A case in `e2e/browser/specs/pagination.spec.ts`.
