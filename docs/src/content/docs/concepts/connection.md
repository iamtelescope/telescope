---
title: Connection
description: Understand how Connections work in Telescope and how they're used by Sources
---

A **Connection** is an object that defines connection parameters for an external data source, such as a database or container runtime. Connections are separate, reusable entities that can be shared across multiple sources.

## Overview

Connections store the technical details needed to connect to external systems:

- **Host and port information**
- **Authentication credentials**
- **SSL/TLS configuration**
- **Protocol-specific settings**

By separating connections from sources, Telescope enables:

- **Reusability**: One connection can be used by multiple sources
- **Security**: Connection credentials are managed independently
- **Flexibility**: Update connection details without modifying sources
- **Access Control**: Fine-grained permissions on who can use or manage connections

## Connection vs Source

| Aspect          | Connection                        | Source                               |
| --------------- | --------------------------------- | ------------------------------------ |
| **Purpose**     | Technical connectivity            | Data structure and access            |
| **Contains**    | Host, credentials, SSL config     | Database/table, columns, time column |
| **Reusability** | Can be shared by multiple sources | References one connection            |
| **RBAC**        | Independent permission model      | Independent permission model         |

## Supported Connection Kinds

### ClickHouse Connection

:::warning
Telescope connects to ClickHouse over HTTP(S) only. The native protocol is not supported.
:::

