// The text of a GitHub release: the entry of that version in the changelog of
// the documentation, written the way GitHub renders it.
//
//   node .github/scripts/release-notes.mjs 1.2.3
//
// A stable version takes the entry that says `Version: **1.2.3**`, and there
// must be one: the release stops here if the changelog does not have it. A
// pre-release (1.2.3-rc.1) takes the entry "Unreleased", or that of 1.2.3 when
// the changelog is already written for it.
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const SITE = 'https://docs.iamtelescope.net'
const CHANGELOG = new URL('../../docs/src/content/docs/changelog.md', import.meta.url)

// Starlight asides, as the alerts of GitHub.
const ALERTS = { caution: 'WARNING', danger: 'CAUTION', note: 'NOTE', tip: 'TIP' }

const isFence = (line) => /^\s*```/.test(line)
const startsBlock = (line) => /^\s*([-*+]|\d+\.)\s/.test(line) || /^(#{1,6}\s|>|:::|\|)/.test(line)
const standsAlone = (line) => /^(#{1,6}\s|:::|\|)/.test(line)

function entries(changelog) {
    const found = []
    for (const line of changelog.split('\n')) {
        if (/^## /.test(line)) {
            found.push({ heading: line.slice(3).trim(), lines: [] })
        } else if (found.length > 0) {
            found[found.length - 1].lines.push(line)
        }
    }
    return found
}

function entryOf(changelog, version) {
    const all = entries(changelog)
    const named = (v) => all.find((e) => e.lines.some((line) => line.trim() === `Version: **${v}**`))
    const stable = version.split('-')[0]
    if (version === stable) {
        return named(version)
    }
    return all.find((e) => e.heading === 'Unreleased') ?? named(stable)
}

// The changelog is wrapped at 80 columns. GitHub shows a line break of a
// release as a line break, so each paragraph and list item becomes one line.
function unwrap(lines) {
    const out = []
    let fenced = false
    for (const line of lines) {
        const last = out[out.length - 1]
        if (isFence(line)) {
            fenced = !fenced
            out.push(line)
        } else if (fenced || line.trim() === '' || startsBlock(line)) {
            out.push(line)
        } else if (last === undefined || last.trim() === '' || standsAlone(last) || isFence(last)) {
            out.push(line)
        } else {
            out[out.length - 1] = `${last} ${line.trim()}`
        }
    }
    return out
}

function alerts(lines) {
    const out = []
    for (let i = 0; i < lines.length; i++) {
        const open = /^:::(\w+)(?:\[(.*)\])?\s*$/.exec(lines[i])
        if (!open) {
            out.push(lines[i])
            continue
        }
        const [, kind, title] = open
        const body = []
        for (i++; i < lines.length && !/^:::\s*$/.test(lines[i]); i++) {
            body.push(lines[i])
        }
        const text = body.join('\n').trim().split('\n')
        out.push(`> [!${ALERTS[kind] ?? 'NOTE'}]`)
        if (title && title.toLowerCase() !== kind) {
            out.push(`> **${title}**`, '>')
        }
        out.push(...text.map((line) => (line === '' ? '>' : `> ${line}`)))
    }
    return out
}

export function releaseNotes(changelog, version) {
    const entry = entryOf(changelog, version)
    if (!entry) {
        return null
    }
    let fenced = false
    const body = alerts(unwrap(entry.lines.filter((line) => !/^Version: \*\*.*\*\*\s*$/.test(line))))
        .map((line) => {
            if (isFence(line)) {
                fenced = !fenced
            }
            if (fenced) {
                return line
            }
            // The title of the release is a third-level heading, so the
            // headings of the entry go one level down.
            return line.replace(/^(#{3,5}) /, '#$1 ').replaceAll('](/', `](${SITE}/`)
        })
        .join('\n')
        .replace(/\n{3,}/g, '\n\n')
        .trim()
    return `### Version ${version}\n\n${body}\n`
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
    const [version, file] = process.argv.slice(2)
    if (!version) {
        console.error('usage: release-notes.mjs <version> [changelog]')
        process.exit(2)
    }
    const notes = releaseNotes(readFileSync(file ?? CHANGELOG, 'utf8'), version)
    if (notes === null) {
        console.error(
            `The changelog has no entry for ${version}. Before the tag, give the entry "Unreleased" in docs/src/content/docs/changelog.md its date and the line "Version: **${version}**".`,
        )
        process.exit(1)
    }
    process.stdout.write(notes)
}
