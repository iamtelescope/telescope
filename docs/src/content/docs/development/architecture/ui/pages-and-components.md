---
title: 'Pages and components'
description: 'The page frame, detail pages, loading states, the shared components and when to write your own.'
---

## Gravity first

**Check what `@gravity-ui/uikit` ships before writing a component.** The
library is larger than it looks; building from memory produces duplicate work
and controls that look wrong next to the real ones.

```bash
ls ui/node_modules/@gravity-ui/uikit/build/esm/components/
ls ui/node_modules/@gravity-ui/uikit/build/esm/components/{lab,layout,controls}
cat ui/node_modules/@gravity-ui/uikit/build/esm/components/<Name>/types.d.ts
```

Read the real prop types rather than guessing them. Also check
`@gravity-ui/navigation` (shell, `ActionBar`, settings panel) and
`@gravity-ui/icons`.

Easy ones to miss: `Stepper`, `PlaceholderContainer` (empty, denied and error
states), `PasswordInput`, `ClipboardButton`, `User` / `UserLabel`,
`DefinitionList`, `HelpMark`, `Disclosure`, `Skeleton`, `SegmentedRadioGroup`,
`TableColumnSetup`, `TreeSelect`, `ActionsPanel`, `Hotkey`, `Toc`,
`Pagination`, `FilePreview`, `lab/FileDropZone`, `lab/ColorPicker`.

Custom markup is allowed when nothing covers the case, and the component says
why in its doc comment. The existing exceptions and their reasons:

| Component       | Why it exists                                                                                                                   |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `FormField`     | uikit puts the label inside the control; Telescope forms put it above                                                           |
| `KindIcon`      | datasource logos are PNGs                                                                                                       |
| `ConfirmDialog` | `Dialog.Footer preset="danger"` draws nothing red                                                                               |
| `SubmitButton`  | Button's `loading` only disables; it draws no spinner                                                                           |
| `TableSkeleton` | Gravity's `Table` needs row data and runs the column templates on it                                                            |
| `LoadMoreRow`   | Select's `onLoadMore` never fires (its loading row reads a ref during render) - see [Lists](/development/architecture/ui/lists) |

When a Gravity component is wrong, a narrow wrapper that fixes it beats a
reimplementation.

## Styling

- Gravity layout primitives (`Flex`, `Box`, `Text`) plus a CSS Module per
  component, written against `--g-*` tokens. Brand overrides live in
  `src/index.css` under `.g-root`.
- No `[class*="g-…"]` selectors against library internals. `AppShell.module.css`
  has some out of necessity and they are the most fragile CSS in the app; do not
  add more.

- A side panel is a Gravity `Drawer` without a veil, and takes its edge and
  width from `components/common/drawer.module.css`: `root` on `className`,
  `sheet` (and `wide`) on `contentClassName`. Without the edge the panel and the
  page run together in the dark theme.

## Shared parts

Use these instead of a new copy of the same markup:

