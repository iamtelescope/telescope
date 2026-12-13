import { DateTime } from 'luxon'

export const ABSOLUTE_TIME_FORMAT = 'yyyy-MM-dd HH:mm:ss.SSS'

const RELATIVE_TIME_RE = /^now(?:-(\d+)([dhms]))?$/

export const localTimeZone = Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC'

export const availableTimeZones = (() => {
    const zones = Intl.supportedValuesOf('timeZone')
    // Some engines omit UTC from this list.
    if (!zones.some((zone) => zone.toLowerCase() === 'etc/utc' || zone.toLowerCase() === 'utc')) {
        return [...zones, 'UTC']
    }
    return zones
})()

export interface RelativeRange {
    label: string
    from: string
    to: string
}

export const relativeTimeRanges: RelativeRange[] = [
    { label: 'Last 1 minute', from: 'now-1m', to: 'now' },
    { label: 'Last 5 minutes', from: 'now-5m', to: 'now' },
    { label: 'Last 15 minutes', from: 'now-15m', to: 'now' },
    { label: 'Last 30 minutes', from: 'now-30m', to: 'now' },
    { label: 'Last 1 hour', from: 'now-1h', to: 'now' },
    { label: 'Last 2 hours', from: 'now-2h', to: 'now' },
    { label: 'Last 6 hours', from: 'now-6h', to: 'now' },
    { label: 'Last 12 hours', from: 'now-12h', to: 'now' },
    { label: 'Last 24 hours', from: 'now-24h', to: 'now' },
]

export function tryGetRelativeOption(
    from: number | string,
    to: number | string,
    ranges: RelativeRange[] = relativeTimeRanges,
): RelativeRange | null {
    return ranges.find((option) => option.from === from && option.to === to) ?? null
}

/** Absolute values render as text; a relative pair renders as its preset name. */
export function getNiceRangeText(
    from: number | string,
    to: number | string,
    timeZone: string,
    ranges: RelativeRange[] = relativeTimeRanges,
): string {
    if (typeof from === 'string' && typeof to === 'string') {
        return tryGetRelativeOption(from, to, ranges)?.label ?? `${from} - ${to}`
    }
    return `${getDateTimeString(from, timeZone)} - ${getDateTimeString(to, timeZone)}`
}

/**
 * Reinterpret an instant so its WALL-CLOCK reading is unchanged but the zone is
 * different — 14:05 in Berlin becomes 14:05 in Tokyo, a different instant.
 *
 * This is what makes changing the timezone in the picker keep the numbers the
 * user is looking at, rather than silently sliding the range.
 */
export function moveTimestampToTimeZone(
    timestamp: number | string,
    oldTimeZone: string,
    newTimeZone: string,
): number | string {
    if (typeof timestamp !== 'number') {
        return timestamp
    }
    return DateTime.fromMillis(timestamp, { zone: oldTimeZone })
        .setZone(newTimeZone, { keepLocalTime: true })
        .toMillis()
}

/** Relative expressions pass through untouched; instants format as text. */
export function getDateTimeString(input: number | string, timeZone: string): string {
    if (typeof input !== 'number') {
        return input
    }
    return DateTime.fromMillis(input, { zone: timeZone }).toFormat(ABSOLUTE_TIME_FORMAT)
}

export interface ParseResult {
    result: number | string | null
    error: string | null
}

export function tryParseDateTimeString(input: string, timeZone: string): ParseResult {
    if (RELATIVE_TIME_RE.test(input)) {
        return { result: input, error: null }
    }

    const parsed = DateTime.fromFormat(input, ABSOLUTE_TIME_FORMAT, { zone: timeZone })
    if (parsed.isValid) {
        return { result: parsed.toMillis(), error: null }
    }

    if (parsed.invalidReason === 'unparsable') {
        return {
            result: null,
            error: `Expected absolute (${ABSOLUTE_TIME_FORMAT}) or relative (now, now-15m, now-2h, now-7d)`,
        }
    }

    const reason = parsed.invalidExplanation ?? parsed.invalidReason ?? 'invalid date'
    return { result: null, error: reason.charAt(0).toUpperCase() + reason.slice(1) }
}

const UNIT_MS: Record<string, number> = { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 }

/**
 * An instant for a bound: millis as they are, `now` and `now-7d` against
 * `now`. Null for anything else. For endpoints that take absolute times; the
 * explorer's own endpoints resolve relative bounds on the server.
 */
export function resolveBound(value: number | string, now: number): number | null {
    if (typeof value === 'number') {
        return value
    }
    const match = RELATIVE_TIME_RE.exec(value)
    if (!match) {
        return null
    }
    if (!match[1]) {
        return now
    }
    return now - Number(match[1]) * UNIT_MS[match[2]]
}
