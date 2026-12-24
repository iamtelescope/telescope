---
title: Users and access
description: Managing users, groups and role grants from the Telescope web interface
---

The **Identity & access** section of the menu holds Users, Service accounts,
Groups and Roles.

- **Users, Groups and Roles** each open with their own read permission:
  `global_read_user`, `global_read_group` and `global_read_role`. The buttons on
  them follow their own permissions too: inviting a user needs
  `global_create_user`, deactivating one `global_edit_user`, and so on. A user
  without the read permission does not see the item and is refused by the server
  if they navigate there directly. See [Roles and permissions](/concepts/roles)
  for which permission does what.
- **Service accounts** is there for everyone, like Sources and Connections: the
  list holds the accounts you can see, which for most people is the ones you
  hold a role on.

See [Roles and permissions](/concepts/roles) for the model itself.

There is no superuser account. Admin rights come from a role binding like any
other, so the screens below are the whole of user management: if the last admin
loses access, it is recovered from the server host with
`telescope user grant-admin <username>`, not from here.

## Users

The list shows every account, with its status, groups and last login. Status is
two separate facts side by side:

| Label                     | Meaning                                                           |
| ------------------------- | ----------------------------------------------------------------- |
| **Active** / **Inactive** | Whether the account may sign in at all                            |
| **Invite pending**        | A local account created by invite that has not yet set a password |
| **Invite expired**        | The same, except the code has run out and no longer works         |

The expiry is decided by the server, so a browser with a wrong clock cannot make
a dead invite look usable. An expired invite is not an error state — the account
is fine, it just needs a fresh code, which is one button on the user's page.

### Creating a user

**New user** takes a username and an optional first and last name. There is no
password field: Telescope issues a one-time **invite code** instead, so the
person who creates an account never knows the credential that account ends up
with.

:::caution[The code is shown once]
It is displayed on the page that created the user and never again — it is stored
hashed, exactly like a session or an API token, and cannot be read back. Copy it
before leaving the page. If it is lost, issue a new one with **Regenerate
invite**.
:::

Hand the code over out of band — chat, in person. It is deliberately not a link
and never appears in a URL: a code in a URL ends up in browser history, proxy
logs and `Referer` headers.

The recipient signs in with their username and the code **in the password
field**. Telescope recognises it, asks them to choose a password, and signs them
in. A wrong or expired code gives the same "invalid credentials" answer as a
wrong password, so the login form never reveals which accounts have an invite
outstanding. A code that has expired between the two steps lands on a page that
says so and offers the way back to sign-in.

Accounts arriving through GitHub or an OIDC provider are created on first login instead, and
have no invite or password of their own.

## A user's page

**Provider** says where the account signs in: **Local**, **GitHub** or an OIDC
provider by its slug. The members of a group have the same column, for a reader
who may see users (`global_read_user`). A GitHub
account has a link to its profile, under its GitHub login, which can differ from
the username here. Telescope learns the login when the person signs in, so an
account that has not signed in since the upgrade has no link yet.

### Status

**Deactivate** takes effect at once, not at next login: existing sessions and
API tokens are refused from the next request onwards. Nothing is destroyed —
the account keeps its groups, grants and tokens, and **Activate** puts all of it
back to working. Use it to suspend someone rather than to take their access
away.

You cannot deactivate your own account: there would be nobody left to undo it.

If that would leave any [service account](/concepts/service-accounts) without
an active owner — the user owns it directly, is the last active member of an
owning group, or owns an account that owns it — the confirmation names those
accounts. Deactivating is still allowed: the accounts keep working and say
**No active owner** until someone takes them over, or the user is reactivated.

### Regenerate invite

Issues a fresh one-time code for a **local** account. It is the same action for
two situations: an invite that expired before it was redeemed, and a user who
has lost their password.

:::caution[It revokes the current credential]
Regenerating clears the existing password or pending invite, and deletes that
user's sessions and API tokens. They are signed out everywhere and their tokens
stop working; anything automated under that account has to be re-issued.
:::

Not offered for GitHub or OIDC accounts — those have no password for Telescope
to replace.

### Granted global roles

Roles bound to the user directly, shown with `grant_global_role`. **Admin**
(`tlsc-admin`) carries every global permission, so granting it hands over full
control of the installation. The picker offers every global role, built-in and
custom, each with its slug; a role whose permissions you do not all hold is
there but inactive, with what you lack. See
[Roles and permissions](/concepts/roles).

### Effective global roles

Every global role the user holds and where it comes from: **directly**, or
**through** a group. Read-only: grant and revoke in the section above or on the
group's page.

### Groups

Every group the user belongs to, with what each one grants, and controls to add
or remove membership. Group names link to the group's own page.

Removing someone from a group takes away everything that group granted, which
may include their admin rights. The rights come back the moment membership does.

Deactivating a user, regenerating their invite, and changing their groups are
refused unless you hold every permission of every role they hold, their groups'
included: nobody hands out or takes away more than they have. The refusal says
what is missing where you may grant roles.

## Groups

A group is a named set of users that roles can be bound to. It has a name,
which can be changed, and a [slug](/concepts/identifiers) — its address
(`/rbac/groups/sre`) and what role grants and `default_group` in the config
refer to it by. The slug is chosen when the group is created (it follows the
name until you edit it) and never changes, so renaming a group breaks nothing. Granting to a group
rather than to each person is how access stays manageable: a role bound to
**sre** applies to everyone in it, now and later.

