---
title: Setup
description: Install Telescope, configure it, or set up a development environment.
---

Everything needed to get Telescope running, from a first look to a configured deployment.

- **[Quickstart](/)** — one `docker compose up`, on the introduction page. Start here.
- **[Configuration](/setup/config/)** — every key in the config file, what it does, and what happens when it is missing.
- **[Development](/setup/development/)** — running the server and the frontend from source.
- **[Kubernetes with Helm](/setup/kubernetes/)** — the chart's security defaults, and what is left to the operator.
- **[Monitoring](/setup/monitoring/)** — the probes, the ops address and the Prometheus metrics.
- **[telescopectl](/cli/)** — the command line client: `brew install iamtelescope/tap/telescopectl`, archives, deb, rpm or a Docker image.
- **[Connecting an MCP client](/setup/mcp-clients/)** — Claude Code, Cursor, Codex, Claude.ai, ChatGPT or an agent of your own, with OAuth or an API token.

Once it is up:

- **[Database migrations](/howto/migrations/)** — applying the schema on upgrade.
- **[Running behind a reverse proxy](/howto/reverse-proxy/)** — serving Telescope under a path prefix.
