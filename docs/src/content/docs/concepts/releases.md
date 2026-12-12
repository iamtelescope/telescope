---
title: Releases
description: Learn about Telescope's versioning approach, how updates are structured, and what to expect from each release.
---

Telescope follows a **three-number versioning scheme** (`X.Y.Z`) based on **Semantic Versioning (SemVer)**. Versions before `1.0.0` were a beta, with only the third number growing (`0.0.1`, `0.0.2`, `0.0.3`).

- **X (Major)** – Significant updates with breaking changes.
- **Y (Minor)** – New features, fully backward-compatible.
- **Z (Patch)** – Bug fixes and small improvements.

## Which version am I running?

Three ways, depending on where you are standing:

| Where                                   | How                                                          |
| --------------------------------------- | ------------------------------------------------------------ |
| A shell on the host or in the container | `telescope version` (or `telescope --version`)               |
| The web interface                       | **Settings → About** — available to any signed-in user       |
| Monitoring                              | `telescope_build_info{version="…",commit="…"}` on `/metrics` |

All three report the same thing: the version the binary was stamped with at
build time, and the commit it was built from. A build that was not given one —
a local `make build-server`, or an image built without `--build-arg VERSION=…` —
reports `dev` rather than guessing.