A group's page lists its members — each linking to that user's page — and the
global roles bound to it. The first account created on a fresh installation is
put in a group with the slug **admins**, bound to the global Admin role (`tlsc-admin`). Nothing about
that group is special: it can be renamed, added to, or emptied like any other,
which is also why it is worth being careful with it.

Deleting a group removes the bindings that used it. The users survive; what they
held through the group does not.

If the group is what keeps a service account owned, the confirmation names the
accounts it would leave without an active owner. The deletion still goes
through; hand the accounts over first if they matter.

## Roles

Every role you may see, paged, with its kind, whether it is **Built-in** or
**Custom**, its permissions and how many bindings it has. Built-in roles come
with Telescope (their slugs start with `tlsc-`) and cannot be changed; custom
roles are made here. A role's page lists its permissions with what each one
allows.

- **New role** (with `global_create_role`) opens the form: the kind, a name, a
  slug made from the name, a description, and the permissions, picked from a
  searchable list. Beside it, **What the role allows** shows what the chosen
  permissions let a holder do. A permission you cannot put in the role is
  inactive; hovering it says why.
- **Duplicate** starts the form from any role, built-in ones included.
- **Edit** (with `global_edit_role`) changes a custom role. When the change
  touches the permissions of a role that is held, the form asks first, with the
  number of bindings: every holder gets the change at once.
- **Delete** (with `global_delete_role`) removes a custom role and every binding
  of it, after a confirmation that gives their number.

Which roles you may make, change and delete, and what they may hold, is in
[Roles and permissions](/concepts/roles#custom-roles).

Global roles are granted to a user or a group from their pages here, and to a
service account on its **Granted roles** tab; the others are granted on the
source, connection or service account they apply to, where the picker likewise
offers only the roles you may grant.

## Service accounts

Accounts for automation, with tokens that outlive the people who issued them.
What they are and how ownership works is in
[Service accounts and API tokens](/concepts/service-accounts); this is the
screens.

### The list

Every account you can see, with its status, how many tokens it has and when one
was last used. Next to the search box, a filter narrows it:

| Filter           | Shows                                                                                                    |
| ---------------- | -------------------------------------------------------------------------------------------------------- |
| **All accounts** | everything you can see                                                                                   |
| **Mine**         | the accounts you hold a role on, directly or through a group — not those a global permission alone shows |

The filter is part of the address, so it survives a reload and can be linked
to.

**New service account** appears for whoever holds
`global_create_service_account`. It asks for a [slug](/concepts/identifiers) —
lowercase letters, digits and hyphens, starting with a letter; it cannot be
changed later — and an optional description, and opens the new account's **Tokens**
tab.

### An account's page

- **Overview** — description, status, how many people, groups and accounts own
  it, its tokens and when they were last used, who created it and when. A
  warning appears when the account has no active owner, or is disabled.
- **Access control** — who owns, edits and views the account: people, groups
  and other service accounts. Shown only to those who can grant on the account.
  Revoking owners warns, in the confirmation, about any account that would be
  left without an active owner; a grant that would let an account act on itself
  is refused with the reason.
- **Granted roles** — what the account itself holds: global roles, roles on
  sources and connections, and the groups it belongs to. A role on a source or
  a connection is granted on that object. A global role is granted and revoked
  here, with the picker above the table, by someone with `grant_global_role`.
- **Tokens** — its tokens, the same panel as a person's own. A disabled account
  issues none until it is enabled again.

**Disable** and **Enable** ask for confirmation, saying what happens to the
tokens; disabling also names the accounts this one is the only active owner
of. **Delete** removes the account with its tokens and every role it holds.

## Managed by another tool

A user, group, role or service account that a tool such as Terraform manages
has a **Managed by terraform** banner on its page, and Telescope asks **Change
anyway?** before it saves a change to it. It works as for a
[connection](/ui/connection#managed-by-another-tool). The members of a managed
group belong to the group, and a change of them asks too.

A role granted by such a tool asks the same before it is revoked. When several
rows are revoked or removed at once, Telescope does them one by one and stops
at the first **Cancel**: the rows before it are already changed, and a message
says how many, such as **Revoked 1 of 2 roles**.

Whoever may edit the object can remove the label with **Remove from terraform
management** in the banner. For a role binding, the button is beside the label in
the **Managed by** column, for whoever may grant the role.

## API tokens

A person's own tokens are under **Settings → API tokens**, in the panel opened
from the bottom of the menu. A service account's are on its **Tokens** tab.
Both work the same way.

The list shows each token's name and the start of its value, what it can reach
— **Full access**, a scope in words, or how many scopes — its expiry, when it
was last used, and when it was created. An expiry in the next two weeks is
flagged, and an expired one stands out.

**Create** asks for:

- **Name.**
- **Expires in** — 7, 30 or 90 days, a year, or never. 90 days unless changed.
- **Access** — **Full access**, everything the owner can do, or **Scoped**.

A scoped token is built from scopes, one row each: what it applies to (a source,
a connection, a service account, every one of a kind, or global), and which
permissions it grants there. The permissions are the catalogue's, with a description on
hover. Telescope refuses a scope the owner could not use themselves.

The token itself is shown once, after it is created. Copy it then: it is stored
hashed and can never be shown again.
