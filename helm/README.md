# Telescope Helm chart

A Helm chart for [Telescope](https://iamtelescope.net/), an open-source log
explorer with access control, guardrails and audit.

## Configuration

`config.*` carries every key of the server's config file, with the server's
defaults except `http.shutdown_delay` (`10s` here, `0` in the server). The chart passes only the keys it lists, and `values.schema.json`
refuses any key it does not know, anywhere in the values: a typo fails
`helm install`, `upgrade` and `template` instead of being dropped. Blocks
handed to Kubernetes as they are (`resources`, `podSecurityContext`,
`securityContext`, `ops.serviceMonitor.labels`) and `global` stay open. `grpc.tls.secretName` mounts a
`kubernetes.io/tls` Secret for TLS on the gRPC port.

## HTTPS

Behind a TLS-terminating ingress, set `config.http.public_base_url` to the
`https://` address users open. Its scheme is what puts the `Secure` flag on the
session and CSRF cookies; left empty, they go out without it. The old
`config.http.cookie_secure` value is gone, and rendering a chart that still
sets it fails with a message saying so.

## Pod security

By default the pod runs as uid/gid 10001 with `runAsNonRoot`, the
`RuntimeDefault` seccomp profile, no capabilities, no privilege escalation, a
read-only root filesystem with an `emptyDir` at `/tmp`, and no mounted service
account token (`inCluster.enabled` adds one, with read rights on pods and
their logs). `podSecurityContext` and `securityContext` in `values.yaml`
override them; see
https://docs.iamtelescope.net/setup/kubernetes/ for when that is needed.

NetworkPolicy and pinning the image by digest are left to the operator.
