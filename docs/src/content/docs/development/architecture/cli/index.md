---
title: 'CLI architecture'
description: 'How telescopectl is put together: the module, its packages, the rules every command keeps, and how to add one.'
---

`telescopectl` - everything under `cli/`. When a change breaks one of these
rules on purpose, update the page in the same change.

## Shape

- **Its own module.** `github.com/iamtelescope/telescope/cli` depends on the
  public API module (`api/`, through `replace => ../api`) and never on the
  server. `TestTheCLIDoesNotImportTheServer` fails on an import of anything
  else from the repository.
- **One binary.** `cmd/telescopectl` builds it; `make build-cli` writes
  `cli/bin/telescopectl` with the version and the commit stamped by
  `-ldflags`, the same way as the server. A release builds it in
  `release.yml`, next to the server; because of the `replace`, `go install`
  cannot.
- **cobra.** Every command is a `*cobra.Command`; there is no second command
  framework.

| Package               | What it holds                                                                                                 |
| --------------------- | ------------------------------------------------------------------------------------------------------------- |
| `internal/cmd`        | The command tree, the global flags, running a command, confirmations, dialing the server, `schema`, `version` |
| `internal/output`     | The envelope, the formats (`table`, `wide`, `name`, `json`, `yaml`, `ndjson`), `--jq`, `--fields`, escaping   |
| `internal/errs`       | Error codes, exit codes and hints; the conversion of `*client.Error`                                          |
| `internal/agent`      | Telling an AI agent from a person: flags, `TELESCOPE_AGENT`, `AI_AGENT`, `AGENT` and the vendors' variables   |
| `internal/config`     | The config file (`$XDG_CONFIG_HOME/telescope/config.yaml`), contexts, the gRPC address and its rules          |
| `internal/creds`      | The stored sign-ins: the system keychain, or a file only the owner can read (`--insecure-storage`)            |
| `internal/oauth`      | Sign-in: the metadata of the server, the browser on loopback, the code, refresh and revoke                    |
| `internal/session`    | A valid token for each call: the stored access token, or a renewal under a lock                               |
| `internal/lock`       | A file lock, one per context, so that one process renews at a time                                            |
| `internal/rpc`        | The RPCs of the API from the proto registry: call by name, field behaviors, secret fields, `Redact`, enums    |
| `internal/manifest`   | Manifests: reading, strict parsing, secret references, the conversion to and from a request                   |
| `internal/skills`     | The skills for AI agents, embedded in the binary                                                              |
| `internal/localfs`    | Files under a project or home directory: no link followed, nothing outside, atomic writes (`os.Root`)         |
| `internal/fakeserver` | A gRPC and OAuth server on loopback for the tests                                                             |

## Rules

1. **One envelope.** `-o json` is `{"data": ..., "next": [...]}` or
   `{"error": ..., "next": [...]}`, on stdout. `next` holds commands as argv
   arrays, never as shell text. A message for a person goes to stderr. A
   command returns an `output.Result`; it never prints its data itself.
2. **Agents change only the look.** Under an agent the default format is JSON
   and nothing waits for input. Rights, confirmations and exit codes are the
   same.
3. **Data from the server is untrusted.** Every string that reaches a terminal
   goes through `output.Sanitize`: ESC, `\r`, other control characters, C1
   characters and bidi overrides are shown escaped. JSON output escapes the
   same characters as `\u` sequences.
4. **Stable codes.** `error.code` is lower snake case: a CLI code (`usage`,
   `login_required`, `confirmation_required`, `config`, ...), an `ErrorReason`
   of the API, or a gRPC status code. A code is never removed or renamed.
   Every `ErrorReason` has a hint (`errs.ReasonHints`); a test fails when the
   API gains one without it.
5. **Exit codes.** `0` success, `1` error, `2` usage error, `3` differences
   (`diff`), `4` sign-in needed, `5` confirmation needed.
6. **Confirmations.** A destructive command calls `State.Confirm`. With
   `--yes` it goes on; on a terminal without an agent it asks; otherwise it
   fails with `confirmation_required` and the same command with `--yes` in
   `next`. Which RPC asks is decided once, in `confirm.go`, for the named
   commands and `api` alike: `Delete*`, `Revoke*`, `Remove*`, and the requests
   in `confirmByMethod` (such as `SetUserActive` with `active` false).
   `TestEveryMethodHasAReviewedConfirmation` fails for a new RPC that changes
   something and is in neither list.
   A refusal with reason `MANAGED_ELSEWHERE` is a second question, separate
   from `--yes`: every command whose request has `ignore_manager` gets
   `--ignore-manager`, and `callManaged` (`managed.go`) asks on a terminal,
   then sends the request again with `ignore_manager`. Without a terminal, or
   for an agent, the error carries the command with `--ignore-manager` in
   `next`. `--force` of `apply` and `edit` only drops the etag and never
   confirms this. `api` has no such flag: its hint names `ignore_manager` in
   the body. A manifest
   never holds `manager`: `get -o yaml` leaves it out and `apply` refuses it.
   Only `unmanage` changes the label, to empty (`State.unmanage` in
   `managed.go`). A new kind of object with a `manager` gets this verb.
