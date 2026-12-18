---
title: Service accounts and API tokens
description: Non-login accounts for automation, who owns them, and how API tokens are scoped, expired and revoked
---

Automation — CI jobs, scripts, Terraform, an MCP client — needs to talk to
Telescope without a person behind it. Telescope gives it a **service account**:
an account that cannot sign in, owns API tokens, and holds roles like anyone
else. Its tokens keep working when the people who set it up move on, which is
the point: a token issued by a person stops the day that person is deactivated.

:::note[Where tokens are accepted]
Tokens authenticate against the [gRPC API](/api) and the
[MCP endpoint](/setup/mcp-clients). The web UI's HTTP API takes only a
session. The permissions described below apply to every call a token makes,
log queries included.
:::

## Service accounts

A service account is a user record of its own kind:

- **It cannot sign in.** It has no password and no identity provider, and
  Telescope never creates a session for it, whatever path a request takes.
  Tokens are its only credential.
- **It is named by a slug.** The account's identifier is a
  [slug](/concepts/identifiers) — lowercase letters, digits and hyphens,
  starting with a letter — chosen when it is created and never changed. It has
  no separate display name; the description says what it is for.
- **It shares the username namespace with people.** The slug is the account's
  username: an account cannot take a person's name, nor a person an account's. A GitHub or OIDC login whose name
  is already taken gets a suffix, exactly as it would if a person held it.
- **It holds roles like a user.** Roles on sources and connections, global
  roles and group membership all apply to it unchanged.
- **It can be disabled.** Every token it holds stops authenticating at once,
  and no new token can be issued until it is enabled again. Its roles and
  tokens are kept.
- **Deleting it** takes its tokens and every role it holds with it.

### Who manages an account

An account is an object with roles of its own, the way a source is:

| Role                         | Permissions                                                        |
| ---------------------------- | ------------------------------------------------------------------ |
| **Owner** (`tlsc-owner`)     | `read`, `edit`, `delete`, `grant`, `manage_tokens`, `view_history` |
| **Editor** (`tlsc-editor`)   | `read`, `edit`, `manage_tokens`                                    |
| **Viewer** (`tlsc-viewer`)   | `read`                                                             |
| **Auditor** (`tlsc-auditor`) | `read`, `view_history`                                             |

Custom roles of the service account kind can be made too; see
[Roles and permissions](/concepts/roles).

- `manage_tokens` is the right to issue and revoke the account's tokens — in
  practice, the right to act as it.
- `grant` is the right to change who holds roles on the account, and to see who
  does.

