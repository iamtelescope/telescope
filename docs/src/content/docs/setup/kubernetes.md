---
title: Kubernetes with Helm
description: What the Helm chart locks down by default, and what is left to the operator.
---

The chart runs Telescope as one Deployment with a migrations init container.
Its defaults are meant for production; this page lists what they are and what
they do not cover.

## Install

The chart is an OCI artifact in the GitHub Container Registry, next to the
image. It needs Helm 3.8 or later and no `helm repo add`:

```bash
helm install telescope oci://ghcr.io/iamtelescope/charts/telescope \
  --version <version> --namespace telescope --create-namespace \
  --values values.yaml
```

A chart and the server it installs have the same version: chart `1.2.3`
installs `ghcr.io/iamtelescope/telescope:1.2.3`. To see the values of a
version:

```bash
helm show values oci://ghcr.io/iamtelescope/charts/telescope --version <version>
```

To upgrade, run `helm upgrade` with the new `--version`. The migrations init
container brings the database to the new version before the server starts.

## Configuration

Every key of the [config file](/setup/config/) has a value under `config.*`,
with the server's own default (only `http.shutdown_delay` differs: `10s`,
so the ingress stops sending traffic before a pod closes), except the listen addresses (`listenPort`,
`grpc.port`, `ops.port`), the gRPC public address (`grpc.publicUrl`,
`grpc.allowInsecurePublicUrl`), the database (`database.*`) and the secrets, which
come from the Secret named by `secretName`. The chart passes only the keys it
lists, and `values.schema.json` refuses any key it does not know, anywhere in
the values, so a typo such as `config.privcy.client_ip` or
`grpc.tls.secretname` fails `helm install` instead of being dropped. The
exceptions are the blocks handed to Kubernetes as they are - `resources`,
`podSecurityContext`, `securityContext`, the migrations container's
`resources` and `ops.serviceMonitor.labels` - which Kubernetes checks itself,
and `global`, which a parent chart may set.

To serve the gRPC API over TLS from the pod itself, put the certificate in a
`kubernetes.io/tls` Secret and set `grpc.tls.secretName`; the chart mounts it
and sets `grpc.tls.cert_file` and `key_file`. HTTP has no TLS of its own:
terminate it in front of the server.