7. **Grammar.** `telescopectl <resource> <verb>`, with the verbs `list`,
   `get`, `create`, `update`, `delete`. A resource is made with
   `cmd.NewResource`, which gives it its short name from `cmd.ShortNames`
   (`conn`, `src`, `sa`, `gr`); nothing else has aliases, and a released short
   name never changes.
8. **Every RPC has a command.** A command names the RPCs it calls with
   `cmd.RPC`. `TestEveryRPCHasACommandOrAReason` fails for an RPC of the
   public API that no command calls, unless `cmd.Pending` (with the step that
   adds it) or `cmd.APIOnly` (with why) lists it.
9. **Plain http only on loopback.** A context's `grpc` is
   `https://host[:port]`, or `http://` on a loopback address. Another
   `http://` address needs `login --plaintext`, which the context records.
10. **A sign-in belongs to its address.** The keychain entry of a context
    keeps the server, the gRPC address and the endpoints it was made with, and
    `State.Dial` refuses a context whose address no longer matches. A renewal
    goes only to the token endpoint of the entry. `--server` and
    `TELESCOPE_SERVER` pick the context made for that address, and fail when
    two contexts are; with `--context` they must name the same server.
    Another address gets no stored sign-in. A client keeps the identity of
    the entry it dialed with (kind, server, gRPC address, account, grant): an
    entry replaced while it runs is never used, not even for a renewal. A
    keychain entry is named by the config directory and the context.
    `State.BoundSession` makes these checks for `Dial`, `auth token` and
    `logout` alike; `logout` and `login` change an entry under its lock.
11. **One renewal at a time.** `session.Session` gives the stored access
    token while it has more than a minute left. Otherwise it takes the lock of
    the context, reads the entry again, and renews only if no other process
    did. A pair that cannot be stored is revoked at once. On
    `UNAUTHENTICATED` a call is made once more if the entry holds another
    token.
12. **The agent is named in the User-Agent.** Under an agent the User-Agent
    is `telescopectl/<version> (agent: <name>)`; the server's audit log keeps
    it. It is a label, not a check.
13. **A secret never goes in argv.** A field marked `INPUT_ONLY` in the proto
    has no flag of its own, only `--<flag>-stdin` and `--<flag>-file PATH`.
    On a terminal without an agent, a secret the server asks for again is
    asked for, hidden. In a manifest a secret is a reference: `{env: NAME}`
    (only `TELESCOPE_SECRET_*` or `--allow-env`), `{file: PATH}` (only in the
    directory of the manifest, symlinks followed, or `--allow-file`), or
    `{clear: true}`. A context can hold `allow-env` and `allow-file` (absolute
    paths) in the config file; there is no command that sets them, and the
    flags add to them. `--dry-run` reads no secret and sends its name in
    `unchecked_secrets`. `api -d` refuses an inline body that sets an
    `INPUT_ONLY` field.
14. **A secret the server shows once needs a choice.** A method marked
    `(telescope.v1.issues_secret)` fills a field marked
    `(telescope.v1.output_secret)`, which is printed only with `--show-secret` (the
    secret alone on stdout, the rest on stderr) or written with
    `--secret-file PATH` (a new file only the owner reads). Without either the
    command fails before the call, and nothing is made. Every other output
    goes through `rpc.Redact`.
15. **A manifest is what `get -o yaml` prints.** `apiVersion`, `kind`,
    `metadata` (the address: slug, parent) and `spec`. Fields the server sets
    (`OUTPUT_ONLY`, `etag`) and secrets are left out. Parsing is strict: an
    unknown field or a duplicate key is an error. An error of the YAML parser
    or an unknown top-level key gives the line, never the text of the file
    (`syntaxError`), and an unknown kind is not quoted. `manifest.Read` opens
    the working directory as an `os.Root` (`localfs.OpenDir`), refuses a path
    outside it, checks every component of the path for a link and reads
    through that handle, so a link in the checkout cannot point `-f` at
    another file; a manifest from elsewhere comes on stdin. Flags override the fields of
    `-f`; an update sends the mask of the given flags and the fields of the
    file, without `IMMUTABLE` ones.
16. **Log rows are not proto JSON.** `logs` prints a row as
    `{"log_time": ..., "values": {...}}`: times in RFC 3339 UTC, integers as
    JSON numbers, whole up to 64 bits. A person gets one line per row in the
    local zone or `--tz`; a local time in a flag that does not exist or happens
    twice (a change of summer time) is refused. With `-o ndjson` a row is a
    line and an error goes to stderr. `tail` streams: it opens the stream
    again on `UNAVAILABLE` or an end from the server with the last
    `resume_token`, at most five times in a row, and stops with success on
    Ctrl-C. A long command takes a token for each call, so `export` and `tail`
    outlive a short access token. `export --file` writes to a hidden
    `pendingFile` next to the target and links it to the target name only
    after the last page, so a failed export leaves no file and never replaces
    one.