| Component                                        | For                                                                                                                                                             |
| ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Timestamp`                                      | every moment outside the explorer: one format, the reader's zone, a tooltip with the distance, UTC and the zone. `relative` adds the distance beside it         |
| `ObjectLink`                                     | the icon of a kind and the name of an object, as a link to its page                                                                                             |
| `PermissionLabels`                               | a list of permissions, folded when it is long                                                                                                                   |
| `ProviderLabel`                                  | where an account signs in                                                                                                                                       |
| `managedColumn`                                  | the **Managed by** column of a list, there also when no row has a label                                                                                         |
| `ManagedAlert`, with `unmanage` for who may edit | the banner of an object with a label, and the button that removes the label                                                                                     |
| `RepeatableBlock`, `RepeatableCard`              | a part of a form with several of the same thing: a heading with the add button at its end, a card for each, the remove button in the top right corner of a card |

## Charts

Never import a charting library directly. `components/chart/` holds the two
components that do:

| Component         | Engine                               | Use it for                                               |
| ----------------- | ------------------------------------ | -------------------------------------------------------- |
| `Chart`           | `@gravity-ui/charts` (SVG)           | every chart, unless the line below applies               |
| `TimeSeriesChart` | `@gravity-ui/yagr` (uPlot, a canvas) | a dense time series: the explorer histogram and its like |

`Chart` is the default: it is what Gravity UI gives for charts, and it takes
its theme, fonts and colours from UIKit by itself. It draws one SVG node per
bar or point, which is the reason for the second component: the histogram can
hold a thousand groups over hundreds of intervals, and a canvas does not pay
per mark. `@gravity-ui/chartkit` is a legacy wrapper and is not a dependency; do not add it.

yagr knows nothing about UIKit, so `TimeSeriesChart` is what keeps the two in
step: it passes the UIKit theme, and `Chart.module.css` points yagr's
`--yagr-*` variables at the tokens that `@gravity-ui/charts` uses for the same
parts (grid, axis text, legend states). The legend gets the marks and spacing
of the `charts` legend, and `timeSeriesTooltip.ts` draws the tooltip in the
markup of the `charts` tooltip: header, striped rows with the value at the
end, the active series marked, the total under a divider. A page that holds
both engines, such as a dashboard, must show one legend and one tooltip, so
change the look of one only together with the other. It also shifts the axis
to a `timeZone` (uPlot reads the zone of the browser) and loads yagr lazily.

The legend goes under the chart, in both. Both fill their parent, so the caller sets the height. Timestamps are in
milliseconds. A number format of `Chart` needs `lang: 'en'` of its own.

## The page frame

Every route renders inside `Page` (`components/layout/Page.tsx`):

- **Crumbs** in a full-width `ActionBar`. The last crumb is the current page
  and, unless `title` overrides it, the browser tab title. A crumb can carry a
  control (`node`) - `CrumbSwitcher` turns the last crumb into a picker of its
  siblings.
- **Actions** on the right of the bar, through the `actions` prop or, for a
  component deep in the tree that owns the state its controls need,
  `<PageActions>` (a portal into the bar).
- **One loading signal:** the spinner after the crumbs. `loading` covers the
  page's own fetch; a region that fetches later reports through
  `usePageLoading(busy)`. `loadingAs="crumb"` puts the spinner where a detail
  page's name will appear.
- **Tabs** through the `tabs` prop, flush under the bar.

The one exception is the OAuth consent screen (`pages/oauth/ConsentPage.tsx`,
`/oauth/consent`). It is outside `AppShell` and `Page`: a person who decides
whether to let a program in sees only that question. It has its own frame, and
its skeleton still shows the real headings and buttons. Its route is
case-sensitive, and inside a frame (`isFramed`) it loads nothing and shows no
form: the server forbids framing of the address, but an embedded application
can route to it with no new document. Do not add a second
such page without the same kind of reason.

Content is a stack of islands: `Section` (a titled card; `flush` lets a table
run to its edges) on detail pages, `DataTableCard` on list pages. Controls that
act on the data - a filter, a picker - sit outside the island or in a section's
`controls` row, never inside the data area.

## Detail pages

A page about one thing - a source, a connection, a user, a group - is
**tabbed, even with a single tab.** `ConnectionDetail.tsx` and
`SourceDetail.tsx` show the multi-tab shape; `RbacUserDetail.tsx` and
`RbacGroupDetail.tsx` the single-tab one.

- The active tab is `?tab=…`; the default tab is left out of the URL.
- A tab whose panel fetches its own data is **mounted on first visit and then
  hidden, not unmounted** (`display: none`), so switching tabs never refetches
  and never loses a filter or a page number.

## Loading and empty states

**A loading page is the page with values missing**, never generic grey bars:

- the same tabs, with the tab named in the URL active - not the default one;
- the same columns and sections with their real headings
  (`SectionSkeleton`), and tables with their real column headers
  (`TableSkeleton`, given the page's own column config);
- action buttons rendered and disabled.

An empty list keeps its header too (`TableEmptyState`). A refetch over existing
rows - next page, new sort - keeps the rows on screen and shows `TopProgress` on
the card edge rather than flashing back to a skeleton.

Every "nothing to show" goes through `EmptyState`
(`components/common/EmptyState.tsx`). Its icon names the reason, not the
entity - the page and its column headers already say what the list is of:

| Reason      | Icon                  | When                                         |
| ----------- | --------------------- | -------------------------------------------- |
| `empty`     | `Tray`                | nothing yet, or nothing the reader can see   |
| `no-match`  | `Magnifier`           | the search or another filter narrowed it out |
| `failed`    | `TriangleExclamation` | the request failed                           |
| `not-found` | `CircleQuestion`      | a detail page whose object does not exist    |

`DataTableCard` works the reason out itself from `failed`, its search input and
`filtered` (for filters other than the search); `emptyReason` does the same for
lists drawn by hand. The text stays the page's own.

## Forms and mutations

- Every field goes through `FormField` (label above, error under it, `qa`).
- Submit with `SubmitButton`. Report the envelope with `useResponseToast` -
  `messages` as success toasts, `errors` as danger toasts.
- A validation failure is shown **on the field**, from `validation.fields`,
  and as a toast only when the form has no such field. See [Talking to the server](/development/architecture/ui/server).
- Anything destructive goes through `ConfirmDialog`. A question before something
  that only costs time or load, such as a test of every cluster, uses it with
  `danger={false}`.
- Do not add fields nobody asked for; an optional field is still surface to
  maintain.

## Permissions in the UI

The server enforces every permission; the UI only avoids offering what will
fail.

- **Global** permissions come from whoami (`useCurrentUser().permissions`).
  A whole page behind one is wrapped in `RequirePermission` in `routes.tsx`,
  which renders `AccessDenied` instead of a page that loads and then fails.
- **Per-object** permissions come on the object itself (`source.permissions`,
  `connection.permissions`, and per row in lists). Hide or disable controls from
  those, not from role names.
- Related objects arrive only when the caller may read them - a source's
  `connection` is null otherwise. Render the absence, do not fetch around it.
