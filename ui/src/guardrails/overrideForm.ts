import type { GuardrailOverride, GuardrailOverrideBody, Limits } from '@/api/guardrails'
import {
    bytesFromKiB,
    bytesText,
    durationText,
    formatDuration,
    kibFromBytes,
    NO_LIMIT,
    rateText,
    streamBytesText,
} from './limitsMath'

/** As on the connection or source, the subject's own value, or no limit. */
export type OverrideMode = 'inherit' | 'own' | 'none'

export interface OverrideDraft {
    subject: string
    maxConcurrentPerUser: { mode: OverrideMode; value: number | null }
    ratePerUser: { mode: OverrideMode; requests: number | null; periodMs: number }
    /** No "none": a query always has a timeout. */
    timeout: { mode: 'inherit' | 'own'; ms: number }
    maxTimeRange: { mode: OverrideMode; ms: number }
    /** No "none" for the two MCP log limits: an answer always has a size. */
    mcpLogsMaxRows: { mode: 'inherit' | 'own'; value: number | null }
    mcpLogsMaxKiB: { mode: 'inherit' | 'own'; value: number | null }
    maxStreamsPerUser: { mode: OverrideMode; value: number | null }
    /** In KiB per minute, as the dialog shows it. */
    maxStreamKiBPerMinute: { mode: OverrideMode; value: number | null }
    maxStreamTargets: { mode: OverrideMode; value: number | null }
    bypassShared: boolean
}

/** A value the server refuses: an emptied number in "own" must not turn into "no limit" or "as on". */
const INVALID = -1

const DEFAULT_COUNT = 10
const DEFAULT_RATE = { requests: 60, periodMs: 60_000 }
const DEFAULT_TIME_RANGE_MS = 24 * 3_600_000
const DEFAULT_MCP_ROWS = 50
const DEFAULT_MCP_KIB = 32
const DEFAULT_STREAM_KIB_PER_MINUTE = 1024
const DEFAULT_STREAM_TARGETS = 50

function mode(value: number | null): OverrideMode {
    if (value === null) {
        return 'inherit'
    }
    return value === 0 ? 'none' : 'own'
}

/**
 * The dialog's starting point. "Own" values the override does not set start
 * from the resource's, so switching a limit to "own" offers the current one.
 */
export function draftFromOverride(o: GuardrailOverride | null, base: Limits): OverrideDraft {
    const rate = o?.rate_per_user ?? null
    const baseRate = base.rate_per_user ?? { requests: DEFAULT_RATE.requests, period_ms: DEFAULT_RATE.periodMs }
    const count = o?.max_concurrent_per_user ?? null
    const range = o?.max_time_range_ms ?? null
    const rows = o?.mcp_logs_max_rows ?? null
    const bytes = o?.mcp_logs_max_bytes ?? null
    const baseBytes = base.mcp_logs_max_bytes
    const streams = o?.max_streams_per_user ?? null
    const streamBytes = o?.max_stream_bytes_per_minute ?? null
    const baseStreamBytes = base.max_stream_bytes_per_minute
    const targets = o?.max_stream_targets ?? null
    return {
        subject: o?.subject.name ?? '',
        maxConcurrentPerUser: {
            mode: mode(count),
            value: count ? count : (base.max_concurrent_per_user ?? DEFAULT_COUNT),
        },
        ratePerUser: {
            mode: rate === null ? 'inherit' : rate.requests === 0 ? 'none' : 'own',
            requests: rate && rate.requests ? rate.requests : baseRate.requests,
            periodMs: rate && rate.requests ? rate.period_ms : baseRate.period_ms,
        },
        timeout: { mode: o?.timeout_ms ? 'own' : 'inherit', ms: o?.timeout_ms ?? base.timeout_ms },
        maxTimeRange: { mode: mode(range), ms: range ? range : (base.max_time_range_ms ?? DEFAULT_TIME_RANGE_MS) },
        mcpLogsMaxRows: {
            mode: rows === null ? 'inherit' : 'own',
            value: rows ?? base.mcp_logs_max_rows ?? DEFAULT_MCP_ROWS,
        },
        mcpLogsMaxKiB: {
            mode: bytes === null ? 'inherit' : 'own',
            value:
                bytes !== null ? kibFromBytes(bytes) : baseBytes !== null ? kibFromBytes(baseBytes) : DEFAULT_MCP_KIB,
        },
        maxStreamsPerUser: {
            mode: mode(streams),
            value: streams ? streams : (base.max_streams_per_user ?? DEFAULT_COUNT),
        },
        maxStreamKiBPerMinute: {
            mode: mode(streamBytes),
            value: streamBytes
                ? kibFromBytes(streamBytes)
                : baseStreamBytes !== null
                  ? kibFromBytes(baseStreamBytes)
                  : DEFAULT_STREAM_KIB_PER_MINUTE,
        },
        maxStreamTargets: {
            mode: mode(targets),
            value: targets ? targets : (base.max_stream_targets ?? DEFAULT_STREAM_TARGETS),
        },
        bypassShared: o?.bypass_shared ?? false,
    }
}

