---
title: telescopectl
description: 'The command line client of Telescope: sign-in, resources, logs, manifests and AI agents.'
---

`telescopectl` works with a Telescope server over its
[gRPC API](/api). It can do everything the web interface does: read and
follow logs, manage connections, sources, saved views, roles, groups, users,
service accounts, keys, guardrails and the system settings.

## Install

`telescopectl` has the same version as the server and comes in the same
[GitHub release](https://github.com/iamtelescope/telescope/releases). Take
the version of your server.

```sh
brew install iamtelescope/tap/telescopectl
```

- **Homebrew** (macOS and Linux): the command above.
- **Archives** for Linux, macOS and Windows, `amd64` and `arm64`:
  `telescopectl-X.Y.Z-<os>-<arch>.tar.gz` (`.zip` for Windows), and
  `telescopectl-X.Y.Z-checksums.txt` with their SHA-256 sums.
- **deb and rpm** for Linux: `sudo apt install ./telescopectl_X.Y.Z_amd64.deb`
  or `sudo dnf install ./telescopectl-X.Y.Z-1.x86_64.rpm`. They are not
  signed; check them against the checksums file.
- **Docker**, for CI: `ghcr.io/iamtelescope/telescopectl:X.Y.Z`. An image has
  no keychain, so give it a key in `TELESCOPE_TOKEN`.
- **From the repository:** `make build-cli` writes `cli/bin/telescopectl`.
  `go install` does not work.

`telescopectl` sends nothing anywhere but to your server: no telemetry and no
check for updates.

## Commands

`telescopectl --help` lists the commands, and
`telescopectl <command> --help` describes one. `telescopectl schema` describes
every command, flag, output and error code as JSON, with no server.

## Sign-in

```sh
telescopectl login --server https://telescope.example.com
```

- `login` opens the browser on this machine. You choose **Explore** (read
  sources and search logs) or **Everything you can do**, and `telescopectl`
  gets OAuth tokens that work on the gRPC API only.
- `--read-only` asks for **Explore** alone; the server gives no more.
- `--device` signs in on a machine with no browser: you type a short code at
  `/oauth/device` in a browser on another machine. The server must allow it,
  see [Sign-in with a code](/setup/config#sign-in-with-a-code).
- `--with-token` reads an API key (`tlsc_...`) from stdin, for CI and scripts.
  `TELESCOPE_TOKEN` gives a key for one command instead.
- The server must have [`grpc.public_url`](/setup/config#grpc) set.

A sign-in is kept in the system keychain (or with `--insecure-storage` in a
file only you can read), one per **context**. A context is a server and a
sign-in; `context list`, `context use` and `--context NAME` choose one. A
sign-in is sent only to the address it was made for: if the address of a
context changes, sign in again.

`auth status` shows the sign-in and what it gives, `grant list` your sign-ins
of `telescopectl` and MCP clients, and `logout` ends the sign-in of a context.
The sign-ins are in the audit log as `user.cli_login.*`.

## Output

- A person gets a table; `-o wide`, `name`, `json`, `yaml` and `ndjson` give
  other formats. `-o json` is always the envelope
  `{"data": ..., "next": [...]}` or `{"error": ..., "next": [...]}`.
- `--fields` and `--jq` cut the output down.
- Exit codes: `0` success, `1` error, `2` usage error, `3` differences
  (`diff`), `4` sign-in needed, `5` confirmation needed.
- A command that deletes or disables something asks first; `--yes` confirms
  it without a question.
- A change to an object that another tool, such as Terraform, manages asks
  first on a terminal; without one it fails. `--ignore-manager` makes
  the change without a question. `--force` of `apply` and `edit` is something
  else: it writes over a change made after the object was read. A manifest has
  no `manager`: the label belongs to the tool that manages the object.
- `unmanage` takes an object from that tool: it removes the label and changes
  nothing else, after a confirmation (`--yes`). For example
  `telescopectl source unmanage SLUG`. If the object stays in the code of the
  tool, the next run puts the label back.

## Resources

Each kind of object is a command with the verbs `list`, `get`, `create`,
`update` and `delete`: `connection`, `source`, `view`, `role`, `binding`,
`group`, `user`, `token`, `serviceaccount`, `grant`, `guardrails`, `settings`,
`audit` and `quota`.

- Create and update take flags, a manifest (`-f FILE`, or `-f -` for stdin), or
  both. `get -o yaml` prints the manifest of an object.
- `--dry-run` makes every check on the server, permissions included, and saves
  nothing.
- `telescopectl api Service/Method -d @body.json` calls any method of the gRPC
  API, with the same rules for secrets and confirmations; `telescopectl api`
  lists the methods.

### Secrets

- A secret is never a flag value: use `--password-stdin`,
  `--password-file PATH`, or answer the hidden question on a terminal.
- A new key or invite code is printed only with `--show-secret`, or written to
  a new file only you can read with `--secret-file PATH`. Without either,
  nothing is made.

## Logs

```sh
telescopectl logs query app --since 1h -q 'level = "ERROR"'
telescopectl logs tail app
telescopectl logs export app --since 24h --file rows.ndjson
```

- `logs query` reads rows a page at a time: `-q` (FlyQL), `--raw`,
  `--columns`, `--view`, `--scope KEY=VALUE`, and the window as `--since 1h30m`
  or `--from`/`--to` (`now-1h`, RFC 3339, or a local time). `--url` prints the
  same query as a link to the web interface.
- `-q @FILE` and `--raw @FILE` read the query from a file, `-q -` and
  `--raw -` from stdin. Only a file below the working directory can be read,
  and a path with a link is refused. This works for every `logs` command that
  takes a query:

  ```sh
  telescopectl logs query app --since 1h -q @queries/errors.flyql
  cat slow.sql | telescopectl logs export app --since 24h --raw - --file slow.ndjson
  ```

- `logs tail` follows a source as rows arrive. After a break it opens the
  stream again from the last row it got; a known loss shows as a gap. On
  ClickHouse and StarRocks a row
  [written late](/api#rows-written-late) comes after newer ones.
- `logs export` writes every page of a window as NDJSON or CSV, to stdout or to
  `--file`, a new file only you can read. The file appears only when the
  export is complete. `--format csv-spreadsheet` puts `'` before a cell that a
  spreadsheet could run as a formula; `csv` keeps every value for programs.
- `logs histogram`, `logs facets`, `logs fields`, `logs values` and
  `logs validate`; `logs scope` shows what `--scope` can choose.
- Rows are untrusted data: on a terminal, control characters are shown
  escaped.

## Manifests: apply, diff and edit

A manifest is what `get -o yaml` prints: `apiVersion`, `kind`, `metadata` (the
address) and `spec`.

```yaml
apiVersion: telescope/v1
kind: Connection
metadata:
  slug: prod
spec:
  name: Production
  clickhouse:
    host: ch.example.com
    password: { env: TELESCOPE_SECRET_CH }
```

- `apply -f FILE|DIR` creates what is missing and updates what differs. It
  deletes nothing. A field missing from the file goes back to its default.
  Changing an existing object needs a confirmation.
- `diff -f` shows what `apply` would do and exits `3` when something differs.
  When you may edit the object, the server works out the result in a dry run, so
  a default that it fills in or its order of columns is no difference. Without
  that right the file is compared as it is written, and such a difference is
  shown. The same happens when the dry run fails, or when the object needs
  another one that `apply` has yet to create; a warning on stderr, or `note` in
  the JSON output, says so and gives the reason. It reads no secret. A very large object is shown as its whole old text and
  then its whole new text, not line by line.
- `edit KIND/ADDRESS` opens an object in `$EDITOR`. If someone changed it
  while the editor was open, nothing is written and your file is kept.
- A secret is a reference: `{env: TELESCOPE_SECRET_*}`, `{file: PATH}` next to
  the manifest, or `{clear: true}`. `--allow-env` and `--allow-file` widen that
  for one command.
- `-f` reads only below the working directory, follows no link and reads only
  regular files. A manifest from elsewhere goes on stdin: `-f -`.
- Group members are not in a manifest; `group member` commands change them.

## AI agents

- Under an AI agent `telescopectl` prints JSON and asks no questions; `--agent`
  and `--no-agent` choose it by hand.
- `skills install` writes skills that teach an agent to use `telescopectl` to
  `.claude/skills` and `.agents/skills`, in the project or in your home
  directory (`--scope global`). `skills status` shows outdated and changed
  ones.
- `mcp install --claude|--codex|--cursor` adds the
  [MCP server](/setup/mcp-clients) of the current context to the client. No key
  is written: the client signs in itself.
