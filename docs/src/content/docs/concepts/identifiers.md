---
title: Identifiers
description: How Telescope addresses sources, connections, groups, API tokens and service accounts - the slug, its format, and why it never changes.
---

Everything you can address in Telescope - in a URL, in the API, in the config
file - has a **slug**: a short identifier chosen when the object is created
and never changed afterwards. Beside it sits a **name**, which is for people
and can be edited at any time.

| Object          | Identifier                    | Display name |
| --------------- | ----------------------------- | ------------ |
| Source          | slug                          | name         |
| Connection      | slug                          | name         |
| Group           | slug                          | name         |
| API token       | slug, unique per owner        | name         |
| Service account | slug (the account's username) | description  |
| Saved view      | slug, unique per source       | name         |
| User            | username                      | -            |

Database ids never leave the server: no address, request or response carries
one. A person is addressed by username - `/rbac/users/alice` - escaped in the
URL when it holds characters a path cannot. A link to `/sources/nginx-access`
or a `default_group: platform` in the config means the same thing on every
installation that has an object by that slug.

## Format

A slug is 1 to 63 characters of lowercase latin letters, digits and hyphens.
It starts with a letter and ends with a letter or a digit:

```
^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$
```

| Valid             | Not valid   | Why                 |
| ----------------- | ----------- | ------------------- |
| `nginx`           | `Nginx`     | uppercase           |
| `clickhouse-prod` | `my_source` | underscore          |
| `web-01`          | `1abc`      | starts with a digit |
| `new`             | `abc-`      | ends with a hyphen  |
|                   | `-`         | not a letter        |

This is the format of [AIP-122](https://google.aip.dev/122). No word is
reserved: a source can be called `new`.

## A slug never changes

A slug is set on create. No update changes it, for any object: an edit form
shows it read-only, and an API update that sends a different slug is refused
with `slug cannot be changed`. Rename the object instead - the name is free
to change, and every link, saved view, role grant, token scope and config
entry that refers to the slug keeps working.

## Generated slugs

The forms fill the slug in from the name as you type, until you edit it by
hand.

A create request may also leave the slug out. The server then builds one from
the name the same way:

- lowercase, every run of other characters becomes one hyphen;
- anything before the first letter is dropped, and the result is cut to 63;
- a slug already taken gets a numbered suffix: `nginx-access-2`, `-3`, ...;
- a name with no latin letters at all gets a prefix and a random tail:
  `src-k3x9q` for a source, `conn-` for a connection, `grp-` for a group,
  `tok-` for a token.

There is no transliteration: `Логи` becomes `src-…`, not `logi`. Pick the slug
yourself when it matters. A service account has no name to build one from, so
its slug is always required.

The response to a create carries the slug that was used.

## Groups

Groups are addressed by slug - `/rbac/groups/platform` in the UI,
`/ui/v1/rbac/groups/platform` in the API - and a role granted to a group names
it by slug. The group created at first sign-up is `admins`.

Two groups may share a name - only the slug is unique - so every list and
picker shows the slug beside the name.

`default_group` for [GitHub and OIDC providers](/setup/config) is a group slug, and so is each value of `group_mapping`. The
server creates the group when it starts, with that slug as its name, so roles
can be granted to it before anyone signs in; a group that already exists is
left as it is. If the group is deleted while the server runs, the next login
creates it again.

## Saved views

A saved view's slug is unique within its source, so a source and a slug name
exactly one view - the same one for everyone who can see it. The server always
builds the slug: the view's name plus a random tail, `errors-3fa91c`.

## API tokens

A token's slug is unique among its owner's tokens: two people can each have a
token called `ci`. A token is deleted by its slug, and the slug is what the
[public API](/concepts/service-accounts) names it by.