export function bodyFromDraft(d: OverrideDraft): GuardrailOverrideBody {
    const pick = (m: OverrideMode, own: number | null): number | null => {
        if (m === 'inherit') {
            return null
        }
        return m === 'none' ? 0 : (own ?? INVALID)
    }
    let rate: GuardrailOverrideBody['rate_per_user'] = null
    if (d.ratePerUser.mode === 'none') {
        rate = { requests: 0, period_ms: 0 }
    } else if (d.ratePerUser.mode === 'own') {
        rate = { requests: d.ratePerUser.requests ?? INVALID, period_ms: d.ratePerUser.periodMs }
    }
    return {
        subject: d.subject,
        max_concurrent_per_user: pick(d.maxConcurrentPerUser.mode, d.maxConcurrentPerUser.value),
        rate_per_user: rate,
        timeout_ms: d.timeout.mode === 'own' ? d.timeout.ms : null,
        max_time_range_ms: pick(d.maxTimeRange.mode, d.maxTimeRange.ms),
        mcp_logs_max_rows: pick(d.mcpLogsMaxRows.mode, d.mcpLogsMaxRows.value),
        mcp_logs_max_bytes: pick(
            d.mcpLogsMaxKiB.mode,
            d.mcpLogsMaxKiB.value === null ? null : bytesFromKiB(d.mcpLogsMaxKiB.value),
        ),
        max_streams_per_user: pick(d.maxStreamsPerUser.mode, d.maxStreamsPerUser.value),
        max_stream_bytes_per_minute: pick(
            d.maxStreamKiBPerMinute.mode,
            d.maxStreamKiBPerMinute.value === null ? null : bytesFromKiB(d.maxStreamKiBPerMinute.value),
        ),
        max_stream_targets: pick(d.maxStreamTargets.mode, d.maxStreamTargets.value),
        bypass_shared: d.bypassShared,
    }
}

export type OverrideKey =
    | 'max_concurrent_per_user'
    | 'rate_per_user'
    | 'timeout'
    | 'max_time_range'
    | 'mcp_logs_max_rows'
    | 'mcp_logs_max_bytes'
    | 'max_streams_per_user'
    | 'max_stream_bytes_per_minute'
    | 'max_stream_targets'

function ownCount(v: number | null): string | null {
    return v === null ? null : v === 0 ? NO_LIMIT : String(v)
}

/** What the override says about one limit; null when it leaves it as on the resource. */
export function overrideText(o: GuardrailOverride, key: OverrideKey): string | null {
    switch (key) {
        case 'max_concurrent_per_user':
            return o.max_concurrent_per_user === null
                ? null
                : o.max_concurrent_per_user === 0
                  ? NO_LIMIT
                  : String(o.max_concurrent_per_user)
        case 'rate_per_user':
            return o.rate_per_user === null
                ? null
                : o.rate_per_user.requests === 0
                  ? NO_LIMIT
                  : rateText(o.rate_per_user)
        case 'timeout':
            return o.timeout_ms === null ? null : formatDuration(o.timeout_ms)
        case 'max_time_range':
            return o.max_time_range_ms === null ? null : durationText(o.max_time_range_ms || null)
        case 'mcp_logs_max_rows':
            return o.mcp_logs_max_rows === null ? null : String(o.mcp_logs_max_rows)
        case 'mcp_logs_max_bytes':
            return o.mcp_logs_max_bytes === null ? null : bytesText(o.mcp_logs_max_bytes)
        case 'max_streams_per_user':
        case 'max_stream_targets':
            return ownCount(o[key])
        case 'max_stream_bytes_per_minute':
            return o.max_stream_bytes_per_minute === null
                ? null
                : streamBytesText(o.max_stream_bytes_per_minute || null)
    }
}
