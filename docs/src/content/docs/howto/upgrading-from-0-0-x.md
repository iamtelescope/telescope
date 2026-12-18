---
title: Upgrading from 0.0.x
description: What is different in Telescope 1.0 for an installation of 0.0.x, and how to move to it.
---

Telescope 1.0 is a new program: a Go server with a React interface, where 0.0.x
was a Python server with a Vue interface. It does not read the database or the
config file of 0.0.x. An upgrade is a new installation next to the old one,
set up again.

## How to move

1. Install 1.0 with an empty PostgreSQL database:
   [Quickstart](/#quickstart) for a trial, [Setup](/setup) and
   [Kubernetes with Helm](/setup/kubernetes) for production.
2. Write a new [config file](/setup/config). Do not edit the old one.
3. Generate an encryption key with `telescope secrets generate-key` and give it
   as `TELESCOPE_ENCRYPTION_KEY`. Back it up: without it the stored credentials
   cannot be read.
4. Run `telescope migrate up`, start the server, and create the first account
   at `/signup`. It becomes the administrator.
5. Create the connections, sources, groups and role bindings again, in the
   interface, through the [gRPC API](/api) or through [MCP](/concepts/mcp-tools).
6. Issue new API tokens and put them where the old ones were used.
7. Switch the users over and stop the old installation.

There is no tool that copies a 0.0.x database. The data model changed in too
many places for a copy to be right: identifiers, roles, the place of secrets,
the scope of a Kubernetes source.

## What is different

### Installation

- **PostgreSQL is the only database.** SQLite is not supported.
- **One binary.** The image has one executable with the interface inside. There
  is no separate web server, worker pool or static files step.
- **Migrations are a command.** The server does not apply them at start. Run
  `telescope migrate up`; the Helm chart does it in an init container. See
  [Database migrations](/howto/migrations).
- **Probes** are `/healthz` and `/readyz`, where they were `/health` and
  `/readiness`.
- **Metrics** are on a port of their own, `ops.addr`, and not on the main HTTP
  port. With no `ops.addr` there are no metrics. See
  [Monitoring](/setup/monitoring).

### Config file

- **The format is new.** The sections of the old web stack are gone. See
  [Config file options](/setup/config).
- **An unknown key stops the start.** The server checks the file against a
  schema and names each problem with its key.
- **`TELESCOPE_ENCRYPTION_KEY` is required.** The server, `telescope migrate`
  and `telescope user` do not start without a valid key.
- **`TELESCOPE_DB_PASSWORD`** gives the database password; it is not in the
  file.
- **Okta is one of the OIDC providers.** `auth.providers.okta` is replaced by
  an entry in `auth.providers.oidc`, with `issuer_url` in place of
  `provider_url`. Its users are known as `oidc:<slug>`. See
  [Sign in with an OIDC provider](/howto/oidc).
- **`default_group` is a group slug**, not a group name. The group is created
  when the server starts.
- **Behind HTTPS or on another port, set `http.public_base_url`** to the exact
  address in the browser. Requests that change things are accepted only from
  that origin: scheme, host and port. See [CSRF](/concepts/auth#csrf).

### Helm chart

- The chart is at `oci://ghcr.io/iamtelescope/charts/telescope`, with the
  version of the server.
- The Secret named in `secretName` must hold `TELESCOPE_ENCRYPTION_KEY` next to
  `TELESCOPE_DB_PASSWORD`.
- The chart accepts only the values it knows: a typo stops `helm install`.
- A release whose name contains `telescope` names its resources after the
  release alone: `helm install telescope` gives `telescope`, not
  `telescope-telescope`.
- The pod has no ServiceAccount token unless `inCluster.enabled` is set, and
  the kubeconfig mode of Kubernetes connections is off by default. See
  [Kubernetes with Helm](/setup/kubernetes).

### Identifiers and access

- **Slugs.** Sources, connections, groups, service accounts and API tokens are
  addressed by a slug: 1 to 63 lowercase letters, digits and hyphens, with a
  letter first. A slug of 0.0.x with capitals or underscores needs a new name.
  A slug never changes; the name beside it does. See
  [Identifiers](/concepts/identifiers).
- **No superuser.** Admin rights are a role binding: the first account joins
  the `admins` group, which holds the global `tlsc-admin` role. If every admin
  loses access, `telescope user grant-admin <username>` on the server host
  gives it back. See [First user](/concepts/auth#first-user).
- **Built-in roles have new names**, with the prefix `tlsc-` and hyphens:
  `owner` is `tlsc-owner`, `raw_query_user` is `tlsc-raw-query-user`. You can
  also make roles of your own. See [Roles and permissions](/concepts/roles).
- **Nobody gives more than they hold.** To grant or revoke a role you need
  every permission that the role gives.
- **A source that you can see but not query** answers "Insufficient
  permissions". One that you cannot see answers "not found".

### Connections

- **Credentials are encrypted and never returned.** Passwords, client keys and
  kubeconfigs are stored encrypted. No role and no API reads their values; the
  form shows only whether each is set.
- **A new address needs the secrets again.** To change the host, port or TLS
  settings of a ClickHouse or StarRocks connection, give its password and
  client key in the same change. See [Connections](/concepts/connection).
- **The kind of a connection cannot change.**
- **Kubernetes connections have an auth mode**: cluster credentials, a
  kubeconfig, or the cluster the server runs in. See
  [Creating a Kubernetes connection](/ui/connection/kubernetes).

### Kubernetes sources

- **One scope panel** replaces the lists of contexts, namespaces, workloads
  and containers. A scope entry is a whole path,
  `context:namespace:workload:container`, and `*` matches what appears later.
- **Metadata is collected in the background**, and a source is not ready until
  its first collection ends. See
  [Metadata collection](/concepts/metadata-collection).
- **`pods_flyql_filter` is `containers_flyql_filter`.**
- **Max streams**: a query that would read more than 50 containers (the
  default of a source) is refused before it starts.

### Queries

- **The end of a time range is not included.** A query reads `[from, to)`.
- **A query is checked before it runs.** An unknown column, a regular
  expression that does not compile or a bare word as a value
  (`level = error`; write `level = 'error'`) is refused with its place in the
  query.
- **A histogram has at most 1000 groups.** The rows of the other values are in
  one series, "Others". A group column must have **Group by** set on the
  source.
- **An array index starts at 0** in a group column, as everywhere else:
  `tags.0` is the first element.
- **A ClickHouse user with `readonly=1` cannot be used.** Telescope sends
  settings with each query, which such a user may not change.

### API

- **`/api/v1` is removed.** The public API is [gRPC](/api), on its own port
  (`grpc.addr`, default `:9900`), with `authorization: Bearer tlsc_…`.
- **API tokens of 0.0.x do not work.** A token is `tlsc_` and 40 hexadecimal
  characters, can be limited to named objects and permissions, and expires
  after 90 days unless you set another time.
- **`/ui/v1` is the API of the web interface only.** It takes a browser
  session, its paths changed, and it has no compatibility promise. Do not
  build on it.

## Why the rewrite

Most of the code in this project is now written with a model in the loop, and
that changes what a language is worth. The value of a compiler went up sharply:
it is a check that runs in seconds, covers the whole program, and rejects the
plausible-looking mistakes that are exactly what generated code produces —
a renamed field, a nil that cannot be nil, a branch that returns the wrong
shape. In Python those become runtime errors, which means they become production
errors, found by a user rather than by a build. Go gives back a compile, `go
vet` and a full test run in about the time it takes to read the diff.

The rest of it is the ordinary Go argument, which happens to fit this program
well. Telescope's hard part is fan-out: a Kubernetes query opens one connection
per container and merges the results under a deadline. That is what goroutines
are for, and it was what the Python server was worst at. Shipping is a single
binary with no interpreter, no virtualenv and no worker pool to size: the
runtime image is a slim Debian with one executable copied into it, and there is
nothing to install or compile when a container starts.

The frontend moved for the same compiler reason, in its TypeScript form: the
whole UI is typed against the server's response shapes, so an API change breaks
the build rather than a page. The specific push away from PrimeVue was
licensing. From version 5 PrimeVue is no longer open source: it left the MIT
license for the commercial
[PrimeUI License](https://primeui.dev/nextchapter), which is free only below a
size limit and needs a license key. The versions before 5 stay under MIT, but a
library whose new versions an open source project cannot count on is not a base
to build on. Gravity UI is MIT, whole, with no tiers to keep track of, and it
ships the components a log tool actually needs — a real data table, a proper
theme system — instead of leaving them to be hand-rolled.

None of this is a criticism of anyone still on those stacks. It is a statement
about what this project needs in 2026: a fast total check on every change, and a
dependency list with no lawyers in it.