ClickHouse connections use [clickhouse-go](https://github.com/ClickHouse/clickhouse-go) over the HTTP(S) protocol.

**Parameters:**

- **`host`** – ClickHouse server host (e.g., `localhost`)
- **`port`** – HTTP(S) port, usually `8123` for HTTP and `8443` for HTTPS. The
  server has no default; the UI form starts with `8123`
- **`user`** – Username for authentication (the UI form starts with `default`)
- **`password`** – Password for authentication
- **`ssl`** – Enable HTTPS connection

**SSL Options** (when SSL is enabled):

- **`verify`** – Whether to validate the server certificate (default: true)
- **`ca_cert`** – CA certificate, pasted in PEM form
- **`client_cert`** – Client certificate for mTLS, in PEM form
- **`client_cert_key`** – Client certificate key (stored encrypted, like the password)
- **`server_host_name`** – SNI hostname to present, when it differs from `host`

### StarRocks Connection

StarRocks connections speak the MySQL wire protocol, via [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql).

**Parameters:**

- **`host`** – StarRocks FE server host (e.g., `localhost`)
- **`port`** – MySQL protocol port, usually `9030` (the UI form starts with it)
- **`user`** – Username for authentication, for example `root`
- **`password`** – Password for authentication
- **`ssl`** – Enable TLS connection

**TLS Options** (when TLS is enabled):

- **`verify`** – Whether to validate the server certificate (default: true)
- **`ca_cert`** – CA certificate, pasted in PEM form
- **`client_cert`** – Client certificate for mTLS, in PEM form
- **`client_cert_key`** – Client certificate key (stored encrypted, like the password)
- **`server_host_name`** – SNI hostname to present, when it differs from `host`

### Docker Connection

Docker connections enable log streaming from Docker containers.

**Parameters:**

- **`address`** – Docker daemon socket URL
  - Local: `unix:///var/run/docker.sock`
  - Remote: `tcp://<host>:<port>`

### Kubernetes Connection

Kubernetes connections enable log querying from pods and containers via the Kubernetes API.

A Kubernetes connection has one auth mode, `auth_mode`. Each mode has its own
fields and secrets; the fields and secrets of the other mode are refused.

**Cluster credentials** (`auth_mode: credentials`) – one cluster:

- **`server`** – Address of the API server, `https://host[:port][/path]`. Only
  `https`.
- **`ca_data`** – CA certificate (PEM). Empty: the system roots. The server
  certificate is always checked.
- **`tls_server_name`** – Name to check the certificate against, when it
  differs from the host in `server`
- **`token`** – Bearer token (secret), or
- **`client_cert_data`** and **`client_key_data`** – Client certificate (PEM)
  and its key (secret). A token and a client certificate do not go together.

The client is built from these fields only: it follows no redirect, uses no
proxy from the environment (`HTTPS_PROXY` and the like) and runs no credential
plugin. The connection has one context, named after the host in `server`.

**Kubeconfig** (`auth_mode: kubeconfig`) – every cluster in a kubeconfig. One
of the two:

- **`kubeconfig`** – The kubeconfig content (secret), or
- **`kubeconfig_path`** – A path to a kubeconfig file on the Telescope server,
  absolute or starting with `~/` (the home of the server process). It must
  match a mask in `datasources.kubernetes.kubeconfig.allowed_paths`; symlinks,
  `..` and `~` are resolved first, and the file read is the one that matched.
  A path on a saved connection deletes its stored content.
- **`context_filter`** – FlyQL expression to filter available contexts
  - Example: `name ~ "prod.*"` to include only production contexts
  - Leave empty to include all contexts from the kubeconfig

The kubeconfig is used as it is, with its proxies and credential plugins. That
is full trust: whoever creates or edits such a connection runs commands and
reads files as the server process. The server config can switch this mode off
(`datasources.kubernetes.kubeconfig.enabled`, off in the Helm chart): then the
form does not offer it, the API refuses it, and a connection already in it
fails with that reason — see [Configuration](/setup/config#kubeconfig-mode).

**In-cluster** (`auth_mode: in_cluster`) – the cluster the Telescope server
runs in. There are no fields and no secrets. The client takes the address from
`KUBERNETES_SERVICE_HOST` and `KUBERNETES_SERVICE_PORT`, and the token and CA
from the ServiceAccount files mounted in the pod; it reads the token file again
when the kubelet rotates it. It follows no redirect, uses no proxy and runs no
credential plugin. The connection has one context, `in-cluster`, and the rights
of the ServiceAccount of the server pod — in the Helm chart, every namespace
(`inCluster.enabled`, see [Kubernetes with Helm](/setup/kubernetes#in-cluster-mode)).
When the server does not run in a pod with a mounted token, this mode is
refused, and a connection already in it fails with that reason.

**Every mode:**

- **`max_concurrent_requests`** – Maximum number of concurrent API requests per context (default: 20)
  - Controls parallelism when fetching logs from multiple pods
  - Each context will have at most N parallel requests

A change of auth mode needs the secrets of the new mode in the same request.
The stored secrets and the fields of the old mode are deleted.

The context filter does more than hide contexts from the UI: it decides which
clusters the background collector watches for every source built on this
connection. Narrowing it stops those watchers, and widening it starts new ones
that begin cold. Editing the kubeconfig or the filter discards the metadata
already collected for each affected source and re-lists it from scratch, so
expect those sources to report themselves not ready for a few seconds after the
change — see [Metadata collection](/concepts/metadata-collection).

## Credentials and secrets

Credentials are not stored alongside the rest of a connection's configuration.
Each connection has two parts: **data**, which is readable configuration, and
**secrets**, which is an encrypted blob. They are written separately, read
separately, and only ever brought together in memory, immediately before a
client to the external system is built.

### Which fields are secret

| Kind                   | Secret                        | Readable                                                                                           |
| ---------------------- | ----------------------------- | -------------------------------------------------------------------------------------------------- |
| ClickHouse, StarRocks  | `password`, `client_cert_key` | `host`, `port`, `user`, `ssl`, `verify`, `ca_cert`, `client_cert`, `server_host_name`              |
| Kubernetes, cluster    | `token`, `client_key_data`    | `auth_mode`, `server`, `ca_data`, `tls_server_name`, `client_cert_data`, `max_concurrent_requests` |
| Kubernetes, kubeconfig | `kubeconfig`                  | `auth_mode`, `kubeconfig_path`, `context_filter`, `max_concurrent_requests`                        |
| Kubernetes, in-cluster | —                             | `auth_mode`, `max_concurrent_requests`                                                             |
| Docker                 | —                             | `address`                                                                                          |

`ca_cert` and `client_cert` are deliberately **not** secret: they are public
certificates, and hiding them would make a TLS problem undiagnosable from the
UI. Only the private key is.

The split is a separate column rather than a redaction list, and that is the
point. A redaction list rots — add a datasource field, forget to add it to the
list, and it silently starts appearing in API responses. With a separate bag,
forgetting to classify a field means it does not work, rather than that it does
not hide.

### Reading: presence, never values

No API returns a secret's value, and no hash of it either: a hash would let
anyone who can read the connection test guesses of a weak password offline.
`/ui/v1` returns a `secrets` object alongside `data`, with one entry per secret
key:

```json
{
  "data": {
    "host": "clickhouse.internal",
    "port": 8443,
    "user": "telescope",
    "ssl": true
  },
  "secrets": {
    "password": {
      "set": true,
      "revision": "9f86d081884c7d659a2feaa0c55ad015",
      "changed_at": "2026-12-21T10:00:00Z"
    },
    "client_cert_key": { "set": false }
  }
}
```

There is a third state. If the column cannot be decrypted — the wrong key, a
corrupt row — the entry reports `unreadable` instead:

```json
{ "password": { "set": false, "unreadable": true } }
```

A set secret carries a `revision` and the time it last changed. The revision is
an opaque random string, not derived from the value. It changes when a new
value is written and stays when the same value is sent again, so a tool such as
Terraform can tell that somebody changed a secret outside of it without ever
seeing the secret. A secret written before revisions existed has the revision
`0` and no time until it is next written.

Presence is derived without decrypting anything, which is why a connection
holding an unreadable secret stays inspectable and repairable through the UI
rather than only deletable.

### Writing: absent, value, or null

On update, each secret key is treated independently:

| The request sends           | Result                       |
| --------------------------- | ---------------------------- |
| the key **absent**          | the stored value is kept     |
| the key with a **value**    | the stored value is replaced |
| the key as **null** or `""` | the stored value is cleared  |

A secret sent inside `data` is a validation error, not a silently ignored
field:

```
password is a secret and must be sent in secrets, not in data
```

In the UI form an empty input keeps the stored value. To clear a secret, use
the **Clear** button next to it.

### A new destination needs the secrets again

On ClickHouse and StarRocks the destination is `host`, `port`, `ssl`,
`verify`, `ca_cert` and `server_host_name`. When a request changes any of them,
the server does not send the stored `password` or `client_cert_key` to the new
destination: the request must bring each stored secret again, or clear it.
Otherwise it is refused, with an error on each missing secret:

```
password must be supplied again: the destination changed (host, port, ssl, verify, CA certificate or server host name)
```

On a Kubernetes connection with cluster credentials the destination is
`server`, `ca_data` and `tls_server_name`, and the secrets are `token` and
`client_key_data`. A kubeconfig names its own destinations, so the rule does not
apply to it.

The rule applies to a save and to a test of a saved connection with the
settings on screen. A change of name, description or `user` keeps the stored
secrets.

In the UI, a red alert above the fields names the changed fields and the
secrets to enter again. Its actions restore the old address or clear a secret.

Without this rule, `edit` would be the same as reading the credentials: an
editor could point the connection at a server of their own and let Telescope
sign in there with the stored password.

The `retarget` permission lifts the rule: its holder moves the connection and
the stored secrets go along. It is the same as reading them. Of the built-in
roles only `tlsc-admin` has it, as `global_retarget_connection`. Each use, for a
save or a test, writes a `connection.retarget` event to the audit log: who, the
connection, the old and the new destination, and which stored secrets went
along. The CA certificate itself is not written, only whether it changed. The
event of a save is in the `change` category; the event of a test changes
nothing, so it is `activity`.

### The kind does not change

A connection's kind is set when it is created. An update that names another
kind is refused; create a new connection instead.

### How it is encrypted

Secrets are sealed with AES-256-GCM under a per-connection data key, which is
itself wrapped by the key from the [`encryption`](/setup/config#encryption)
section of the config file. The additional authenticated data binds the
connection's id, its kind, and the list of secret keys, so a sealed blob cannot
be moved to another connection or have its key list tampered with.

Losing the encryption key makes every stored credential unrecoverable. Back it
up like a database password, and do not store it next to the database — the
database plus the key is the pair worth stealing. See
[`telescope secrets rotate`](/setup/config#encryption) for changing it.

### What this protects against

All the warnings about connections, on one page:
[Security model](/concepts/security).

Encryption at rest protects against **database-level exposure**: dumps,
backups, replicas, a leaked read-only database credential, a decommissioned
volume. In all of those the credentials are ciphertext and the key is not
present.

It does **not** protect against compromise of a running Telescope server, which
holds the key and can decrypt by definition.

Against Telescope's own users the API is write-only for secrets: no role,
including Owner, can read a stored credential back out of a response.

Read that narrowly. It stops a credential from being **read**, not from being
**used**:

- `edit` on the connection lets its holder use the stored credential at the
  destination it was saved for: a test, a change of `user`, and every query of
  every source on the connection. It does not let the holder send the
  credential to another destination: a **Test** or a save with a changed
  destination and no secrets is refused — see
  [A new destination needs the secrets again](#a-new-destination-needs-the-secrets-again).
- `retarget` does. Its holder can point `host`, `port` and `ssl` at a
  destination they control and have the server authenticate there with the
  stored password. ClickHouse speaks HTTP(S), where the credential travels in
  the request, so the receiver sees it. StarRocks speaks the MySQL protocol,
  where what the receiver gets depends on TLS and the authentication plugin,
  from the password itself to a challenge response it can attack offline.
- A kubeconfig names its own destinations, so the rule does not protect it:
  whoever edits a connection in kubeconfig mode is trusted in full.

So `retarget` amounts to holding the connection's secrets, even though no API
ever prints them. Grant it on that basis. Where the credential must be
contained rather than trusted, contain it in the database — a dedicated account
with only the reads Telescope needs is the control that still holds when the
endpoint changes.

### Testing a saved connection

`POST /ui/v1/connections/:slug/test` tests a stored connection. It requires
`edit` on the connection, and accepts an optional body carrying `data` and a partial
`secrets` object, which are merged over the stored values for the duration of
the test.

The merge is what makes **Test** meaningful while editing: the form can test the
configuration currently on screen without the browser ever holding the stored
password. Testing purely stored values would report success for a configuration
the user is not looking at.

For a connection that does not exist yet, the wizard uses
`POST /ui/v1/services/test-connection/:kind`, which requires
`global_create_connection`.

## Connection Lifecycle

1. **Creation**: Administrator or authorized user creates a connection
2. **Testing**: Connection credentials are validated
3. **Usage**: Sources reference the connection
4. **Sharing**: Connection permissions grant access to users/groups
5. **Updates**: Connection parameters can be modified
6. **Deletion**: Only possible if no sources are using it

## Connection Permissions

See [Roles and permissions](/concepts/roles) for the permissions and the
built-in roles of a connection.

## Managing Connections

- **Create**: Via UI at `/connections/-/new`
- **List**: View available connections at `/connections`
- **Edit**: Modify connection parameters at `/connections/:slug/edit`
- **Access Control**: Manage who can use the connection, on the **Access
  control** tab of its page
- **Delete**: Remove unused connections (refused if a source uses it)

## Best Practices

1. **Naming**: Use descriptive names indicating environment (e.g., "Production ClickHouse", "Staging Docker")
2. **Security**:
   - Use separate connections for different security contexts
   - Enable SSL/TLS for production connections
   - Regularly rotate credentials
3. **Reusability**: Create connections at the appropriate scope (team, project, environment)
4. **Access Control**: Grant minimum required permissions
5. **Documentation**: Use the description field to note important details

## Related Concepts

- [Source](/concepts/source) – Uses connections to access data
- [Roles and permissions](/concepts/roles) – Connection permission model
