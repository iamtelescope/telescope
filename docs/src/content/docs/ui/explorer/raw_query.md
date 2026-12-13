---
title: Raw Query Input
description: Learn how to use custom SQL WHERE expressions for advanced data filtering with proper permissions.
---

A user with the `raw_query` permission on a ClickHouse or StarRocks source can
add a **custom SQL `WHERE` expression** to the filter. Docker and Kubernetes
sources have no raw queries.

- To show the editor, open **Settings** in the explorer and turn **Enable raw
  query editor** on. The editor has the label **RAW query (SQL WHERE
  statement)**.
- The input is SQL in the **source's own dialect** - ClickHouse or StarRocks.
- **Do not include** the `WHERE` keyword - only write the condition that follows it.
- The raw query input is added to the query in parentheses, after the time
  window and the FlyQL filter:

  ```sql
  WHERE {time_window} AND ({flyql_filter}) AND ({raw_query_input_clause})
  ```

  so `a OR b` narrows the search as written. Telescope does not parse the raw
  query: it is meant for people trusted with the data source. See
  [Raw queries](/concepts/source#raw-queries).

## Example

To filter logs where the `message` column contains the word **"error"** anywhere in the text, use a pattern:

```sql
message ILIKE '%error%'
```

For a **regular expression** in ClickHouse, use:

```sql
match(message, '.*error.*')
```

This ensures only messages containing "error" will be included in the results, while still applying any other active filters.
