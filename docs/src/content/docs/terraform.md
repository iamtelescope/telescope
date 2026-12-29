---
title: Terraform provider
description: 'Manage Telescope with Terraform or OpenTofu: connections, sources, access, accounts, guardrails and saved views.'
---

The Terraform provider `iamtelescope/telescope` keeps the configuration of a
Telescope server in code. It works with Terraform and OpenTofu `1.11` or
newer, and with Telescope `1.4.0` or newer. With an older Telescope, from
`1.2.0`, use version `1.0.1` of the provider. It talks to the server over the
[gRPC API](/api), like [`telescopectl`](/cli).

The full reference of every resource and data source is in the
[Terraform Registry](https://registry.terraform.io/providers/iamtelescope/telescope/latest/docs).

## What it manages

- **Connections and sources** of every kind: ClickHouse, StarRocks, Docker
  and Kubernetes, with the [row filter](/concepts/source#row-filter) of a source.
- **Access:** custom roles, groups and their members, role bindings on the
  global level, a connection, a source or a service account.
- **Accounts:** users, service accounts and their tokens, your own tokens, and
  OAuth grants (import only: a grant is made by a sign-in).
- **Guardrails** of a connection or a source, the system guardrails and
  settings, and the overrides of each.
- **Saved views.**

Data sources read the same objects, and also the server version, the identity
of the token, the databases and tables of a connection, and the roles you can
grant.

The logs, the status of a source, a test of a connection and the audit log are
not in the provider: they are for people, in the web interface and in
`telescopectl`.

## Install

```hcl
terraform {
  required_version = ">= 1.11"

  required_providers {
    telescope = {
      source  = "iamtelescope/telescope"
      version = "~> 1.0"
    }
  }
}
```

OpenTofu takes the same block and finds the provider in its own registry.

## The first token

The provider needs an API token. On a new server, get the first one from the
server binary, which works straight against the database:

```sh
telescope service-account token terraform --role tlsc-admin
```

The command makes the service account `terraform` and prints a full token. See
[The first token, from the command line](/concepts/service-accounts#the-first-token-from-the-command-line).
Give the account the narrowest role that does the job.

## Configuration

```hcl
provider "telescope" {
  server = "https://telescope.example.com"
}
```

- `server` is the web address of Telescope, the one you open in a browser.
  The provider asks the server for its gRPC address; the server must have
  [`grpc.public_url`](/setup/config#grpc) set.
- `token` is the API token. `TELESCOPE_SERVER` and `TELESCOPE_TOKEN` give the
  two when they are not in the block; a value in the block wins.
- `plaintext` allows a gRPC address without TLS. A server on `localhost` needs
  no flag.
- `managed_by` is the label the provider puts on every object it makes,
  `terraform` by default.

The provider does not read the contexts of `telescopectl`.

## Objects with a label

Every object the provider creates or takes over gets the label of
`managed_by`. The server shows it as `manager`, and every other way to change
the object warns:

- The web interface shows a banner on the page of the object and asks
  **Change anyway?** before a change or a delete. See the
  [connection](/ui/connection#managed-by-another-tool),
  [source](/ui/source#managed-by-another-tool) and
  [users](/ui/users#managed-by-another-tool) pages.
- `telescopectl` asks on a terminal; without one, it needs `--ignore-manager`.
- An MCP tool changes the object only with `ignore_manager`.

A change made another way stays until the next `terraform apply`, which makes
the object match the code again. When the provider destroys an object that
stays on the server, such as the guardrails of a source or a user, it removes
only its label. How the label works in the API is in
[Managed objects](/api#managed-objects).

To stop managing an object with Terraform and keep it, remove it from the code
and from the state, with `terraform state rm` or a `removed` block with
`destroy = false`. Then remove its label: **Remove from terraform management** on
its page, `telescopectl source unmanage SLUG`, or an MCP tool with an empty
`manager`. While the object is in the code, the next `terraform apply` puts the
label back.

## Secrets

The secrets of a connection, such as a ClickHouse password or a Kubernetes
token, are write-only arguments (`password_wo`, `token_wo`, ...). Terraform
sends them to Telescope and keeps them in no state and no plan. Take them from
an ephemeral variable or an ephemeral resource of Vault or AWS Secrets
Manager; a normal data source would keep the value in the state.

```hcl
variable "clickhouse_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "telescope_connection" "logs" {
  slug = "logs"
  name = "Logs"

  clickhouse = {
    host        = "clickhouse.internal"
    port        = 8443
    user        = "telescope"
    ssl         = true
    verify      = true
    password_wo = var.clickhouse_password
  }

  secrets_wo_version = 1
}
```

Terraform cannot see a new value of a write-only argument: increase
`secrets_wo_version` to send it. The provider sees a secret changed outside
Terraform and sends the value from the code again.

The tokens that the provider makes for Telescope itself
(`telescope_service_account_token`, `telescope_token`) and the invite codes of
new users are in the state, marked sensitive. Whoever reads the state or a
saved plan can use them: encrypt the state and limit who reads it.

## An example

```hcl
resource "telescope_source" "app" {
  slug            = "app"
  name            = "App logs"
  connection_slug = telescope_connection.logs.slug

  clickhouse = {
    database    = "logs"
    table       = "app"
    time_column = "timestamp"
    columns = {
      timestamp = { type = "DateTime64(3)" }
      message   = { type = "String" }
    }
    default_chosen_columns = ["message"]
  }
}

resource "telescope_group" "oncall" {
  slug = "oncall"
  name = "On-call"
}

resource "telescope_role_binding" "oncall_reads_app" {
  resource_kind = "source"
  resource_name = telescope_source.app.slug
  subject_kind  = "group"
  subject_name  = telescope_group.oncall.slug
  role          = "tlsc-user"
}
```

Existing objects are taken over with `terraform import`; the ID of each
resource is on its page in the registry.
