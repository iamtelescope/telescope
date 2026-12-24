---
title: Creating a Kubernetes connection
description: Step-by-step guide for creating and configuring Kubernetes connections
---

Learn how to create a Kubernetes connection for accessing Kubernetes cluster logs.

## Prerequisites

- Access to a Kubernetes cluster
- The `global_create_connection` permission

### Step 0: Open form

Open **Connections** and click **New connection**.

### Step 1: Target

Select **Kubernetes** in **Kind**, then choose the **Auth mode**.

#### Cluster credentials

One connection reaches one cluster, with fields of its own:

- **Server** – The address of the API server, for example
  `https://api.example.com:6443`. Only `https` is accepted.
- **CA certificate** – Optional. The CA certificate (PEM) that signed the
  server certificate. Leave it empty to trust the system roots. The server
  certificate is always checked; this mode cannot turn the check off.
- **TLS server name** – Optional. The name in the server certificate, when it
  differs from the host in **Server**.
- **Sign in with** – A **Token** (a bearer token, for example of a
  ServiceAccount), or a **Client certificate** (PEM) with its **Client
  certificate key**. Use one of the two, not both.

Telescope builds the client from these fields only. It follows no redirect from
the API server, uses no proxy from the environment, and runs no credential
plugin.

There is no context filter in this mode: the connection has one context, named
after the host in **Server**. This name is in the `context` column of the logs.

:::caution[A new address needs the token again]
If you change **Server**, **CA certificate** or **TLS server name** on a saved
connection, the stored token or key is not sent to the new address. Enter it
again before you save or test. Only the holders of the `retarget` permission
can move the connection with its stored secrets — see
[Connection](/concepts/connection#a-new-destination-needs-the-secrets-again).
:::

#### Kubeconfig

Every cluster in a kubeconfig. Under **Kubeconfig from**, choose one:

- **Pasted content** – The kubeconfig file content (YAML). It is stored
  encrypted, like a password.
- **File on the server** – The path to a kubeconfig file the Telescope server
  can read, for example `~/.kube/config`. The path must match one of the masks
  in the server config; the form lists them under the field. **Use default
  kubeconfig** fills in the first of them that is a plain path; when all of them
  are masks, there is no such button. Symlinks and `..`
  are resolved before the check. Choosing a path on a saved connection deletes
  its stored content when you save. The form offers this choice only when the
  server config allows at least one path.

Telescope uses the kubeconfig as it is, with every context, proxy and
credential plugin in it.

:::danger[A kubeconfig is trusted in full]
Whoever creates or edits a connection in this mode acts as the Telescope
server: a kubeconfig can run commands on the server (credential plugins), read
its files and use its proxy. Use **Cluster credentials** when you do not need
this. The server config can switch this mode off — see
[Configuration](/setup/config#kubeconfig-mode). Then the form does not offer
it, and a saved connection in it shows that it does not work.
:::

**Optional settings:**

- **Context FlyQL filter** – Filter which contexts from your kubeconfig should be available
  - Use FlyQL expressions to filter contexts by name (e.g., `name ~ "prod.*"` to include only production contexts)
  - Leave empty to include all contexts from the kubeconfig

:::note[When to use Context FlyQL filter]
This filter is most useful when using a file path for kubeconfig, as the file might be updated in the future and you want to filter only desired contexts. For YAML-based config, it makes less sense since you can control which contexts are included in the YAML directly.
:::

**Show contexts** lists every context of the kubeconfig beside the form. It reads
the kubeconfig and applies the filter, and asks no cluster:

- The contexts that the filter leaves out are dimmed. The heading counts the ones
  that match, and follows the filter as you type it.
- The search looks in the name, cluster, user and namespace. Several words must
  all be found. It only narrows the table and does not change the filter.
- The icons **Include** and **Exclude** in a row add a chip with the context under
  the filter; the second click removes it. The chips narrow the filter: a context
  is kept when the filter matches it, it is one of the included ones (when there
  are any), and it is not excluded. All of it is saved as one filter,
  `(filter) and name in [...] and name not in [...]`.
- **Test** in a row asks that one cluster. **Test all matched** asks every cluster
  that the filter keeps, a few at a time, after a confirmation; **Cancel** stops
  it. A cluster that does not answer takes up to 30 seconds.

The review step says how many contexts match, with their names, or **not checked**
when you did not look at them.

#### In-cluster

The cluster the Telescope server runs in. There are no fields: Telescope uses
the ServiceAccount token and CA mounted in its own pod, and reads the token
file again when the kubelet rotates it. It follows no redirect, uses no proxy
and runs no credential plugin. The connection has one context, named
`in-cluster`.

The form offers this mode only when the server runs in a pod with a mounted
token: in the Helm chart, set `inCluster.enabled` — see
[Kubernetes with Helm](/setup/kubernetes#in-cluster-mode). A saved connection
in this mode on a server without the token shows that it does not work.

:::caution[The rights of the server]
The connection reads with the rights of the server's ServiceAccount: with the
chart, the logs of every pod in every namespace. Everyone who can use the
connection, or create a source on it, can read them.
:::

#### Every mode

- **Max concurrent requests** – Control parallelism when fetching logs from multiple pods (default: 20)
  - This limit applies per-context
  - Higher values provide faster results but increase cluster API load

A change of auth mode on a saved connection needs the secret of the new mode.
When you save, the stored secrets of the old mode are deleted.

:::tip[Test before saving]
Click **Test connectivity** to verify access. In **Kubeconfig** mode, use **Show
contexts** and its tests instead.
:::

### Step 2: Naming

- **Name** – Connection name (e.g., "Production K8s", "Staging Kubernetes")
- **Slug** – The connection's address in URLs and the API
  (`/connections/<slug>`); lowercase letters, digits and hyphens, starting
  with a letter. It follows the name until you edit it, and cannot be changed
  after creation — see [Identifiers](/concepts/identifiers)
- **Description** – Optional description explaining which clusters this connection accesses

### Step 3: Review

Review your configuration and click **Create** to save the connection.

## Best practices

1. **Filter contexts** with FlyQL when file contains multiple environments
2. **Tune concurrency** based on cluster size and API capacity
3. **Use descriptive names** indicating which cluster/environment

## Security recommendations

- Use separate connections for different environments (prod/staging/dev)
- Ensure kubeconfig has minimal required permissions (read-only access to pods/logs)

## Troubleshooting

**Connection test fails:**

- With cluster credentials: check that the CA certificate signed the server
  certificate, or set **TLS server name** to the name in it. An answer with a
  redirect is an error in this mode, not something to follow
- Verify kubeconfig is valid YAML
- Ensure contexts have necessary credentials
- Check cluster API is accessible from Telescope
- Verify RBAC permissions allow listing pods and reading logs

**The path is outside the allowed paths:**

- The path, or the file a symlink in it points to, matches no mask in
  `datasources.kubernetes.kubeconfig.allowed_paths`. Use a path the error
  lists, or ask the operator to add a mask

**No contexts available:**

- Check Context FlyQL filter isn't too restrictive
- Verify kubeconfig contains valid contexts
- Ensure contexts have active clusters configured

## Related documentation

- [Kubernetes connection concept](/concepts/connection#kubernetes-connection) – Technical details
- [Creating a Kubernetes source](/ui/source/kubernetes) – Next step after connection
- [Kubernetes setup guide](/howto/kubernetes) – Complete setup walkthrough
- [Connection permissions](/ui/connection#connection-permissions) – Managing access
