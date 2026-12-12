---
title: Saved Views
description: Learn how to create, manage, and use saved views to preserve and reuse custom Explorer configurations.
---

Saved Views in Telescope make it easy to preserve and reuse custom configurations of the Explorer.
Instead of manually setting filters or columns every time, you can save them as named presets and switch between them
like bookmarks.
Unlike browser bookmarks, Saved Views can be searched and shared, and they belong to the source.

<img src="/_assets/explorer/saved_views_light.png" alt="The saved views panel of a source" class="shot-light" />
<img src="/_assets/explorer/saved_views_dark.png" alt="The saved views panel of a source" class="shot-dark" />

## Purpose

Saved Views simplify repetitive workflows by allowing users to:

- Quickly switch between different perspectives of log data
- Share useful views with other users of the source
- Avoid storing raw URLs in external tools or bookmarks

## Always Bound to a Source

Every Saved View is always associated with a specific **Source**. There are no standalone views.
When no view is selected, the explorer shows **Default view**: the default
configuration of the source.

## View Scopes

A Saved View has one of two scopes:

### Personal Views

- Created by a user for a specific source
- Visible only to the creator by default
- Can be marked **Shared**, which lets any user who can read the source use
  (but not edit) it
- If a user loses access to the source, all related views become inaccessible
- Only the creator can edit or delete their personal views
- The creator can change the scope to **Source** with the
  `manage_saved_views` permission on the source

### Source Views

- Exist at the source level and are available to any user who can read the
  source
- Created, edited and deleted by users with the `manage_saved_views`
  permission on the source. The built-in **Owner** and **Editor** roles of a
  source have it

A view that holds a raw SQL condition can be saved only by a user with the
`raw_query` permission on the source. See
[Roles and permissions](/concepts/roles).

## View List Ordering & Search

The **Views** button opens the list of the views of the source, in three
groups:

1. **Your views** – personal views of the current user
2. **Source views**
3. **Shared views** – personal views that other users shared

The filter above the list searches the name, the description, the columns and
the FlyQL query of the views.

## Limits

Administrators can control the number of views a user can create via the configuration file.
By default, the limit is `0`, meaning **no restriction**.

```yaml
limits:
  max_saved_views_per_user: 0
```

The limit counts every view the user has saved — across all sources, and in
both scopes — so it bounds one account's total, not their views per source.
Deleting a view frees a slot. The limit applies when a view is created; it is
not re-checked when an existing one is edited.

## Activation and Execution

When a Saved View is selected:

- All stored parameters are applied to the Explorer
- The data is not immediately fetched - you must press **Execute** to run the query and see the results

## Creating a View

To create a view:

- Open the menu (**…**) beside the name of the current view and select
  **Save new view as…**
- Choose the **Scope** (**Personal** or **Source**), and enter a **Name** and
  an optional **Description**. For a personal view, turn **Shared** on to let
  other users of the source use it
- Click **Create**

The server builds a URL-friendly `slug` from the name, with a random tail. The
slug is used in the URL, so it reflects the view's purpose. It is unique within
the source and does not change, so a link to a view always opens the same one.

## Actions in the Views Menu

Depending on permissions and state:

- **Save** – Overwrite the current view with the columns, filters and other
  settings on the page (name and description stay unchanged)
- **Save new view as…** – Create a new view from the current state
- **Edit view** – Modify name, description, scope, or sharing. It does not
  change the stored settings
- **Reset to default view** – Go back to the default view of the source
- **Delete** – Remove the view

**Save**, **Edit view** and **Delete** are there only for a view you may
change.

## URL Behavior

The URL of the explorer holds the whole state of the page: the columns, the
query, the time range, the limit and the graph settings. With a view selected,
it also has the `view` parameter (e.g. `view=errors-by-service-4b7fc2`).

- When you change filters or columns and execute, the URL changes with them and
  keeps the `view` parameter
- When a link has both a view and other parameters, the parameters of the link
  win. A link shared from a view shows what the sender saw, also after the
  view changes

## Stored Parameters

A Saved View stores:

- Columns
- FlyQL query
- Raw SQL `WHERE` condition (if used)
- Time range (`from` / `to`) and time zone
- Graph settings (visibility, group by column)
- Limit
- Context columns (e.g. the containers of a Docker source)