17. **`apply` makes the server match the file, one object at a time.** The
    kinds it knows are in `kindSpecs` (`internal/cmd/declarative.go`): each
    names its Get, Create and Update RPCs, its address fields and its place in
    the order of dependencies (roles, groups and service accounts, then
    connections, sources, views and guardrails, then bindings). For each
    object `apply` reads it, compares the manifest with `get -o yaml` of it,
    and writes only when they differ, with the `etag` it read and a mask of
    every writable field this version of the CLI knows: a field missing from
    the file goes back to its default, and a field only a newer server knows is
    not in the mask, so it stays. A secret reference is always sent and the
    server compares it. A write that changes an existing object needs a
    confirmation; a creation does not. The first failure stops the run, and
    the objects after it are `skipped`. `diff` reads no secret and exits `3`
    when an object would be created or changed. When the texts differ, it sends
    the update with `validate_only` and compares the object the server answers
    with; without `edit` on the object, or when the server refuses the update,
    it shows the comparison of the texts. `edit KIND/ADDRESS` writes
    with the `etag` read before the editor opened, keeps the file on any
    failure, and refuses to run under an agent. Nothing is ever deleted.
18. **Skills ship inside the binary.** `internal/skills/files` holds one
    `SKILL.md` per skill, embedded. `skills install` writes them to
    `.claude/skills` and `.agents/skills` and records their hashes in
    `.telescopectl.json` in each; a file whose hash differs from the record is
    the person's and is kept without `--force`. The record comes from the
    checkout, so it is not trusted: `uninstall` removes only the files the
    binary ships, and every file goes through `internal/localfs`. A skill names commands, never
    lists flags: `TestSkillsNameOnlyCommandsAndFlagsThatExist` fails on a
    command or a flag in a skill that the binary does not have. `mcp install`
    runs `claude mcp add` and `codex mcp add` without a shell, and writes only
    the `url` of Cursor's `mcp.json`; it never writes a key.

## Adding a command

1. Build the `*cobra.Command`; for a resource, start from `cmd.NewResource`.
   A verb that is one RPC is an `op` given to `s.command`: the method, the
   fields (flag, proto path, the kinds it belongs to, positional or not), and
   for create and update the object path and the manifest kind. `s.command`
   makes the flags, the secret inputs, `-f`, `--dry-run`, `--show-secret`,
   paging and the update mask. Write a `RunE` by hand only for what an `op`
   cannot say.
2. Set `RunE` to `s.Run(func(cmd, args) (output.Result, error) {...})`. Get a
   client with `s.Dial()`; return the data, an `output.View` with the table
   columns and the `-o name` path, and the next steps.
3. Mark the RPCs with `cmd.RPC(c, "telescope.v1.Service/Method")`, remove them
   from `cmd.Pending`, and mark the output type with `cmd.Output(c, sample)` so
   that `schema` can describe it.
4. Call `s.Confirm` before anything that deletes or cannot be undone.
5. Run `TELESCOPE_UPDATE_GOLDEN=1 make test-cli` and review the changed golden
   files of `--help` and `schema`.

## Tests

`make test-cli` runs them all; CI runs the same in the `cli` job.

- **Unit tests** of each package.
- **Structural tests** in `internal/cmd`: verbs, short names, imports, the
  RPC table, stable error codes, a safe input for every `INPUT_ONLY` field,
  and a secret flag on every command whose answer holds an issued secret.
- **Golden files** of `--help` and `schema` for every command, in
  `internal/cmd/testdata/golden`.
- **testscript** scripts in `cmd/telescopectl/testdata/script`: the real
  binary, as a separate process, against `internal/fakeserver` on loopback.
  The setup writes a config with the contexts `fake` and `gone` and sets
  `FAKE_TOKEN`, `FAKE_SERVER` and `FAKE_GRPC`; a `fake.json` file in a script
  sets the options of the fake server. `exitcode N command ...` checks the
  exit code. The test binary replaces the keychain with one in memory and
  plays the browser, so a script never touches the real keychain; a script
  that must keep a sign-in between commands uses `--insecure-storage`.
- **e2e**: the task `cli` runs the real binary, built for Linux, in a
  container on the network of the server, and signs in with a code, through
  the browser and with a key. Signed in, it makes a ClickHouse connection with
  the password from stdin, copies a source through `get -o yaml` and
  `create -f -`, gives a service account a role and a key written with
  `--secret-file`, and uses that key. On a copy of the seeded table it reads
  logs with paging and `--url`, exports them, counts them, and follows rows
  written while `logs tail` runs. It applies one file with seven kinds in the
  wrong order, checks that `get -o yaml` then `apply` is `unchanged` for every
  kind, and edits guardrails and a group, once with a change made while the
  editor is open. Last it installs the skills and points Cursor at `/mcp`.
