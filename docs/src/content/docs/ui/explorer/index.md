---
title: Logs Explorer
description: Comprehensive guide to using the logs explorer interface with controls and results sections.
---

The explorer page has two sections: [Controls](#controls) and [Results](#results).

The name of the source in the header is a list of the other sources you can
query. Point at the name, and the menu beside it opens the pages of this source:
**View**, **Edit**, **Access control** and **Status**. It shows only the pages
that you may open.

## Controls

<img src="/_assets/explorer/controls_light.png" alt="Controls" class="shot-light" />
<img src="/_assets/explorer/controls_dark.png" alt="Controls" class="shot-dark" />

### Buttons

- **Execute**: Runs the query. While the query runs, the same button is
  **Cancel** and stops it.
- **Share URL**: Copies the current selection and filters to the clipboard as a shareable URL.
- **Download**: Downloads the rows on the page as a JSON file.
- **Views**: Opens the list of [saved views](/ui/explorer/saved_views).
- **Hide** / **Show**: Folds the query editors away and brings them back.

### Limit Selector

The **Rows** button sets how many rows the server returns and the page shows.

### Time Range Selector

<img src="/_assets/explorer/timerange_light.png" alt="Time range" class="shot-light" />
<img src="/_assets/explorer/timerange_dark.png" alt="Time range" class="shot-dark" />

Defines the time range for data retrieval, allowing either exact dates or a relative time period.

The start of the range is included and the end is not: a row stamped exactly
at the end belongs to the next range, so two ranges that meet never return the
same row twice. Times are compared to the nanosecond. The rule is the same for
every kind of source, with one limit: StarRocks stores time to the microsecond,
so for it the range ends on a whole microsecond.

A relative range (`now-15m` to `now`) is worked out once per request, from the
server's clock, so both ends use the same "now".

### Settings

The **Settings** button opens a panel with two sections. A change takes effect
when you execute the query again.

- **Query** – **Enable raw query editor** shows or hides the
  [raw query input](/ui/explorer/raw_query). The switch is off and disabled
  when you do not have the `raw_query` permission on the source, and for
  Docker and Kubernetes sources, which have no raw queries.
- **Graph** – **Visible** shows or hides the graph. **Group by** chooses the
  column that splits the graph. The list has the columns of the source with
  **Allow in GROUP BY** on, and the severity column.

### Scope

<img src="/_assets/explorer/scope_light.png" alt="Choosing the scope" class="shot-light" />
<img src="/_assets/explorer/scope_dark.png" alt="Choosing the scope" class="shot-dark" />

The **Scope** button is there when the source has
[scope fields](/concepts/source#scope-fields). It opens a list of values for each
field, and you choose one or more. The choice takes effect when you press
**Execute**.

- While a required field has no value, a warning beside the button names it, and
  **Execute** is disabled.
- The list shows the first 100 values. Search finds the rest.
- If the source allows other values for the field, you can add your own: type
  it in the search and press **Add**. When the search finds nothing, **Enter**
  adds it too. The value goes into the list, selected.
- **Filter by** shows only the values that belong to what you chose in another
  field. Switch it off to see all values.
- A shared URL and a saved view keep the chosen values.
- From the keyboard: **Tab** goes from one search to the next, the **Up** and
  **Down** arrows go through the values, and **Space** selects a value or clears
  it. **Enter** on a value or in an empty search closes the list and runs the
  query. **Enter** after you type in a search selects the value that matches,
  or adds what you typed when nothing matches and the field allows it.

For Kubernetes sources the scope is the clusters, namespaces, workloads and
containers to read.

### Columns Input

A detailed description of the `columns input` is located on a separate [page](/ui/explorer/columns).

### Query input

A detailed description of the `query input` is located on a separate [page](/ui/explorer/query).

### Raw Query input

A detailed description of the `raw query input` is located on a separate [page](/ui/explorer/raw_query).

### Saved views

<img src="/_assets/explorer/saved_views_controls_light.png" alt="Saved views controls" class="shot-light" />
<img src="/_assets/explorer/saved_views_controls_dark.png" alt="Saved views controls" class="shot-dark" />

A detailed description of the `saved views` is located on a separate [page](/ui/explorer/saved_views).

## Results

<img src="/_assets/explorer/results_light.png" alt="Results" class="shot-light" />
<img src="/_assets/explorer/results_dark.png" alt="Results" class="shot-dark" />

### Graph Representation

The graph shows the number of rows over time. In [Settings](#settings), **Group by** splits it by a column: any column of the source that is marked as one to group by, and the severity column. The server refuses any other column: a column with a value for each row would make a group for each row. Without a group column the graph is one series. The graph shows the 1000 values with the most rows; the rows of all other values are in one series, **Others**. A graph grouped by the severity column takes the severity colors, the same as the rows of the table.

:::tip[Severity for Docker/Kubernetes sources]
For Docker and Kubernetes sources, severity can be extracted from log message bodies using **severity rules**. This enables the same rich visualization as ClickHouse sources with dedicated severity columns. See [Severity Rules](/concepts/severity-rules) for details.
:::

If the number of rows displayed on the screen does not match the range of the graph, the visible area of the retrieved and displayed rows is highlighted on the graph. This allows users to easily correlate the data in the table with its graphical representation, ensuring that they do not lose track of which rows have been loaded and displayed.

This visualization mechanism improves data navigation, especially when dealing with large log volumes where the full range of values may exceed the current viewable window. Example below.

<img src="/_assets/explorer/visualization_light.png" alt="Graph" class="shot-light" />
<img src="/_assets/explorer/visualization_dark.png" alt="Graph" class="shot-dark" />

#### A long time range

On a ClickHouse or StarRocks source, the graph of a long time range is split
into several queries. The graph fills in from the newest logs to the oldest, and
the progress blocks show the state of each query. The source sets the range that
one query may read, and how many queries run at the same time: see
[ClickHouse](/ui/source/clickhouse#step-1-connection) and
[StarRocks](/ui/source/starrocks#step-1-connection).

If a query fails, for example at the timeout, no more queries start. The part
that is already counted stays on the page. To go on from there, press **Retry**
in [Diagnostics](#diagnostics).

With **Group by**, each query finds its own 100 largest groups. If the column
has more values than that, the counts of the smaller groups are approximate.

### Facets

The facets panel, at the left of the table, shows the most frequent values of
each column of the source with **Allow in Facets** on, and the number of rows
with each value. The counts are for the query filter, not only for the rows on
the page. On a source that does not run the query when the explorer opens, the
panel appears after the first **Execute**.

<img src="/_assets/explorer/facets_light.png" alt="The facets panel with one severity selected: each value shows its rows under the selection and all its rows" class="shot-light" />
<img src="/_assets/explorer/facets_dark.png" alt="The facets panel with one severity selected: each value shows its rows under the selection and all its rows" class="shot-dark" />

In ClickHouse and StarRocks the panel fills in two steps:

1. With the rows, the panel shows the facets of those rows alone, and says so:
   **Of the 50 rows on the page**. They need no query. A column whose values
   the rows do not give as plain text, such as a date, waits for the second
   step. So does the panel when you have selected values in it.
2. Then one request counts the time range, and its numbers replace the first
   ones. The server counts in parts, from the newest one back. The first part
   is the time of the rows on the page, and each next part is three times
   longer.

Until the second step ends, the numbers are dimmed. Then the values go into
the order of the range, most frequent first, and the values that the rows on
the page did not have fade in.

The count has 10 seconds. The first part always ends; a later part that is not
done by then is stopped, and its rows are not counted. If the range is not
finished, the panel shows how far the count went, such as **Counted: the newest
6 h of 7 d**. **Count more** continues from there, with 10 more seconds.

- When the rows on the page are all the rows of the range, one part counts the
  range.
- A column with more than 100 values keeps the 100 most frequent of each part,
  so it can show more than 100 values. A value that is not among them in one
  part has its rows of that part in **+N other**, so its number can be lower
  than its rows in the range.

**Load more** and the search in the values read the counted part of the range,
not more. They are not there in the first step.

For the [guardrails](/concepts/guardrails) of the source the count is one
query, and **Count more** is one more. The diagnostics button of the panel
shows the parts, and their SQL when you have the permission to see it.

Values you select in the panel narrow the rows and the graph when you click
**Execute**. A selection alone sends no query. In ClickHouse and StarRocks the
count of that run is under the selection too: each value then shows two
numbers, such as `15 / 30` - its rows under the selection and all its rows. A
value with none left is dimmed. The values and their order stay as they are, so
you can select one more. In Docker and Kubernetes a selection does not change
the counts.

- Click a value to select it, then click **Execute**: the rows then have that
  value. When you select more than one value of a column, the rows have one of
  them. You can select a number of values before you click **Execute**.
- Point at a value and click **Exclude** to leave out the rows with it, or
  **Only** to select this value and no other value of the column.
  **Exclude** is the same as `!=` in the query: in ClickHouse and StarRocks it
  also leaves out the rows where the column is `NULL`. To keep them, write
  `(level != "error" or level = null)` in the query.
- Click a selected value again to release it. A column with selected values
  shows their number in its header, with a cross that releases them all.
- A column shows its values most frequent first. Ten are on screen at a time;
  scroll inside the column for the rest. The panel scrolls on its own, apart
  from the rows.
- In ClickHouse and StarRocks a column starts with 100 values. **+N other**
  counts the rows of the values that are not loaded. **Load more** loads up to
  1000 values, then up to 10 000. Each time is a query. In Docker and
  Kubernetes a column has every value from the start.
- A `Map` column (ClickHouse, StarRocks) has a facet for each of its keys, such
  as `http.method` in `LogAttributes`: the 200 keys that are in the most rows,
  shown by name. Its header shows how many keys there are, and the header of
  each other facet shows how many values it has: `100+` when not all are
  loaded. Ten are shown, **Show all** opens the rest. With more than ten
  keys the column has a search field for them. A key is closed until you click
  it. Its counts are of the rows that have the key.
- The severity column of the source is first; the other columns are in the order
  of their names.
- A column with more than 10 values has a search field for its values, in upper
  or lower case. When some values are not loaded, the search is a query, and it
  finds those values too. The
  field at the top of the panel finds a column, or a key of a `Map` column, by its
  name.
- The button with arrows in the top row of the panel closes all the facets at
  once. A `Map` column with more than one open key has such a button in its
  header: it closes the keys of that column.
- The gear button in the top row of the panel sets how the search of a column
  finds values. **Contains** finds the values that have the text in them.
  **Like** takes the text as a pattern for the whole value, as the FlyQL
  operator `ilike` does: `%` is any text and `_` is one character, so `45%58`
  finds `45858`, and `45858` finds only that value. `%` and `_` match a line
  break too. Put `\` before `%` or `_` to search for the character; any other
  `\` is itself. Upper and lower case are the same in the two modes. Telescope
  keeps the mode in the browser, for each source.
- The values of the severity column have the severity colors. On Docker and
  Kubernetes the severity comes from the severity rules of the source; when no
  line has one, the column says so and links to the source.
- The button in the top left corner closes and opens the panel. Drag the edge
  of the panel to change its width. Telescope keeps both in the browser, for
  each source.

Each selected value shows under the query editor as the FlyQL condition it
adds, such as `level = "error"` or `level != "debug"`. A long condition is cut
short; point at it to read it all. Click its cross to release it. The merge button after them, **Move to query**, adds the
selected values to the query filter and releases them. The bin button,
**Clear all facets**, releases them all. The selected values
are in the page address, so a link shows them, but a saved view does not keep
them: move them to the query first.

The button is disabled when no column of the source has **Allow in Facets** on.
For ClickHouse and StarRocks the count of the range is a request of its own,
sent after the rows; Docker and Kubernetes count the facets while they read
the rows. The gRPC
API (`QueryFacets`) and the MCP tool `list_facets` count the whole time range
that you give them, in one query.

### Result Table

The resulting table **always contains a time column**, which is defined in the source. Row colors are determined based on the severity column from the source. This ensures that rows with the same severity have the same color. Also, row colors match graph colors.

When a query fails, the explorer shows only the reason. The graph, the table
and the facets of the run before it are not shown, so they cannot be taken for
the result of the failed query. A failed graph alone is a warning: the rows
and the facets stay.

:::caution
If the data reaches the limit, a message will be displayed indicating that only a subset of the matching entries is shown. For example:

**"Displaying limited results: Only 500 out of 4248 matching entries are shown. Refine your filter or load more rows under the table."**

More rows match than the page shows. To see them, narrow the filter, raise the
limit or [load more rows](#load-more). The total comes from the graph, so the
message does not appear when the graph is hidden.
:::

#### Load more

**Load 50 more** under the table reads the next, older rows of the same query
and puts them under the ones on screen. The number is the limit of the query.
The arrow beside it opens the other sizes; the size you choose stays until the
next **Execute**.

- The query is the one that ran: its time range, filter, raw SQL and columns are
  fixed when you click **Execute**. Edits that you did not execute change
  nothing here. A relative range such as the last 15 minutes does not move.
- The graph and the facets are not read again. While there are more rows to
  load, a band on the time axis of the graph shows the part of the range that
  the table covers. It grows with each load.
- The number of rows on screen is above the button, out of the number that the
  graph counted: **4,455 of 12,500 rows shown**.
- One load has the same limits as **Execute**: 10 000 rows, 32 MB and the timeout
  of the query. If a limit of size or time ends a load early, a note under the
  button says how many rows came and why. The next load goes on from there.
- Rows with the same time always come together, so you can get more rows than
  you asked for. If more than 10 000 rows share one time, the rest of them is
  skipped and a warning says so.
- **These are all the rows of the time range** takes the place of the button at
  the end. Sometimes the last load adds no rows and only shows this text. When a
  warning says that some rows are missing, the text is **No more rows to load**.
- If a load fails, the rows stay on screen and the reason is under the button.
  Click it to try again.
- There is no limit for all the loads together. From 10 000 rows on screen, a
  note says that more rows can slow the browser down.
- **Execute** starts over from the first rows, and so does a reload of the page:
  the page address and the saved views do not keep the loaded rows.

Each load is a query of its own and counts in the
[guardrails](/concepts/guardrails). In ClickHouse and StarRocks it reads only
older rows. Docker and Kubernetes read all that is left of the time range
each time, so there a load costs as much as a usual query: a narrow time range
is cheaper than many loads.

### Diagnostics

<img src="/_assets/explorer/diagnostics_light.png" alt="The queries of a graph in the Diagnostics panel" class="shot-light" />
<img src="/_assets/explorer/diagnostics_dark.png" alt="The queries of a graph in the Diagnostics panel" class="shot-dark" />

The pulse buttons beside the graph and above the rows open the **Diagnostics**
panel. It describes your last search only, and Telescope does not store it.

When the search ends, each button shows the number of queries and how long you
waited, for example **4 queries, 1.2 s**. If a query failed, it shows the number
of failed queries instead of the time.

- **Logs** – The queries that read the rows: their state, duration, number of
  rows and time window. When the search reaches the limit of rows, one more query
  reads all the rows with the time of the last one. **Load more** is not here.
- **Graph** – The same for each query of the graph. **Retry** runs a failed query
  again. If it succeeds, the queries that did not start run too.
- **Limits** – The [guardrails](/concepts/guardrails#where-you-stand) of the
  source, and how much of each is used.

**Logs** and **Graph** are there for ClickHouse and StarRocks sources only. The
other kinds have only **Limits**, and a button without text.

With the `view_request_diagnostics` permission on the source, you also see the
SQL of each query. A ClickHouse query has its `query_id` too, to find it in
`system.query_log`. The **Owner** role of a source has this permission. See
[Roles](/concepts/roles).

### Detailed View

<img src="/_assets/explorer/detailed_light.png" alt="Detailed" class="shot-light" />
<img src="/_assets/explorer/detailed_dark.png" alt="Detailed" class="shot-dark" />

Clicking on a row opens a detailed view in a panel at the side of the page. Its **Flattened** tab displays all keys and values for the selected log entry: **JSON paths are automatically flattened** for easier readability (as seen in the screenshot). The **JSON** tab shows the entry as raw JSON.
