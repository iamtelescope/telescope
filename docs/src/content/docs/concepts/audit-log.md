---
title: Audit log
description: What Telescope records about changes to its own settings, sign-ins and refused changes, who can read it, and how long it is kept
---

The **audit log** answers "who changed this, when, and from where". Telescope
records every change to its own settings - connections, sources, saved views,
guardrails, roles, groups, users, service accounts, tokens - every sign-in and
sign-out, and every attempt to change something that was refused.

Queries against data sources are not in it: the audit log is about Telescope's
configuration, not about the logs people read through it.

## What a record holds

Each record is one fact:

- **action** - what happened, as `object.verb`: `source.update`,
  `connection.role.grant`, `user.login.failed`;
- **actor** - who did it: a person, a service account, `system` (the server
  itself, the `telescope` CLI) or `anonymous` (a failed sign-in, redeeming an
  invite), with the token they called with;
- **target** - the object it happened to: a connection, source, user, service
  account, group, role, or `global` for global roles, the system guardrails
  (`global.guardrails.update`, `global.override.create`,
  `global.override.update`, `global.override.delete`), the system settings
  (`global.settings.update`) and the issuer an OIDC provider is bound to
  (`global.oidc_issuer.bind`);
- **subject** - who a role, membership or override was about, when there is
  one;
- **changes** - the fields that changed, `{"field": {"old": ..., "new": ...}}`.
  A create holds every field as `new`, a delete the last state as `old`;
- **via** - `ui`, `api`, `mcp` or `system`, the client address and
  User-Agent, and the request id shared by every record of one request;
- **outcome** - `ok`, or `denied` with the reason;
- **reason** - why a change happened when it was a consequence of another.

A record is written in the same transaction as the change it describes: a
change that is saved always has its record, and one that fails leaves none.
Records are never edited.

A change that changes nothing - granting a role that is already there,
renaming to the same name - leaves no record.

### Secrets

Passwords, keys, tokens and invite codes never reach the log. A changed
secret shows only as `{"changed": true}`.

### Consequences

When a change takes other things with it, each of them is recorded in the
history of what it belonged to, with the cause as the `reason`. Deleting a
group records, on every connection and source it held a role on,
`connection.role.revoke` with the reason `group oncall deleted`, and on every
member a `group.member.remove`. Deleting a custom role records a
`*.role.revoke` with the reason `role <slug> deleted` for every binding of it.
Deleting a source records the end of each
personal saved view on it in its owner's history. All of them share the
request id of the delete.

### Refusals

An attempt to change something without the right to is recorded with the
outcome `denied` and one of four reasons:

- `role` - no role gives the permission;
- `token_scope` - the person behind the token has the permission, the token
  does not carry it;
- `not_visible` - the caller cannot see the object at all. The caller is told
  it does not exist; the object's history shows that someone tried;
