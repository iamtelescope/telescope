---
name: telescope-admin
description: Manage Telescope connections, sources, saved views, guardrails and settings with telescopectl, by commands or by manifests with get -o yaml, diff and apply.
---

# Managing Telescope objects

## Commands

Each object has `list`, `get`, `create`, `update` and `delete`: `telescopectl connection`, `telescopectl source`, `telescopectl view`, `telescopectl guardrails`, `telescopectl settings`. `telescopectl schema connection create` shows the flags of one command.

- A password goes in by `--password-stdin` or `--password-file PATH`, never as a value.
- `--dry-run` runs every check on the server and changes nothing.
- `telescopectl connection test NAME` checks that Telescope reaches the data source.

## Manifests

A manifest is what `get -o yaml` prints: `apiVersion`, `kind`, `metadata` (the address) and `spec`.

1. `telescopectl connection get NAME -o yaml > conn.yaml`, then change the file.
2. `telescopectl diff -f conn.yaml` shows what would change; exit `3` means there are differences.
3. `telescopectl apply -f conn.yaml` makes the server match the file. Changing an existing object needs a confirmation: ask the person, then add `--yes`.

- The file is the truth about each object it names: a field missing from it goes back to its default. `diff` lists those fields.
- `apply` never deletes; `delete` does, and needs a confirmation.
- A secret in a manifest is a reference: `{env: TELESCOPE_SECRET_NAME}` or `{file: ./name.key}` next to the manifest. A plain value is refused.
- Group members are not in a manifest; use `telescopectl group member add`.
- `apply` stops at the first failure; the objects after it are `skipped`. Fix it and run `apply` again: unchanged objects are not written twice.
