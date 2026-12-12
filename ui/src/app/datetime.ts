/**
 * Timestamp formatting for the whole app: `YYYY-MM-DD HH:MM:SS`, in the
 * viewer's local timezone.
 *
 * The layout is assembled from `formatToParts` rather than left to a locale
 * pattern, so it is identical for every viewer -- fixed width for tables, no
 * AM/PM, and no ambiguity about which number is the month. `hourCycle: 'h23'`
 * rather than `hour12: false`, since the latter yields a 24:00 hour in some
 * locales.
 */
const PARTS = new Intl.DateTimeFormat('en-CA', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
})

/** An ISO timestamp from the server, rendered for display. */
export function formatDateTime(value: string | number | Date | null | undefined): string {
    if (value === null || value === undefined || value === '') {
        return ''
    }
    const date = value instanceof Date ? value : new Date(value)
    if (Number.isNaN(date.getTime())) {
        return ''
    }
    const p: Record<string, string> = {}
    for (const part of PARTS.formatToParts(date)) {
        p[part.type] = part.value
    }
    return `${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second}`
}
