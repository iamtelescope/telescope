---
title: Creating a ClickHouse connection
description: Step-by-step guide for creating and configuring ClickHouse connections
---

Learn how to create a ClickHouse connection for accessing ClickHouse databases.

## Prerequisites

- Access to a ClickHouse server with HTTP(S) port enabled
- Database credentials (username and password)
- The `global_create_connection` permission

:::caution[Protocol requirement]
Telescope connects to ClickHouse over HTTP(S) only. The native protocol is not supported.
:::

### Step 0: Open form

Open **Connections** and click **New connection**.

### Step 1: Target

Select **ClickHouse** in **Kind** and fill in the connection parameters:

**Basic parameters:**

- **Host** – ClickHouse server host (e.g., `localhost` or `clickhouse.prod.com`)
- **Port** – HTTP(S) port. The form starts with `8123`, the usual HTTP port.
  The usual HTTPS port is `8443`: the form does not change the port when you
  turn **HTTPS** on, so enter it yourself. The port of the native protocol
  (`9000`) does not work
- **User** – Username for authentication (the form starts with `default`)
- **Password** – Password for authentication

**HTTPS/TLS configuration:**

- **HTTPS** – Toggle to use HTTPS instead of plain HTTP. Everything below
  describes the TLS handshake, so turning it off closes and disables the
  advanced panel rather than leaving fields that mean nothing.
- **Advanced TLS** – Toggle to show the rest:
  - **Verify certificate** – Whether to validate the server certificate
    (recommended for production; on by default)
  - **CA certificate** – CA certificate content for certificate verification
  - **Client certificate** – Client certificate content for mutual TLS authentication
  - **Client certificate key** – Client certificate private key content
  - **Server host name** – SNI hostname for the TLS handshake (useful when connecting through SSH tunnels)

:::caution[Turning off Verify certificate]
With verification off, Telescope no longer checks that it is talking to the
real server. An active attacker on the network path can stand in for the
endpoint: read the query results, see the authentication exchange and change
the responses. How much of the password itself is exposed depends on the
protocol and the authentication method, but the exchange goes to the wrong
party either way. It is not a fix for a certificate Telescope does not trust:
paste the issuing CA into **CA certificate** instead.
:::

:::tip[Test before saving]
Click **Test connectivity** to verify your connection parameters before
proceeding. The result appears as a green **Connection succeeded** or a red
**Connection failed** with the reason.
:::

### Step 2: Naming

- **Name** – Connection name (e.g., "Production ClickHouse", "Staging ClickHouse")
- **Slug** – The connection's address in URLs and the API
  (`/connections/<slug>`); lowercase letters, digits and hyphens, starting
  with a letter. It follows the name until you edit it, and cannot be changed
  after creation — see [Identifiers](/concepts/identifiers)
- **Description** – Optional description explaining the connection's purpose or environment

### Step 3: Review

Review your configuration and click **Create** to save the connection.

## Best practices

1. **Always enable HTTPS** for production connections
2. **Leave Verify certificate on** in production
3. **Test connectivity** before saving to catch configuration errors early
4. **Use descriptive names** indicating environment (e.g., "Production ClickHouse")
5. **Document purpose** in description field for team clarity

## Security recommendations

- Give the database user read-only access, and only to the tables that
  Telescope must read. See
  [Security notes](/concepts/source#security-notes)
- Use separate connections for different environments
- Consider using client certificates (mutual TLS) for enhanced security
- Use HTTPS for all production connections

## Troubleshooting

**Connection test fails:**

- Verify host and port are correct
- Ensure ClickHouse HTTP interface is enabled
- Check firewall rules allow access to HTTP(S) port
- Verify credentials are correct
- For HTTPS connections, check certificate content

**The port of the native protocol:**

- Telescope does not use the native protocol (port 9000)
- Use the HTTP port (usually 8123) or the HTTPS port (usually 8443)

## Related documentation

- [ClickHouse connection concept](/concepts/connection#clickhouse-connection) – Technical details
- [Creating a ClickHouse source](/ui/source/clickhouse) – Next step after connection
- [Connection permissions](/ui/connection#connection-permissions) – Managing access