These roles can be held by a person, a group, or **another service account**.
Nothing about who is asking matters, only what they hold: a service account
with the right roles manages accounts exactly as a person would, which is how
Terraform or a provisioning job keeps a fleet of accounts. A scoped token can
too, if its scope names service accounts (see [below](#full-and-scoped-tokens)).

**Creating an account** needs the global permission
`global_create_service_account`, carried by the **Admin** and **Service Account
Manager** roles. Whoever creates it becomes its owner — a person, or the
account that created it.

Global permissions — `global_read_service_account`, `global_edit_service_account`
and the rest, all carried by Admin — apply to every account at once. They are
also how an account nobody looks after any more is taken over: an
administrator can always reach it.

### An account never acts on itself

An account cannot hold any role on itself, by any route:

- **Directly** — `ci` cannot be granted a role on `ci`.
- **Through a group** — `ci` cannot join a group that holds a role on `ci`, and
  such a group cannot be given a role on `ci` while `ci` is in it.
- **Through other accounts** — if `ci` holds a role on `deploy`, `deploy` cannot
  be given a role on `ci`, and so on down any chain. Otherwise `ci` could issue
  a token for `deploy` and, through it, tokens for itself.

Telescope refuses the grant, or the group membership, that would close such a
loop, and names the accounts involved. This keeps a leaked token from
re-issuing itself forever.

:::caution[A global role is the exception]
A global role that carries service-account permissions — Admin, or one with
`global_manage_tokens_service_account` — applies to every account, the holder
included. Granting such a role to a service account is deliberately giving it
control of every account, itself among them.
:::

### What an account can reach

Exactly what it has been granted, like any user. Owning an account and giving
it access to data are separate rights:

- Its owner manages the account and its tokens.
- **Whoever manages a source or connection** grants the account a role there,
  on that object's **Access control** tab. An account's owner cannot open a
  source to it on their own authority — otherwise anyone able to create an
  account could hand it everything they can see.
- Global roles are granted on the account's **Granted roles** tab by someone
  with `grant_global_role`, group
  membership by someone with `global_manage_members_group` - and either only
  within what that person holds themselves.

:::caution[Granting to an account grants to its owners]
Anyone who can issue an account's tokens can act as the account. A role granted
to a service account therefore reaches everyone who owns it — and, when an
account owns it, everyone who owns that account. Check who owns an account
before granting it something.
:::

### Two ways to run it

- **Administrator-managed.** An admin creates the account, makes a team's group
  its owner, and grants it roles on the sources it needs. The team issues and
  revokes tokens from then on.
- **Self-service.** A group of developers is given the global **Service Account
  Manager** role — for instance through the identity provider's
  [default group](/concepts/auth#github-oauth). They create their own accounts
  and issue their own tokens; access to a source they do not own is granted by
  that source's owner.

Either way, an automation account can own the accounts it provisions: a
`terraform` account created by a team, owning the accounts it creates.

### The first token, from the command line

A new Telescope has no token, and every gRPC call needs one. A provisioning job
that sets up Telescope with no person gets the first token from the server
binary, which works straight against the database:

```sh
telescope service-account token provisioner --role tlsc-admin
```

The command makes the account `provisioner` if it does not exist, binds the
global role to it if it is not bound yet, and prints a new full token on
standard output - the token and nothing else. Each run makes one more token;
the earlier ones keep working until they are revoked. Everything else - people,
connections, sources, more accounts - the job does through the API with that
token.

The command needs the same configuration as `telescope migrate`: the config
file and `TELESCOPE_DB_PASSWORD`. An account made this way has no owner; its
changes are in the audit log with the actor `system`.

### Ownership, and accounts left without it

**Prefer a group as owner.** A group outlives any one person in it: someone
leaving the team takes nothing with them. An account owned by a single person
is one deactivation away from having nobody to look after it.

An account has an **active owner** while some owner leads to an active person:

- an active person,
- a group with at least one active person in it, or
- an active service account that itself has an active owner.

The last one follows chains: if `alice` owns `terraform` and `terraform` owns
fifty accounts, all fifty depend on `alice`. Accounts in a group do not count
as its members for this purpose — a group is backed by people.

Telescope never refuses an action because of ownership; it warns. Before any of
these, the confirmation names the accounts that would be left without an active
owner, down every chain:

- deactivating a user,
- deleting a group,
- disabling a service account,
- revoking owner roles on an account.

An account left that way **keeps working** — its tokens authenticate as before,
since breaking automation because someone left is exactly what accounts exist
to avoid — and its page says **No active owner**. Someone with the global
permissions takes it over by making a new owner on its Access control tab.

## API tokens

<img src="/_assets/ui/service_account_light.png" alt="The Tokens tab of a service account" class="shot-light" />
<img src="/_assets/ui/service_account_dark.png" alt="The Tokens tab of a service account" class="shot-dark" />

People and service accounts both have tokens. A person manages their own under
**Settings → API tokens**; an account's are on its **Tokens** tab.

Send one as `authorization` metadata on a [gRPC call](/api):

```bash
grpcurl -H 'authorization: Bearer tlsc_…' telescope.example.com:9900 \
  telescope.v1.IdentityService/WhoAmi
```

- **Name and slug.** A token has a name for people and a
  [slug](/concepts/identifiers) that is unique among its owner's tokens — two
  people may both have a token called `ci`. The slug follows the name unless
  you set it, and never changes.
- **Format.** `tlsc_` followed by 40 hexadecimal characters. The prefix makes a
  leaked token recognisable to secret scanners; the first characters are kept
  to tell tokens apart in a list.
- **Shown once.** Only a hash is stored. Copy the token when it is created; a
  lost token is deleted and replaced, not recovered.
- **Expiry.** Chosen when the token is created — 90 days unless changed, or
  never. An expired token is refused. Tokens close to expiry are flagged in the
  list.
- **Last used.** Recorded on each use (at most once a minute), and shown in the
  list, so a token nobody uses any more is easy to find.

### Full and scoped tokens

A **full** token can do everything its owner can, now and later.

A **scoped** token can do only what its scopes list, and **never more than its
owner**: its permissions are the intersection of the two. A scope names a kind,
a target and permissions:

| Scope                                   | Grants the token                                     |
| --------------------------------------- | ---------------------------------------------------- |
| `source nginx: read, use`               | reading and querying `nginx`                         |
| `source *: read`                        | reading every source its owner can read              |
| `connection prod-ch: read`              | reading that one connection                          |
| `service_account ci: manage_tokens`     | issuing and revoking `ci`'s tokens, if the owner may |
| `global: global_create_service_account` | creating service accounts, if its owner may          |

Anything a scoped token's scopes do not name does not exist for it, even where
its owner holds every right.

Because the intersection is taken on every request, a token tracks its owner:
take a role away from the owner and the token loses it on the next request.

When a token is created, Telescope refuses scopes the owner does not currently
hold on a named object, and global permissions the owner does not hold. A scope
over every object of a kind is not checked up front — objects come and go — and
is narrowed by the intersection instead.

A scoped token's scopes cannot be changed after it is created. Issue a new one.

### What is one's own

Three global permissions are about what belongs to the caller rather than to
an object. No role grants them; the owner holds them by being who they are,
and a scoped token has them only when its scopes name them:

| Permission               | Grants                                                     | Held by                        |
| ------------------------ | ---------------------------------------------------------- | ------------------------------ |
| `manage_own_tokens`      | issuing, listing and revoking one's own tokens             | every person                   |
| `manage_own_saved_views` | creating, changing and deleting one's personal saved views | every person and every account |
| `view_own_history`       | reading one's own history in the audit log                 | every person and every account |

A service account never holds `manage_own_tokens`: its tokens are managed
through its **Tokens** tab and `manage_tokens` on it, even when the caller is
the account itself. So a token of an account cannot mint another one past
that, and a scoped token cannot list or revoke its owner's other personal
tokens unless it was given `manage_own_tokens`.

Giving a token `manage_own_tokens`, or `manage_tokens` on an account, gives it
everything the owner or the account can do: a new token is measured against
the owner's (or the account's) permissions, not against the narrower scopes
of the token that issues it, so it can issue a full one. Give these
permissions only to a token that is trusted that far.

### Revoking

- **Delete the token** — it stops working on the next request.
- **Disable the owner** — every token of that person or account stops; enabling
  them brings the tokens back.
- **Regenerate a person's invite** — clears their password and deletes their
  tokens with it, for a compromised account.
