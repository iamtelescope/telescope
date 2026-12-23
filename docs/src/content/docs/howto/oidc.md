---
title: Sign in with an OIDC provider
description: Connect Telescope to Keycloak, Authentik, Microsoft Entra ID, Google, Dex or Okta, limit who may sign in and map the provider's groups to Telescope groups
---

Telescope signs users in through any OpenID Connect provider that has a
discovery document. Each provider is one entry of the list
`auth.providers.oidc` in the [config file](/setup/config#authprovidersoidc), and
one button on the login page.

## The steps for every provider

1. Pick a **slug** for the provider, such as `keycloak`. The slug is in the
   callback URL and is part of the key of each user, so pick it once.
2. At the provider, register a **confidential web client** (authorization code
   flow) with this redirect URI:

   ```
   <public_base_url>/login/oidc/<slug>/callback
   ```

3. Add the entry to the config, with the client ID, the client secret and the
   issuer URL.
4. Decide who may sign in (`required_claims`) and which groups they get
   (`default_group`, `group_mapping`).

```yaml
http:
  public_base_url: 'https://telescope.example.com'

auth:
  providers:
    oidc:
      - slug: keycloak
        name: Keycloak
        issuer_url: 'https://idp.example.com/realms/main'
        client_id: telescope
        client_secret: !env OIDC_KEYCLOAK_CLIENT_SECRET
        required_claims:
          groups: ['telescope-users']
        groups_claim: groups
        group_mapping:
          telescope-admins: admins
          sre: operators
```

:::caution[Do not change a slug]
A user is known by the slug of the provider and the `sub` claim. After a change
of the slug, each user of that provider gets a new, empty account at the next
sign-in, and the old account keeps the roles.
:::

### The issuer URL

`issuer_url` must be the issuer **exactly** as the discovery document of the
provider gives it in `issuer`, a trailing slash included. To see it, open
`<issuer_url>/.well-known/openid-configuration`. A difference of one character
fails each sign-in with `502`, and the server log names the two values.

Set it right before the first start. The server binds the slug to the issuer
at that start, and does not start again with another `issuer_url` for the
same slug: the accounts of the slug belong to the first issuer. See
[auth.providers.oidc](/setup/config#authprovidersoidc) for what to do when
the issuer really changes.

### Who may sign in

Without `required_claims`, each account that the provider signs in gets a
Telescope account. That is correct for a provider that is only yours and wrong
for a provider that is open to everybody, such as Google.

`required_claims` is a map from a claim name to a list of allowed values. The
user signs in only if **each** claim in the map is met:

- a claim with one value must be equal to one of the allowed values;
- a claim that is a list must contain one of the allowed values.

The comparison is exact and case-sensitive. A user who does not meet the claims
gets `403` and no account. When a user who has an account is refused, the
[audit log](/concepts/audit-log) records a failed sign-in with the reason
`required_claims`. The check is done at each sign-in, so a user who leaves the
group at the provider cannot sign in again. A session that is open stays open
until it ends; to stop it at once, deactivate the user.

### Groups

There are two ways to put provider users into Telescope groups, and you can use
the two together:

- `default_group`: each user of the provider joins this group. Telescope
  creates the group when the server starts.
- `groups_claim` and `group_mapping`: the claim holds the groups of the user at
  the provider, and the mapping says which of them gives which Telescope group,
  by [slug](/concepts/identifiers).

For the groups in `group_mapping`, **the provider owns the membership**. At
each sign-in Telescope adds the user to the mapped groups that the claim gives,
and removes the user from the mapped groups that the claim does not give.
The rules:

- Only the groups that the mapping names are touched. A group that an
  administrator gave by hand stays.
- Telescope remembers which memberships the provider gave. When you remove a
  line from the mapping, or point it at another group, the users lose the old
  group at their next sign-in, even if the claim still holds the name. The
  same happens when you remove `group_mapping` completely. A membership that
  an administrator gave by hand before the group was in the mapping is never
  taken away.
- Telescope creates each group of the mapping when the server starts, if it
  does not exist: named after the slug, with no roles. Give it roles then.
  The names come from the config only; no group is created from a value of
  the claim.
- Because of that, the server needs a migrated database to start: run
  `telescope migrate up` first. The same is true for `default_group`.
- If a mapped group is deleted while the server runs, the users lose the
  access that the group gave, and can still sign in. They are not added to it
  again, and the server log has a warning, until the next start of the server
  creates the group again. The new group has no roles.
- A group of the provider that is not in the mapping does nothing. A user
  cannot get a Telescope group because a group of the same name exists at the
  provider.
- A token with no groups claim means no groups: the user leaves all the mapped
  groups.
- A user of the provider cannot be added to a mapped group, or removed from
  it, by hand: change the group at the provider. Service accounts, local users
  and users of other providers can. The page of the group says so.
- Membership changes at sign-in only. A change at the provider has an effect
  at the next sign-in of the user.
- Each change is in the audit log, with the system as the actor.

### The username

The username comes from the first of these that has a value:

1. the claim named in `username_claim`, when you set it;
2. `preferred_username`;
3. `email`, only when `email_verified` is true;
4. `oidc-<sub>`.

When `username_claim` is set and the claim is empty, the username is
`oidc-<sub>`. If the name is taken by another account, Telescope adds `-<slug>`
to it. The first and last name and the picture come from the standard claims
`given_name`, `family_name`, `name` and `picture`, and are updated at each
sign-in. Telescope does not store the email address.

Telescope reads all claims from the **ID token**. It does not call the UserInfo
endpoint, so a claim must be in the ID token to count.

## Keycloak

- **Client:** Clients → Create client → OpenID Connect, _Client authentication_
  on, _Standard flow_ on. Put the redirect URI in _Valid redirect URIs_. The
  secret is on the _Credentials_ tab.
- **Issuer:** `https://<host>/realms/<realm>`
- **Groups:** Keycloak does not send groups until you add a mapper. On the
  client, open _Client scopes_ → the dedicated scope → _Add mapper_ → _By
  configuration_ → **Group Membership**. Set _Token Claim Name_ to `groups`,
  turn _Full group path_ off and keep _Add to ID token_ on.

```yaml
- slug: keycloak
  name: Keycloak
  issuer_url: 'https://idp.example.com/realms/main'
  client_id: telescope
  client_secret: !env OIDC_KEYCLOAK_CLIENT_SECRET
  required_claims:
    groups: ['telescope-users']
  groups_claim: groups
  group_mapping:
    telescope-admins: admins
```

With _Full group path_ on, the values are paths such as `/telescope-admins`;
use those in the mapping then.

## Authentik

- **Client:** create an _OAuth2/OpenID Provider_ with client type
  _Confidential_ and the redirect URI, and an _Application_ that uses it.
- **Issuer:** `https://<host>/application/o/<application-slug>/`, with the
  slash at the end.
- **Groups:** the `profile` scope of Authentik puts the group names into the
  claim `groups`.

```yaml
- slug: authentik
  name: Authentik
  issuer_url: 'https://auth.example.com/application/o/telescope/'
  client_id: '<client id>'
  client_secret: !env OIDC_AUTHENTIK_CLIENT_SECRET
  groups_claim: groups
  group_mapping:
    'Telescope Admins': admins
```

You can also limit access at Authentik itself, with a policy binding on the
application.

## Microsoft Entra ID

- **Client:** App registrations → New registration, _Web_ platform with the
  redirect URI. Create a secret in _Certificates & secrets_.
- **Issuer:** `https://login.microsoftonline.com/<tenant-id>/v2.0`. Use the
  tenant ID. The `common` and `organizations` endpoints do not work: their
  tokens name another issuer.
- **Groups:** Token configuration → _Add groups claim_ → for the **ID** token.
  The values are the **object IDs** of the groups, not their names.

```yaml
- slug: entra
  name: Microsoft
  issuer_url: 'https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/v2.0'
  client_id: '<application (client) id>'
  client_secret: !env OIDC_ENTRA_CLIENT_SECRET
  groups_claim: groups
  group_mapping:
    '8f2c1c56-0000-0000-0000-000000000001': admins
    '8f2c1c56-0000-0000-0000-000000000002': operators
```

Entra ID leaves the groups claim out for a user who is in very many groups
(more than 200). Telescope then sees no groups and removes the user from the
mapped groups. To prevent this, select _Groups assigned to the application_ in
the groups claim, and assign only the groups that Telescope uses.

To limit who may sign in, turn on _Assignment required_ on the enterprise
application, or use `required_claims` with the groups claim.

## Google

- **Client:** Google Cloud console → APIs & Services → Credentials → _OAuth
  client ID_ of type _Web application_, with the redirect URI.
- **Issuer:** `https://accounts.google.com`
- **Groups:** Google sends no groups. Use `default_group`.

:::danger[Set `required_claims` for Google]
Any Google account can complete the sign-in of a client that is open to
external users. Without `required_claims`, each of them gets a Telescope
account. The claim `hd` is the Google Workspace domain of the account.
:::

```yaml
- slug: google
  name: Google
  issuer_url: 'https://accounts.google.com'
  client_id: '<id>.apps.googleusercontent.com'
  client_secret: !env OIDC_GOOGLE_CLIENT_SECRET
  required_claims:
    hd: ['example.com']
  default_group: staff
```

Google sends no `preferred_username`, so the username is the verified email
address of the user.

## Dex

- **Client:** an entry in `staticClients` of the Dex config, with `id`,
  `secret` and `redirectURIs`.
- **Issuer:** the `issuer` of the Dex config.
- **Groups:** Dex sends `groups` only when the `groups` scope is asked for, and
  only for connectors that give groups.

```yaml
- slug: dex
  name: Dex
  issuer_url: 'https://dex.example.com'
  client_id: telescope
  client_secret: !env OIDC_DEX_CLIENT_SECRET
  scope: 'openid profile email groups'
  groups_claim: groups
  group_mapping:
    'my-org:sre': operators
```

## Okta

- **Client:** Applications → Create App Integration → _OIDC - OpenID Connect_ →
  _Web Application_, with the redirect URI as _Sign-in redirect URI_.
- **Issuer:** the Okta org, `https://<org>.okta.com`, or a custom authorization
  server such as `https://<org>.okta.com/oauth2/default`.
- **Groups:** on the _Sign On_ tab of the application, edit _OpenID Connect ID
  Token_ and set a _Groups claim filter_, for example the claim name `groups`
  with a filter that matches the groups for Telescope. With a custom
  authorization server, add the groups claim to that server and ask for the
  scope that carries it.

```yaml
- slug: okta
  name: Okta
  issuer_url: 'https://acme.okta.com'
  client_id: '<client id>'
  client_secret: !env OIDC_OKTA_CLIENT_SECRET
  groups_claim: groups
  group_mapping:
    telescope-admins: admins
```

Assign the application only to the people or groups that must have access:
Okta refuses the others before they reach Telescope.

## The button

Each provider has a button on the login page, with an icon and the text
"Sign in with `<name>`".

- `icon` sets the picture. It is the name of a built-in mark (`auth0`,
  `authelia`, `authentik`, `github`, `gitlab`, `keycloak`, `okta`) or your own
  image as a `data:` URL. When there is no `icon` and the slug is one of those
  names, the provider gets that mark. Other providers get a neutral key.
- `button_text` replaces the whole text of the button, at most 60 characters.

```yaml
- slug: corp
  issuer_url: 'https://login.microsoftonline.com/<tenant-id>/v2.0'
  client_id: '<client id>'
  client_secret: !env OIDC_CORP_CLIENT_SECRET
  button_text: 'Company account'
  icon: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg...'
```

An image of your own is PNG, SVG, WebP or JPEG, at most 32 KiB, and is shown
at 16 by 16 pixels on a dark card: use a light or coloured mark. To make the
value:

```bash
echo "data:image/svg+xml;base64,$(base64 < icon.svg | tr -d '\n')"
```

Telescope has no built-in mark for Google or Microsoft: their marks come with
rules of use that the owners set. Use the image that the owner gives for
sign-in buttons.

## Signing out

**Sign out** in Telescope ends the Telescope session only. The session at the
provider stays, as it does for the other applications that use the provider.
So the next click on the button of the provider signs the same person in again,
without a password.

To sign in as another person in the same browser, sign out at the provider
first, or use a private window.

## More than one provider, and one provider only

The list takes any number of entries. Each has its own slug, button and users:
the same person who signs in through two providers has two accounts.

To send everybody to one provider, set `auth.force_auth_provider` to
`oidc:<slug>`. The login page then goes to that provider at once. See
[Forced authentication](/concepts/auth#forced-authentication) for what this
does and does not close.

## When sign-in fails

A sign-in that fails ends on the login page. Above the form there is a
sentence for the user, and under it a closed block, **Show details**, with lines such as these:

```
code: required_claims_not_met
provider: oidc:keycloak
status: 403
time: 2026-12-08T19:04:11Z
request: 7f3c0a1e5b2d4c69
```

The block has no secret and no value of a token, so a user can send it to you
as it is. Find the cause in the server log by the `request` value: each log
line of that request carries it.

| `code`                                                                    | Cause                                                                                                                 |
| ------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| `provider_unreachable`                                                    | Telescope cannot read the discovery document, or `issuer_url` is not the issuer that the document names.              |
| `required_claims_not_met`                                                 | `required_claims` is not met. The server log names the claim.                                                         |
| `provider_denied`                                                         | The provider sent an error, for example the user refused the consent or the application is not assigned to the user.  |
| `state_cookie_missing`, `nonce_cookie_missing`, `verifier_cookie_missing` | The sign-in took more than 10 minutes, the page of the answer was opened again, or the cookies of the flow were lost. |
| `state_mismatch`                                                          | The answer belongs to a sign-in that another browser window started.                                                  |
| `token_exchange_failed`                                                   | The provider refused the code: usually a wrong `client_secret`, or a redirect URI that is not the registered one.     |
| `id_token_rejected`, `nonce_mismatch`                                     | The ID token did not pass the checks: signature, issuer, audience (`client_id`), time or nonce.                       |
| `id_token_missing`, `id_token_malformed`, `id_token_no_subject`           | The provider sent no usable ID token. Check that the scope has `openid`.                                              |
| `account_inactive`                                                        | The Telescope account of the user is turned off.                                                                      |
| `internal_error`                                                          | A fault of Telescope, usually the database. See the server log.                                                       |

Two more things to check when nothing above fits:

- The provider shows its own error about the redirect: the redirect URI at the
  provider is not `<public_base_url>/login/oidc/<slug>/callback`. Check
  `http.public_base_url`.
- The user signs in but is not in a mapped group: the claim is not in the ID
  token, its values are not the keys of `group_mapping`, or the Telescope group
  was deleted after the server started.

Behind a reverse proxy, see
[Running behind a reverse proxy](/howto/reverse-proxy) for the settings that
the callback needs.
