---
title: 'State'
description: 'What the UI keeps in the URL, in localStorage and in components, and why.'
---

Three homes, chosen by one question: **would someone paste this into a chat to
show a colleague what they see?**

| Home             | What goes there                                                          | Examples                                                                                   |
| ---------------- | ------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------ |
| URL query string | what a shared link must reproduce                                        | a list's page, filter, sort and size; the open tab; the explorer's query, time and columns |
| `localStorage`   | a viewer's preference, the same on every link they open                  | theme; page size per table                                                                 |
| Component state  | everything transient, and the state of a list that does not own the page | open dialogs, drafts, the API tokens table in the settings panel                           |

## The URL

- Read through `useSearchParams`; write with `replace` for edits that should
  not each become a Back step (typing a filter) and push for navigation that
  should (changing page).
- **Everything read from the URL is untrusted.** Parse strictly and fall back
  to a default: `listState.ts` for lists, `readState` in
  `explorer/useExplorerState.ts` for the explorer (whole-string integer
  parsing, ranges, known time zones). Never `parseInt` a URL value.
- Leave defaults out of the URL so links stay short, unless leaving one out
  would change what the link shows - a page number past 1 always carries its
  page size, because `?page=2` names different rows at 25 per page than at 100.
- Only one component on a page owns the query string. A second list on the same
  page, or a list in a panel that opens over another page, keeps its state in
  the component (`useServerList`'s `inUrl: false`).

### The explorer

`explorer/useExplorerState.ts` owns the explorer's state, with the URL as the
durable copy. On open, values come from the URL first, then the saved view
being opened (`?view=`), then the source's defaults - so a link shared out of a
saved view still shows what the sender saw. Context columns travel as `ctx_*`
parameters; the ones the server wants as lists are comma-joined in the URL and
split back in `toRequestContextColumns`.

The values selected in the facets panel (`selectedFacets`) travel as one
`facets` parameter, a JSON list of `[column, operator, value]`. They stay out
of the query text and out of saved views: `dataParams` and `graphParams` join
them to the query on the wire (`withSelectedFacets`). `facetsParams` sends them
apart, as `narrow_query`: the values and their order follow the query alone,
and each value gets a second count, `narrowed`, under the selection. Docker and
Kubernetes do not get `narrow_query`, since a count there reads all the logs
again. A change of the selection only marks Execute as dirty; it sends nothing.

On ClickHouse and StarRocks, Execute asks `/data` for `row_facets` when nothing
is selected: the answer carries the facets of the rows on the page, shown at
once. After the rows, one `/facets` request with `facet_windows` and
`facet_anchor` (the time of the oldest row on the page) counts the range;
`windowedFacets.ts` keeps the state of that count, and **Count more** sends one
more request for the rest, merged in the browser. Execute reads the facets
again only when `facetsParams` changed, or the range is relative (`now-5m`),
whose window moves on every run.

More values of one facet - **Load more**, or a search when some values are not
loaded - are read by `useFacetValues`, under the query, the selection and the
counted range of the run on screen. They belong to that run: a new run drops
them.

Edits are held in state and written to the URL only when the query runs: typing
must not add a history entry per keystroke, and the URL should describe the
results on screen, not a half-typed query.

The query that ran is kept apart from the controls, in `executed`: the
parameters as they were sent and the token of the next page. **Load more**
(`loadMore.ts`, `LoadMoreBar.tsx`) sends those to `/data/next`, never the
controls, so an edit without Execute cannot mix two queries in one table. The
new rows go into the same array as the first ones; the graph, the facets and the
diagnostics stay those of the run. A page with other columns than the first one
is an error, not rows. Execute aborts a load under way and drops all of this.
None of it is in the URL: a link opens the first page.

A source with `execute_query_on_open` runs the query as the page opens, with
two exceptions, and in both the explorer fills the controls, marks Execute
dirty and waits:

- **A saved view was just applied** (`viewApplied`). It replaced every control
  on the page, and a run on its behalf would spend a query nobody asked for.
- **The page opens with raw SQL** - `raw_query` in the URL, or in the saved
  view named by `?view=`. A link, or a shared view, may come from someone
  else, and running it on open would execute their SQL with the reader's
  grants without the reader ever seeing it. `rawQueryFromLink` decides this
  once, from what the page opened with and in the same precedence as
  `readState`, not from the editor's current contents. This holds for a
  reload of one's own page and for one's own views too: raw SQL that arrives
  with the page always waits for Execute.

## localStorage

- Always through `readStorage` / `writeStorage` (`app/storage.ts`). Access
  **throws** when storage is blocked (Safari with site data off, sandboxed
  frames), and the reads happen during render, so an unguarded one takes the
  whole app down before first paint.
- Keys are prefixed `telescope-`; `sidebarCollapsed` is the one exception. A
  per-table value appends the table: `telescope-list-page-size:<table>`.
- A stored value is a preference, never a requirement: the page must work when
  it is missing or garbage.
- Opening a link does not overwrite a preference; only the viewer's own choice
  does.
