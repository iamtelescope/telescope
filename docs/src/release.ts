// The latest release: the first entry of the changelog that has a version.
// "Unreleased" has none, so it is passed over. The build fails when nothing is
// found, so that a change of the format cannot leave the main page empty.
import changelog from './content/docs/changelog.md?raw'

const entry = changelog.match(/^## (\d{4})\.(\d{2})\.(\d{2})\s+Version: \*\*(\d+\.\d+\.\d+)\*\*/m)
if (!entry) {
    throw new Error('changelog.md: no entry with a date and a version')
}
const [, year, month, day, version] = entry

export const latest = {
    version,
    date: new Date(Date.UTC(Number(year), Number(month) - 1, Number(day))).toLocaleDateString('en-GB', {
        day: 'numeric',
        month: 'long',
        year: 'numeric',
        timeZone: 'UTC',
    }),
}
