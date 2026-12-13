# [Telescope](https://iamtelescope.net/) - open-source log explorer with access control, guardrails and audit

> [!NOTE]
> **Telescope 1.0 is being prepared.** `main` holds the new version: the
> server rewritten in Go and the interface in React. It is published as a
> release candidate, and the `latest` image and
> [the documentation site](https://docs.iamtelescope.net/) still describe
> 0.0.27 until 1.0.0 is out. The previous version, with its Python server, is
> at the tag [`v0.0.27`](https://github.com/iamtelescope/telescope/tree/v0.0.27).

**Telescope** is an open-source explorer for logs in
[ClickHouse](https://github.com/ClickHouse/ClickHouse),
[StarRocks](https://github.com/StarRocks/starrocks),
[Kubernetes](https://kubernetes.io/) and [Docker](https://www.docker.com/). It
reads them where they already are. People, scripts and AI agents get one way
in, with roles, query guardrails and an audit log. Self-hosted and
MIT-licensed.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="screenshots/main_dark.png">
  <img src="screenshots/main.png" alt="The data explorer of Telescope: a query, a histogram and log records">
</picture>

:blue_book: **[Documentation](https://docs.iamtelescope.net/)** ·
:rocket: **[Live demo](https://demo.iamtelescope.net)** ·
:framed_picture: **[Screenshots](screenshots/README.md)** ·
:speech_balloon: **[Telegram](https://t.me/+CGnCz48GF8xmY2Yy)**

## Quickstart

With [Docker](https://www.docker.com/get-started) installed:

```sh
curl -O https://raw.githubusercontent.com/iamtelescope/telescope/main/deploy/quickstart/docker-compose.yaml
docker compose up
```

Then open [http://localhost:9898/signup](http://localhost:9898/signup) and
create the first account; it becomes the administrator. The file starts
PostgreSQL, applies the migrations and runs Telescope, with a fixed encryption
key and database password, so it is a trial and not a production deployment.

For production, see [Setup](https://docs.iamtelescope.net/setup/) and the
[Helm chart](https://docs.iamtelescope.net/setup/kubernetes/):

```sh
helm install telescope oci://ghcr.io/iamtelescope/charts/telescope --version <version>
```

## Three ways to work with it

- **The web interface**, for people: explore logs, set up connections and
  sources, give access.
- **The [gRPC API](https://docs.iamtelescope.net/api/)**, for automation:
  every entity and the log queries, with an API token. There is a
  [Go client](https://docs.iamtelescope.net/api/go-client/).
- **[MCP](https://docs.iamtelescope.net/setup/mcp-clients/)**, for AI agents:
  the same actions as tools, with an API key or OAuth.

## Features

### Explore

- [Data explorer](https://docs.iamtelescope.net/ui/explorer/): a table of log
  records, a histogram over time with grouping, relative and absolute time
  ranges, a detailed view of one record.
- [FlyQL](https://docs.iamtelescope.net/concepts/querying/), one query
  language for every kind of source, with completion of column names and
  values. Nested data - JSON strings, maps, arrays - is addressed the same
  way.
- [Raw SQL](https://docs.iamtelescope.net/ui/explorer/raw_query/) in a `WHERE`
  clause for ClickHouse and StarRocks, as a separate permission.
- [Saved views](https://docs.iamtelescope.net/ui/explorer/saved_views/) and
  [severity rules](https://docs.iamtelescope.net/concepts/severity-rules/).

### Connect

- [Connections](https://docs.iamtelescope.net/concepts/connection/) hold how
  to reach a system; [sources](https://docs.iamtelescope.net/concepts/source/)
  say which table, containers or pods to read and how to show their columns.
  Many sources share one connection.
- Stored credentials are encrypted. A user of a source never sees them.

### Control

- Sign-in with a local password, [GitHub](https://docs.iamtelescope.net/concepts/auth/)
  or any [OpenID Connect](https://docs.iamtelescope.net/howto/oidc/) provider,
  with the groups of the provider mapped to Telescope groups.
- [Roles](https://docs.iamtelescope.net/concepts/roles/) bound globally, to a
  connection or to a source; built-in roles and your own. There is no
  superuser: admin rights are a role binding like any other.
- [Service accounts](https://docs.iamtelescope.net/concepts/service-accounts/)
  and API tokens with their own permissions and expiry.
- [Guardrails](https://docs.iamtelescope.net/concepts/guardrails/): limits on
  concurrency, rate, time range and duration of queries, per connection and
  per source.
- [Audit log](https://docs.iamtelescope.net/concepts/audit-log/) of every
  change, sign-in and refusal.

### Operate

- One static binary with the UI inside; PostgreSQL is the only dependency.
- A [config file](https://docs.iamtelescope.net/setup/config/) with a JSON
  Schema, checked before the server starts.
- Prometheus [metrics](https://docs.iamtelescope.net/setup/monitoring/),
  health endpoints, structured logs.
- A [Helm chart](https://docs.iamtelescope.net/setup/kubernetes/) with
  production defaults.

## Development

`make dev-db-up`, `make migrate-up`, `make run-server` and `make run-ui` give a
local server with the UI on [http://localhost:5174](http://localhost:5174). See
[Development setup](https://docs.iamtelescope.net/setup/development/).

## Contributing

Patches are welcome. Please read the [contributing guidelines](CONTRIBUTING.md)
first.

## License

[MIT](LICENSE)