- `not_covered` - the change would hand out or take away more than the caller
  holds (see [Roles and permissions](/concepts/roles#nobody-hands-out-more-than-they-hold)).
  The record's details list every missing permission, including the ones the
  caller was not told about.

Refused reads are not recorded. Neither is a call that a guardrail or a system
guardrail refused: those are in the server log and in the metrics.

### Sign-ins

A sign-in, a sign-out and a failed sign-in of an existing account are
recorded in that account's history. A failed sign-in under a name with no
account behind it is left to the server log, so the audit log does not
collect guessed usernames.

## Who can read it

| What                                     | Who                                                                              |
| ---------------------------------------- | -------------------------------------------------------------------------------- |
| The whole log                            | `view_audit_log` (`tlsc-admin`, the global `tlsc-auditor`)                       |
| History of a connection, source, account | `view_history` on it (`tlsc-owner`, `tlsc-auditor`), or `view_audit_log`         |
| History of a person                      | `global_read_user` or `view_audit_log`                                           |
| History of a group                       | `global_read_group` or `view_audit_log`                                          |
| History of a role                        | `view_audit_log`, in the whole log (`role.create`, `role.update`, `role.delete`) |
| History of a deleted object              | `view_audit_log`, in the whole log                                               |
| One's own history                        | `view_own_history`: everyone, and a scoped token given it                        |

The client address and User-Agent are shown only with `view_audit_log` and in
one's own history. The history of a person, group or service account also
holds what was done to it elsewhere: roles granted to it, groups it joined,
overrides it was given.

See [Roles and permissions](/concepts/roles) for the roles, and
[Public API](/api#audit-log) for reading the log through
`AuditService`.

## In the web interface

<img src="/_assets/ui/audit_log_light.png" alt="The audit log, filtered" class="shot-light" />
<img src="/_assets/ui/audit_log_dark.png" alt="The audit log, filtered" class="shot-dark" />

<img src="/_assets/ui/audit_event_light.png" alt="One audit event, with what changed" class="shot-light" />
<img src="/_assets/ui/audit_event_dark.png" alt="One audit event, with what changed" class="shot-dark" />

- **Administration → Audit log** - the whole log, for `view_audit_log`.
- A **History** tab on a connection, source and service account (for those
  who may read its history), and on a group and a person in RBAC.
- **Settings → Security log** - one's own history.

Each works like the explorer: a FlyQL filter, a time window, **Execute**.
Records come newest first, a page at a time, with the usual pager under the
table. Click the header of a column to sort by it. Every field is a column;
**Columns** chooses which are shown, and **Reset to default** there brings the
first set back.

The name of an actor, a target or a subject is a link to its page when you may
open that page and the object still has the name of the record. The client
address and User-Agent can be sorted by only where they are shown.
Clicking a record opens it: who, from where, and what changed, field by field,
before and after. The open record stays marked in the table.

**Via** shows `api` as **CLI** for telescopectl and as **Terraform** for the
Terraform provider. This is based on the User-Agent, which a client can set to
anything, so read it as a hint, not as proof. Filters and sorting use the stored
value, `api`.

## Filters

The log is filtered with [FlyQL](/concepts/querying), on the server. Every
field of a record can be named by the name it has in the API (`create_time`,
`actor_name`, `target_slug`), and `changes` and `details` by path. A field
that is empty in a record matches `""`. Without `view_audit_log`, `ip` and
`user_agent` are not shown and cannot be filtered on either:

```text
action = "source.update" and target_slug = "nginx"
outcome = "denied" and reason = "token_scope"
actor_name = "alice" and category = "change"
changes.columns.level.type.new = "LowCardinality(String)"
```

`category` is `change`, `activity` (sign-ins, sign-outs, refusals, a
connection test that kept the stored secrets on a new address) or
`maintenance` (the cleaner's own runs).

## How long it is kept

- The history of an object that still exists is kept for as long as it
  exists.
- The history of a deleted object is kept for `audit.deleted_retention_days`
  after the delete, 90 days by default.
- Sign-ins, sign-outs and refusals are kept for
  `audit.activity_retention_days`, 90 days by default.
- The cleaner's own records are kept for
  `audit.maintenance_retention_days`, 365 days by default.

`0` keeps forever. A background worker removes what is due once an hour and
records what it removed. See [Configuration](/setup/config#audit).

## Privacy

`privacy.client_ip` decides what is kept of a client's address - all of it,
masked to its network, or nothing - and `privacy.user_agent` whether the
User-Agent is kept. Both apply to the audit log and to the server's own log.
See [Configuration](/setup/config#privacy).

## Shipping it elsewhere

Two ways:

- `audit.log: true` writes every record as a JSON line to the server log once
  its transaction commits, for a log shipper to pick up.
- `ListAuditEvents` with `settled` and `order_by: "create_time"` pages through
  the log oldest first without gaps: it returns only records older than a
  minute, so a record from a slow transaction never lands on a page already
  read.
