import type {
    EffectiveGuardrails,
    GuardrailCounter,
    GuardrailResource,
    GuardrailResourceKind,
    Limits,
    QuotaCounter,
    RateLimit,
} from '@/api/guardrails'

export type DurationUnit = 's' | 'm' | 'h' | 'd'

const UNIT_MS: Record<DurationUnit, number> = { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 }

export const DURATION_UNITS: { value: DurationUnit; content: string }[] = [
    { value: 's', content: 'seconds' },
    { value: 'm', content: 'minutes' },
    { value: 'h', content: 'hours' },
    { value: 'd', content: 'days' },
]

/** The largest unit the duration is a whole number of: 3600000 is 1 h, 90000 is 90 s. */
export function splitDuration(ms: number): { value: number; unit: DurationUnit } {
    for (const unit of ['d', 'h', 'm'] as const) {
        if (ms >= UNIT_MS[unit] && ms % UNIT_MS[unit] === 0) {
            return { value: ms / UNIT_MS[unit], unit }
        }
    }
    return { value: ms / UNIT_MS.s, unit: 's' }
}

export function joinDuration(value: number, unit: DurationUnit): number {
    return Math.round(value * UNIT_MS[unit])
}

/** 90 s, 1 h, 24 h -- the same reading the form would show. */
export function formatDuration(ms: number): string {
    const { value, unit } = splitDuration(ms)
    return `${value} ${unit}`
}

const COUNTER_LABELS: Record<GuardrailCounter, string> = {
    concurrent: 'Concurrent queries',
    concurrent_per_user: 'Concurrent queries per user',
    rate: 'Queries per period',
    rate_per_user: 'Queries per period per user',
    streams: 'Open live streams',
    streams_per_user: 'Open live streams per user',
}

export function counterLabel(counter: GuardrailCounter): string {
    return COUNTER_LABELS[counter]
}

export function isRate(counter: GuardrailCounter): boolean {
    return counter === 'rate' || counter === 'rate_per_user'
}

export type FillLevel = 'ok' | 'warning' | 'danger'

/** Under a fifth of a limit left is a warning; nothing left is the limit reached. */
export function fillLevel(used: number, limit: number): FillLevel {
    if (limit <= 0 || used >= limit) {
        return 'danger'
    }
    return (limit - used) / limit < 0.2 ? 'warning' : 'ok'
}

/** The fullest of the counters, which is what decides whether the next query passes. */
export function quotaLevel(counters: readonly QuotaCounter[]): FillLevel {
    let level: FillLevel = 'ok'
    for (const c of counters) {
        const l = fillLevel(c.used, c.limit)
        if (l === 'danger') {
            return 'danger'
        }
        if (l === 'warning') {
            level = 'warning'
        }
    }
    return level
}

const RELATIVE = /^now(?:-(\d+)([dhms]))?$/

function instant(value: number | string, now: number): number | null {
    if (typeof value === 'number') {
        return value
    }
    const match = RELATIVE.exec(value)
    if (!match) {
        return null
    }
    if (!match[1]) {
        return now
    }
    return now - Number(match[1]) * UNIT_MS[match[2] as DurationUnit]
}

/** How long the explorer's window is, or null when a bound cannot be read. */
export function windowMs(from: number | string, to: number | string, now: number): number | null {
    const start = instant(from, now)
    const end = instant(to, now)
    if (start === null || end === null) {
        return null
    }
    return end - start
}

export const NO_LIMIT = 'No limit'

export function countText(value: number | null): string {
    return value === null ? NO_LIMIT : String(value)
}

export function rateText(rate: RateLimit | null): string {
    return rate === null ? NO_LIMIT : `${rate.requests} per ${formatDuration(rate.period_ms)}`
}

export function durationText(ms: number | null): string {
    return ms === null ? NO_LIMIT : formatDuration(ms)
}

export type LimitKey =
    | 'max_concurrent'
    | 'max_concurrent_per_user'
    | 'rate'
    | 'rate_per_user'
    | 'timeout'
    | 'max_time_range'
    | 'max_streams'
    | 'max_streams_per_user'
    | 'max_stream_bytes_per_minute'
    | 'max_stream_targets'

const MIB = 1024 * 1024