For `telescopectl login`, set `grpc.publicUrl` to the address at which clients
reach the gRPC API, for example `https://telescope-grpc.example.com:443`. It
is `grpc.public_url` of the [config file](/setup/config#grpc).

## Pod security defaults

| Value                | Default                                                                                                           |
| -------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `podSecurityContext` | `runAsNonRoot: true`, `runAsUser: 10001`, `runAsGroup: 10001`, `fsGroup: 10001`, `seccompProfile: RuntimeDefault` |
| `securityContext`    | `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `capabilities.drop: [ALL]`                     |
| `inCluster.enabled`  | `false`: no ServiceAccount token in the pod                                                                       |

`securityContext` applies to the server and to the migrations init container
alike. Both get an `emptyDir` at `/tmp`; the rest of the root filesystem is
read-only. Helm merges an override into these blocks field by field, so
setting one field keeps the others; set a field to `null` to drop it.

Two things can need a change:

- **Kubeconfig exec plugins.** The chart switches the kubeconfig mode off
  (`config.datasources.kubernetes.kubeconfig.enabled: false`, see
  [Configuration](/setup/config#kubeconfig-mode)). If you switch it on, list
  the files a connection may read in
  `config.datasources.kubernetes.kubeconfig.allowed_paths`; the chart mounts
  none. A Kubernetes connection in kubeconfig mode whose kubeconfig runs an
  exec plugin (`aws`, `gke-gcloud-auth-plugin` and
  the like) fails if the plugin writes a cache under `$HOME`, which is
  `/opt/telescope` on the read-only root. Point the plugin's cache at `/tmp`,
  or set `securityContext.readOnlyRootFilesystem: false`. A connection in
  [cluster credentials](/ui/connection/kubernetes#cluster-credentials) mode
  runs no plugin, so it needs neither.
- **The service account token.** By default the pod has no token and no
  rights in its cluster. To read the logs of this cluster, see
  [In-cluster mode](#in-cluster-mode).

## In-cluster mode

With `inCluster.enabled: true` the chart creates a ServiceAccount for the
server, a ClusterRole bound to it and mounts its token in the pod. The role
allows only this:

| Resources            | Verbs           |
| -------------------- | --------------- |
| `pods`, `namespaces` | `list`, `watch` |
| `pods/log`           | `get`           |

Then a Kubernetes connection in
[in-cluster](/ui/connection/kubernetes#in-cluster) mode reads the logs of this
cluster with that token, and with no token to copy into Telescope. The token
is rotated by the kubelet; the server reads the file again.

:::caution[Every namespace]
The role is cluster-wide: every user who can create a Kubernetes connection,
and every user of a source on such a connection, can read the logs of every
pod in the cluster. Narrow what a source shows with its namespace and pod
selectors; the rights stay cluster-wide.
:::

With `inCluster.enabled: false` there is no ServiceAccount token in the pod,
and the in-cluster mode is refused.

For what each Kubernetes mode lets the creator of a connection do, see
[Security model](/concepts/security#kubernetes-three-modes-three-levels-of-trust).

## Replicas and updates

`replicas` is `1` by default, and one replica is the recommended setup. The
update `strategy` is `RollingUpdate` with `maxSurge: 1` and
`maxUnavailable: 0`: the new pod starts and becomes ready before the old one
stops, so the UI stays up during an update.

More replicas are safe. Each one runs the Kubernetes metadata poller, and a
lease per source in the database decides which replica collects it; a replica
whose lease ran out cannot write (see
[Two pollers, one source](/concepts/metadata-collection#two-pollers-one-source)).
They do not divide the collection evenly: one replica can hold every source.
With more than one replica, also set `podDisruptionBudget.enabled: true`.

An update ends the open log streams ([`TailLogs`](/api#following-logs)) of
the old pod with `UNAVAILABLE`. A client opens them again on a new pod from
its resume token, and no row is lost or sent twice.

An ingress or a load balancer in front of the gRPC port must let a stream
stay open: set its read timeout above `config.tail.heartbeat` (15 s), and
its longest connection time to `config.tail.max_duration` (1 hour) or more.
With ingress-nginx, for example, the annotations
`nginx.ingress.kubernetes.io/proxy-read-timeout` and
`proxy-send-timeout` set to `3600`.

## NetworkPolicy

`networkPolicy.enabled: true` adds a NetworkPolicy that limits incoming
traffic to the server pods: the HTTP and gRPC ports from the peers in
`networkPolicy.from`, and the ops port from the peers in
`networkPolicy.opsFrom`. Each is a list of NetworkPolicy `from` entries; an
empty list lets every peer in. It is off by default, and it needs a CNI that
enforces NetworkPolicy.

```yaml
networkPolicy:
  enabled: true
  from:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: ingress-nginx
  opsFrom:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: monitoring
```

Outgoing traffic is not limited: the server needs Postgres, the data
sources, the identity providers and, for MCP clients that name themselves by
an `https://` address, port 443 of their hosts (see
[Client metadata documents](/setup/config#client-metadata-documents)). A
Kubernetes connection in cluster credentials mode ignores `HTTPS_PROXY` and
the other proxy variables: allow egress to the API server itself. Limit
egress with a policy of your own if you need to.

## Resource names

The resources are named `<release>-telescope`, or only `<release>` when the
release name already contains `telescope`: `helm install telescope` gives a
Deployment named `telescope`, not `telescope-telescope`. `fullnameOverride`
sets the name outright.

## HTTPS

Behind a TLS-terminating ingress, set `config.http.public_base_url` to the
`https://` address users open. Its scheme puts the `Secure` flag on the session
and CSRF cookies; see [Running behind a reverse proxy](/howto/reverse-proxy/).

## Left to the operator

- **Egress.** The chart's [NetworkPolicy](#networkpolicy) limits only
  incoming traffic.
- **Image pinning.** `image.tag` is empty by default, which takes the chart's
  `appVersion`: a chart version installs the server it was released with.
  The chart in a checkout of the repository is not a release and installs
  `latest`. For the strictest pinning, set `image.tag` to a digest.
