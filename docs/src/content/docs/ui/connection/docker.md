---
title: Creating a Docker connection
description: Step-by-step guide for creating and configuring Docker connections
---

Learn how to create a Docker connection for accessing Docker container logs.

## Prerequisites

- Access to a Docker daemon (local or remote)
- Docker socket access or remote API endpoint
- The `global_create_connection` permission

### Step 0: Open form

Open **Connections** and click **New connection**.

### Step 1: Target

Select **Docker** in **Kind** and fill in the connection parameters:

**Address** – Docker daemon socket URL

- **Local**: `unix:///var/run/docker.sock`
- **Remote**: `tcp://<host>:<port>` (e.g., `tcp://docker-host:2375`)

:::tip[Test before saving]
Click **Test connectivity** to verify access to the Docker daemon before proceeding.
:::

### Step 2: Naming

- **Name** – Connection name (e.g., "Production Docker", "Staging Docker")
- **Slug** – The connection's address in URLs and the API
  (`/connections/<slug>`); lowercase letters, digits and hyphens, starting
  with a letter. It follows the name until you edit it, and cannot be changed
  after creation — see [Identifiers](/concepts/identifiers)
- **Description** – Optional description explaining which Docker host this connection accesses

### Step 3: Review

Review your configuration and click **Create** to save the connection.

## Best practices

1. **Use local socket** when Telescope runs on the same host as Docker
2. **Secure remote connections** with TLS when connecting to remote Docker daemons
3. **Use descriptive names** indicating which Docker host/environment
4. **Document purpose** in description field
5. **Separate connections** for different environments (prod/staging/dev)

## Security recommendations

:::caution[Docker access is host access]
Access to the Docker socket, or credentials for a Docker daemon's API, usually
amounts to full control of the daemon and of the host it runs on: whoever holds
it can start a privileged container that mounts the host's filesystem.
Telescope only calls read methods today, but the access belongs to the whole
Telescope process, so a compromise of the process is a compromise of every host
it has a Docker connection to. Where that is too much, put a proxy in front of
the daemon that allows only what Telescope uses - `GET` on the versioned
container list and container logs endpoints, plus `HEAD` and `GET` on `/_ping`,
which the Docker client calls first to settle the API version. The proxy must
pass the daemon's `API-Version` response header through, since that is what
the client reads the version from. Or point Telescope at a separate daemon.
:::

- For remote connections, use TLS and client certificates
- Use separate connections for different environments

## Troubleshooting

**Connection test fails:**

- Verify Docker daemon is running
- Check socket path is correct for local connections
- For remote connections, verify host and port are accessible
- Ensure Telescope has permission to access Docker socket
- Check firewall rules for remote connections

**Permission denied:**

- Add Telescope user to `docker` group for local socket access. Membership of
  `docker` is root-equivalent on that host; see
  [Security recommendations](#security-recommendations)
- Verify socket permissions (`/var/run/docker.sock`)

## Related documentation

- [Docker connection concept](/concepts/connection#docker-connection) – Technical details
- [Creating a Docker source](/ui/source/docker) – Next step after connection
- [Connection permissions](/ui/connection#connection-permissions) – Managing access