/** What one stream may send per minute: whole MiB read as MiB, the rest as KiB. */
export function streamBytesText(bytes: number | null): string {
    if (bytes === null) {
        return NO_LIMIT
    }
    const size = bytes >= MIB && bytes % MIB === 0 ? `${bytes / MIB} MiB` : bytesText(bytes)
    return `${size} per minute`
}

export function limitText(limits: Limits, key: LimitKey): string {
    switch (key) {
        case 'max_concurrent':
        case 'max_concurrent_per_user':
        case 'max_streams':
        case 'max_streams_per_user':
        case 'max_stream_targets':
            return countText(limits[key])
        case 'max_stream_bytes_per_minute':
            return streamBytesText(limits.max_stream_bytes_per_minute)
        case 'rate':
        case 'rate_per_user':
            return rateText(limits[key])
        case 'timeout':
            return durationText(limits.timeout_ms)
        case 'max_time_range':
            return durationText(limits.max_time_range_ms)
    }
}

function effectiveText(
    effective: EffectiveGuardrails,
    key: LimitKey,
): { text: string; from: GuardrailResource } | null {
    switch (key) {
        case 'max_concurrent':
        case 'max_concurrent_per_user':
        case 'max_streams':
        case 'max_streams_per_user':
        case 'max_stream_targets': {
            const v = effective[key]
            return v ? { text: countText(v.value), from: v.from } : null
        }
        case 'max_stream_bytes_per_minute': {
            const v = effective.max_stream_bytes_per_minute
            return v ? { text: streamBytesText(v.value), from: v.from } : null
        }
        case 'rate':
        case 'rate_per_user': {
            const v = effective[key]
            return v ? { text: rateText(v.value), from: v.from } : null
        }
        case 'timeout':
            return { text: durationText(effective.timeout.value_ms), from: effective.timeout.from }
        case 'max_time_range':
            return effective.max_time_range
                ? { text: durationText(effective.max_time_range.value_ms), from: effective.max_time_range.from }
                : null
    }
}

/** The connection's value when it, not the source's own, is what applies. */
export function inEffect(
    limits: Limits,
    effective: EffectiveGuardrails,
    key: LimitKey,
): { text: string; from: GuardrailResource } | null {
    const eff = effectiveText(effective, key)
    if (!eff || eff.from.kind !== 'connection' || eff.text === limitText(limits, key)) {
        return null
    }
    return eff
}

const ENTITY_TYPES: Record<GuardrailResourceKind, string> = { connection: 'Connection', source: 'Source' }

/** What kind of entity carries the guardrails, as the Type column reads. */
export function entityType(kind: GuardrailResourceKind): string {
    return ENTITY_TYPES[kind]
}

const KIB = 1024

/** The form takes the size of an MCP answer in KiB; the server keeps bytes. */
export function bytesFromKiB(kib: number): number {
    return Math.round(kib * KIB)
}

export function kibFromBytes(bytes: number): number {
    return bytes / KIB
}

/** 65536 is "64 KiB"; a size that is not a whole number of KiB keeps two decimals. */
export function bytesText(bytes: number): string {
    const kib = kibFromBytes(bytes)
    return `${Number.isInteger(kib) ? kib : Number(kib.toFixed(2))} KiB`
}

export type McpLogKey = 'mcp_logs_max_rows' | 'mcp_logs_max_bytes'

/** A row count or a size, as the MCP log limits read. */
export function mcpLogValueText(key: McpLogKey, value: number): string {
    return key === 'mcp_logs_max_rows' ? String(value) : bytesText(value)
}

/**
 * What a connection or source says about an MCP log limit. Unset is the
 * server's maximum, named when the server told the page what it is.
 */
export function mcpLogText(key: McpLogKey, value: number | null, serverMax: number): string {
    if (value !== null) {
        return mcpLogValueText(key, value)
    }
    return serverMax > 0 ? `Server maximum (${mcpLogValueText(key, serverMax)})` : 'Server maximum'
}

/** The connection's MCP log limit when it, not the source's own, is what applies. */
export function mcpLogInEffect(
    limits: Limits,
    effective: EffectiveGuardrails,
    key: McpLogKey,
): { text: string; from: GuardrailResource } | null {
    const eff = effective[key]
    if (!eff.from || eff.from.kind !== 'connection' || eff.value === limits[key]) {
        return null
    }
    return { text: mcpLogValueText(key, eff.value), from: eff.from }
}
