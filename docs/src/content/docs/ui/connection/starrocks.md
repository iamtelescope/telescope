---
title: Creating a StarRocks connection
description: Step-by-step guide for creating and configuring StarRocks connections
---

Learn how to create a StarRocks connection for accessing StarRocks databases.

## Prerequisites

- Access to a StarRocks cluster with MySQL protocol port enabled
- Database credentials (username and password)
- The `global_create_connection` permission

:::note[Protocol]
StarRocks uses the MySQL wire protocol for client connections. Telescope connects to StarRocks using the standard MySQL connector.
:::

### Step 0: Open form

Open **Connections** and click **New connection**.

### Step 1: Target

Select **StarRocks** in **Kind** and fill in the connection parameters:

**Basic parameters:**

- **Host** – StarRocks FE (Frontend) server host (e.g., `localhost` or `starrocks-fe.prod.com`)
- **Port** – MySQL protocol port (the form starts with `9030`)
- **User** – Username for authentication. The form starts with `default`;
  replace it with your StarRocks user, for example `root`
- **Password** – Password for authentication

**TLS configuration:**

StarRocks shares the connection form with ClickHouse, so the toggle that turns
TLS on is labelled **HTTPS** even though this connection speaks the MySQL
protocol.

- **HTTPS** – Toggle to use a TLS-encrypted connection. Everything below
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

- **Name** – Connection name (e.g., "Production StarRocks", "Staging StarRocks")
- **Slug** – The connection's address in URLs and the API
  (`/connections/<slug>`); lowercase letters, digits and hyphens, starting
  with a letter. It follows the name until you edit it, and cannot be changed
  after creation — see [Identifiers](/concepts/identifiers)
- **Description** – Optional description explaining the connection's purpose or environment

### Step 3: Review

Review your configuration and click **Create** to save the connection.

## Best practices

1. **Enable HTTPS** for production connections
2. **Leave Verify certificate on** in production
3. **Test connectivity** before saving to catch configuration errors early
4. **Use descriptive names** indicating environment (e.g., "Production StarRocks")
5. **Document purpose** in description field for team clarity

## Security recommendations

- Give the database user read-only access, and only to the tables that
  Telescope must read. See
  [Security notes](/concepts/source#security-notes)
- Use separate connections for different environments
- Consider using client certificates (mutual TLS) for enhanced security
- Enable TLS for all production connections

## Troubleshooting

**Connection test fails:**

- Verify host and port are correct (default MySQL protocol port is `9030`)
- Ensure StarRocks FE node is running and accepting MySQL protocol connections
- Check firewall rules allow access to the MySQL protocol port
- Verify credentials are correct
- For TLS connections, check certificate content

## Related documentation

- [StarRocks connection concept](/concepts/connection#starrocks-connection) – Technical details
- [Creating a StarRocks source](/ui/source/starrocks) – Next step after connection
- [Connection permissions](/ui/connection#connection-permissions) – Managing access
