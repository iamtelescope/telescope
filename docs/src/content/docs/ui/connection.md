---
title: Connection configuration
description: Learn how to create, manage, and configure connections in Telescope
---

Connections are reusable objects that store technical connectivity details for external systems like databases and container runtimes. Once created, connections can be shared across multiple sources.

## Creating connections

<img src="/_assets/ui/connection_new_light.png" alt="The first step of the connection form, with ClickHouse picked" class="shot-light" />
<img src="/_assets/ui/connection_new_dark.png" alt="The first step of the connection form, with ClickHouse picked" class="shot-dark" />

Telescope supports several kinds of connections, each with different configuration requirements:

- **[ClickHouse connection](/ui/connection/clickhouse)**
- **[StarRocks connection](/ui/connection/starrocks)**
- **[Kubernetes connection](/ui/connection/kubernetes)**
- **[Docker connection](/ui/connection/docker)**

## Viewing connections

The **Connections** page is a table of the connections you can read. Its
columns are:

- **Name** – a link to the connection's page
- **Slug**
- **Kind** (with icon)
- **Description**
- **Created** and **Updated**

The filter above the table searches by name, slug, kind or description.
**New connection** is there for a user who can create connections.

## Editing connections

To edit a connection, click its name in the list, then click **Edit** on its
page.

Everything can be edited except the slug: it is the connection's address, and
sources, links and token scopes refer to it. The edit form shows it read-only;
rename the connection through its name instead. See
[Identifiers](/concepts/identifiers).

:::note[Impact on sources]
Editing connection parameters will affect all sources that use this connection. Changes take effect immediately.
:::

### Credential fields

Passwords, client certificate keys and kubeconfigs are never sent back to the
browser — see [Credentials and secrets](/concepts/connection#credentials-and-secrets)
for why. The form therefore opens with those fields **blank**, and each one
carries a chip saying what is stored:

| Chip           | Meaning                                                           |
| -------------- | ----------------------------------------------------------------- |
| **Not set**    | Nothing is stored for this field                                  |
| **Configured** | A value is stored. Leave the field blank to keep it               |
| **Unreadable** | A value is stored but cannot be decrypted — re-enter it to repair |

Typing changes the chip to show what saving will do: **Will be set** or
**Will be replaced**. An emptied field keeps the stored value. To delete a
stored value, press **Clear** next to the chip: the chip then says **Will be
cleared**. **Keep stored value** undoes the change.

A blank field is not an empty password. Untouched secrets are left out of the
request entirely, so everything you did not edit keeps its stored value:

- A Kubernetes connection can be renamed or re-filtered without pasting the
  kubeconfig again. A change of **Kubeconfig from** to **File on the server**
  deletes the stored content when you save.
- The advanced TLS panel stays expanded while editing even though the key is
  blank, so it is visible that mTLS is configured.

When you change the address of a saved connection, the stored secrets are not
sent to the new address: the chip says **Enter again**. See
[A new destination needs the secrets again](/concepts/connection#a-new-destination-needs-the-secrets-again).

### Testing while editing

**Test connectivity** on a saved connection checks the configuration currently
on screen, merged over whatever is stored — so a change of user can be tested
without re-typing the password. It requires the `edit` permission on the
connection.

## Connection details page

<img src="/_assets/ui/connection_light.png" alt="The page of a ClickHouse connection" class="shot-light" />
<img src="/_assets/ui/connection_dark.png" alt="The page of a ClickHouse connection" class="shot-dark" />

The page of a connection has tabs:

- **Overview**
  - **Common** – name, description, slug, created and updated times
  - **Target** – the connection parameters, with credentials shown as
    **configured** / **not set** / **unreadable** rather than as values — no
    role can read a stored credential back out

- **Access control** (needs `grant`)
  - The users, service accounts and groups with a role on this connection,
    and the controls to grant and revoke roles

- **Guardrails**
  - The query limits of the connection — see [Guardrails](/concepts/guardrails)

- **Status** (needs `edit`)
  - How many queries run through the connection, the pool of connections
    that Telescope holds for it, and what the database says about itself: the
    version, the limits of the account, its running queries. The tab is the
    same as the [Status tab of a source](/ui/source#status), without the table

- **History** (needs `view_history`)
  - The changes made to the connection — see [Audit log](/concepts/audit-log)

## Managed by another tool

A connection that a tool such as Terraform manages has a **Managed by
terraform** banner on its page. Change it in that tool: the next run of the
tool can undo a change made here.

Telescope does not stop the change. Before it saves an edit, a change of access
or a delete, it asks **Change anyway?**. **Cancel** changes nothing. How a tool
sets its label is in [Managed objects](/api#managed-objects).

**Remove from terraform management** in the banner removes the label, for who may
edit the connection. Nothing else changes, and Telescope no longer asks. Remove
the connection from the code and the state of the tool first, or its next run
puts the label back.

## Deleting connections

To delete a connection, open its page and click **Delete**.

:::danger[Cannot delete connections in use]
You cannot delete a connection that a source uses. Delete those sources, or
bind them to another connection, first. A delete of a connection in use is
refused, and nothing changes.

The stored credentials of a deleted connection are destroyed and cannot be
recovered.
:::

## Connection permissions

Access to a connection comes from roles. See
[Roles and permissions](/concepts/roles) for every role and permission.

### Permission requirements

| What you want to do                  | Required permission                        |
| ------------------------------------ | ------------------------------------------ |
| See the connection in the list       | `read` on the connection                   |
| Create a new connection              | `global_create_connection`                 |
| Edit connection parameters           | `edit` on the connection                   |
| See the Status tab                   | `edit` on the connection                   |
| Use connection when creating sources | `use` on the connection                    |
| Delete connection                    | `delete` on the connection (if not in use) |
| Grant access to others               | `grant` on the connection                  |

A global permission stands for the same permission on every connection:
`global_edit_connection` is `edit` on each of them.

:::note[Creating sources]
To create a source using a connection, you need:

1. the global permission **`global_create_source`**
2. the **`use`** permission on that connection

The owner of a connection does not have `global_create_source` from that role.
:::

## Managing connection access

If you have the `grant` permission on a connection, you can manage who has
access to it:

1. Open the page of the connection
2. Open the **Access control** tab
3. In the section for users, service accounts or groups, select the subject
   and a role
4. Click **Grant**

To take a role away, select its rows in the table and click **Revoke**.

The built-in connection roles are **Owner**, **Editor**, **Viewer**, **User**
and **Auditor**; custom roles are in the same list. A role that holds a
permission you do not hold is in the list but inactive. See
[Built-in roles](/concepts/roles#built-in-roles) for what each one gives.

## Best practices

1. **Naming conventions**
   - Include environment in name (e.g., "Production ClickHouse", "Staging Docker")
   - Use clear, descriptive names that indicate purpose and environment

2. **Security**
   - Always enable SSL/TLS for production connections
   - Verify SSL certificates in production
   - Use separate connections for different environments
   - Regularly rotate credentials
   - Grant minimum required permissions

3. **Reusability**
   - Create connections at appropriate scope (team, project, environment)
   - Share connections across sources accessing the same system
   - Document connection purpose in description field

4. **Access control**
   - Grant `use` to the people who need to create sources
   - Keep `edit` and `delete` for administrators: `edit` is enough to use the
     stored credentials
   - Use groups for easier permission management

## Related documentation

- [Connection concepts](/concepts/connection) – Technical details about connections
- [Source configuration](/ui/source) – How to create sources using connections
- [Authentication & authorization](/concepts/auth) – Permission model details
