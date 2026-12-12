import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import { releaseNotes } from './release-notes.mjs'

const changelog = `---
title: Changelog
---

## Unreleased

The next version, on a line that
is wrapped in the file.

### Access

- **One thing**, with a link to
  [a page](/concepts/roles) of the site.
- Another thing.

:::caution[Not an upgrade in place]
It does not read the old
database.
:::

## 2026.05.08

Version: **0.0.27**

Changes:

- **New editors**: replaced.

:::caution[Caution]

This release requires database migrations to be run. See [Database migrations](/howto/migrations) for instructions.

:::

\`\`\`bash
telescope migrate up
  --config x
\`\`\`

## 2026.03.15

Version: **0.0.26**

- Older.
`

test('a stable version takes its own entry, in the form of the earlier releases', () => {
    assert.equal(
        releaseNotes(changelog, '0.0.27'),
        `### Version 0.0.27

Changes:

- **New editors**: replaced.

> [!WARNING]
> This release requires database migrations to be run. See [Database migrations](https://docs.iamtelescope.net/howto/migrations) for instructions.

\`\`\`bash
telescope migrate up
  --config x
\`\`\`
`,
    )
})

test('a stable version without an entry has no notes', () => {
    assert.equal(releaseNotes(changelog, '1.0.0'), null)
})

test('a pre-release takes the entry "Unreleased"', () => {
    assert.equal(
        releaseNotes(changelog, '1.0.0-rc.1'),
        `### Version 1.0.0-rc.1

The next version, on a line that is wrapped in the file.

#### Access

- **One thing**, with a link to [a page](https://docs.iamtelescope.net/concepts/roles) of the site.
- Another thing.

> [!WARNING]
> **Not an upgrade in place**
>
> It does not read the old database.
`,
    )
})

test('a pre-release of a version that the changelog already names takes that entry', () => {
    const named = changelog.replace('## Unreleased', '## 2026.12.20\n\nVersion: **1.0.0**')
    assert.match(releaseNotes(named, '1.0.0-rc.2'), /^### Version 1\.0\.0-rc\.2\n\nThe next version/)
})

test('the changelog of the tree gives notes for the entry at its top', () => {
    const real = readFileSync(new URL('../../docs/src/content/docs/changelog.md', import.meta.url), 'utf8')
    const top = /^## (.*)\n+(?:Version: \*\*(.*)\*\*)?/m.exec(real)
    const version = top[1] === 'Unreleased' ? '0.0.0-rc.1' : top[2]
    const notes = releaseNotes(real, version)
    assert.ok(notes.length > 200)
    assert.doesNotMatch(notes, /^:::/m, 'no aside of the site is left')
    assert.doesNotMatch(notes, /\]\(\//, 'no link is relative to the site')
})
