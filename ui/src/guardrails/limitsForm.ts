import type { Limits } from '@/api/guardrails'
import { bytesFromKiB, kibFromBytes } from './limitsMath'

/**
 * One limit as the form holds it. `on` false is "no limit"; the value stays,
 * so switching the limit back on brings back what was typed instead of a blank.
 */
export interface CountDraft {
    on: boolean
    value: number | null
}

export interface RateDraft {
    on: boolean
    requests: number | null
    periodMs: number
}

export interface DurationDraft {
    on: boolean
    ms: number
}

export interface LimitsDraft {
    maxConcurrent: CountDraft
    maxConcurrentPerUser: CountDraft
    rate: RateDraft
    ratePerUser: RateDraft
    /** Always on: a query always has a timeout. */
    timeoutMs: number
    maxTimeRange: DurationDraft
    /** Empty is the server's maximum. */
    mcpLogsMaxRows: number | null
    /** In KiB, as the form shows it; empty is the server's maximum. */
    mcpLogsMaxKiB: number | null
    maxStreams: CountDraft
    maxStreamsPerUser: CountDraft
    /** In KiB per minute, as the form shows it. */
    maxStreamKiBPerMinute: CountDraft
    maxStreamTargets: CountDraft
}

const DEFAULT_COUNT = 10
const DEFAULT_RATE = { requests: 60, periodMs: 60_000 }
const DEFAULT_TIME_RANGE_MS = 24 * 3_600_000
const DEFAULT_STREAM_KIB_PER_MINUTE = 1024

function count(value: number | null): CountDraft {
    return value === null ? { on: false, value: DEFAULT_COUNT } : { on: true, value }
}

export function draftFromLimits(l: Limits): LimitsDraft {
    return {
        maxConcurrent: count(l.max_concurrent),
        maxConcurrentPerUser: count(l.max_concurrent_per_user),
        rate: l.rate
            ? { on: true, requests: l.rate.requests, periodMs: l.rate.period_ms }
            : { on: false, ...DEFAULT_RATE },
        ratePerUser: l.rate_per_user
            ? { on: true, requests: l.rate_per_user.requests, periodMs: l.rate_per_user.period_ms }
            : { on: false, ...DEFAULT_RATE },
        timeoutMs: l.timeout_ms,
        maxTimeRange:
            l.max_time_range_ms === null
                ? { on: false, ms: DEFAULT_TIME_RANGE_MS }
                : { on: true, ms: l.max_time_range_ms },
        mcpLogsMaxRows: l.mcp_logs_max_rows,
        mcpLogsMaxKiB: l.mcp_logs_max_bytes === null ? null : kibFromBytes(l.mcp_logs_max_bytes),
        maxStreams: count(l.max_streams),
        maxStreamsPerUser: count(l.max_streams_per_user),
        maxStreamKiBPerMinute:
            l.max_stream_bytes_per_minute === null
                ? { on: false, value: DEFAULT_STREAM_KIB_PER_MINUTE }
                : { on: true, value: kibFromBytes(l.max_stream_bytes_per_minute) },
        maxStreamTargets: count(l.max_stream_targets),
    }
}

/**
 * The body of the PATCH, which replaces the whole set. An emptied number is
 * sent as 0 rather than dropped, so the server answers with an error on that
 * field instead of the limit quietly going away. The two MCP log limits are
 * the exception: empty is their "server's maximum".
 */
export function limitsFromDraft(d: LimitsDraft): Limits {
    const countOf = (c: CountDraft) => (c.on ? (c.value ?? 0) : null)
    const rateOf = (r: RateDraft) => (r.on ? { requests: r.requests ?? 0, period_ms: r.periodMs } : null)
    return {
        max_concurrent: countOf(d.maxConcurrent),
        max_concurrent_per_user: countOf(d.maxConcurrentPerUser),
        rate: rateOf(d.rate),
        rate_per_user: rateOf(d.ratePerUser),
        timeout_ms: d.timeoutMs,
        max_time_range_ms: d.maxTimeRange.on ? d.maxTimeRange.ms : null,
        mcp_logs_max_rows: d.mcpLogsMaxRows,
        mcp_logs_max_bytes: d.mcpLogsMaxKiB === null ? null : bytesFromKiB(d.mcpLogsMaxKiB),
        max_streams: countOf(d.maxStreams),
        max_streams_per_user: countOf(d.maxStreamsPerUser),
        max_stream_bytes_per_minute: d.maxStreamKiBPerMinute.on
            ? bytesFromKiB(d.maxStreamKiBPerMinute.value ?? 0)
            : null,
        max_stream_targets: countOf(d.maxStreamTargets),
    }
}
