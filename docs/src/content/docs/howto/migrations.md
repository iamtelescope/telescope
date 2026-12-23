---
title: Database migrations
description: How to run database migrations when upgrading Telescope
---

Telescope keeps its schema in PostgreSQL and applies it with
[goose](https://github.com/pressly/goose) SQL migrations built into the binary.
When a release carries a **"Migration required"** note in the
[changelog](/changelog), apply the pending migrations after updating.

Migrations are never applied by the server on start-up. That is deliberate: a
deployment with more than one replica would have them racing to migrate the same
database, so applying the schema is its own step that runs once.

A migration that adds a column to a table in use waits up to 10 seconds for
its lock and then fails without changing anything, so that it does not block
the running servers. Run `telescope migrate up` again.

## Commands

```sh
# What has been applied, and what has not
telescope migrate status

# Apply everything pending
telescope migrate up

# Roll back the most recent migration
telescope migrate down
```

All three read the same configuration as the server, through
`TELESCOPE_CONFIG_FILE`. They therefore need `TELESCOPE_DB_PASSWORD` **and**
`TELESCOPE_ENCRYPTION_KEY` in the environment — the key not because migrating
encrypts anything, but because config loading is shared and refuses to start
without a valid one.

## By installation type

### Helm

No action required. The chart runs `telescope migrate up` in an init container
before Telescope starts, so migrations are applied on every deployment.

Set `initContainers.migrations.enabled: false` in your `values.yaml` to take that
over yourself.

### Docker Compose

The [quickstart](/#quickstart) compose file already has a run-once `migrate`
service, and the server waits for it to finish. After pulling a new image:

```sh
docker compose pull
docker compose up
```

### Docker

Run a one-off container with the same configuration and environment as the
server, overriding the command:

```sh
docker run --rm \
  -e TELESCOPE_CONFIG_FILE=/config.yaml \
  -e TELESCOPE_DB_PASSWORD \
  -e TELESCOPE_ENCRYPTION_KEY \
  -v /path/to/config.yaml:/config.yaml:ro \
  ghcr.io/iamtelescope/telescope:<version> \
  migrate up
```

`migrate up` replaces the image's default `serve` command; everything else stays
the same, because it is the same binary reading the same config.

## From a 0.0.x installation

There is no automated path from the 0.0.x releases, which stored their schema in
SQLite. Telescope supports PostgreSQL only, and its migration history starts from
an empty database.
