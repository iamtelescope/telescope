import { DateTime } from 'luxon'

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

const FULL = 'yyyy-MM-dd HH:mm:ss'

/** `3 hours ago`, `in 2 days`; empty for a value that is not a time. */
export function relativeTime(value: string | number, now: number = Date.now()): string {
    const at = DateTime.fromJSDate(new Date(value))
    return at.isValid ? (at.toRelative({ base: DateTime.fromMillis(now), locale: 'en' }) ?? '') : ''
}

const UTC_ZONE = /^(Etc\/)?(UTC|UCT|GMT|Zulu|Universal|Greenwich)$/

/** One moment three ways: how long ago, in UTC, and in the reader's zone by its name, unless that is UTC. */
export function describeMoment(
    value: string | number,
    now: number = Date.now(),
    zone: string = Intl.DateTimeFormat().resolvedOptions().timeZone,
): string[] {
    const at = DateTime.fromJSDate(new Date(value))
    if (!at.isValid) {
        return []
    }
    const lines = [relativeTime(value, now), `${at.toUTC().toFormat(FULL)} UTC`]
    return UTC_ZONE.test(zone) ? lines : [...lines, `${at.setZone(zone).toFormat(FULL)} ${zone}`]
}
