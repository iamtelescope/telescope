import { describe, expect, it } from 'vitest'

import type { GuardrailOverride, Limits } from '@/api/guardrails'
import { bodyFromDraft, draftFromOverride, overrideText } from './overrideForm'

const base: Limits = {
    max_concurrent: null,
    max_concurrent_per_user: 10,
    rate: null,
    rate_per_user: { requests: 2, period_ms: 3_600_000 },
    timeout_ms: 60_000,
    max_time_range_ms: null,
    mcp_logs_max_rows: null,
    mcp_logs_max_bytes: null,
    max_streams: null,
    max_streams_per_user: 3,
    max_stream_bytes_per_minute: null,
    max_stream_targets: 50,
}

const override = (patch: Partial<GuardrailOverride>): GuardrailOverride => ({
    resource: { kind: 'source', name: 'nginx' },
    name: 'Nginx',
    subject: { kind: 'user', name: 'alice' },
    max_concurrent_per_user: null,
    rate_per_user: null,
    timeout_ms: null,
    max_time_range_ms: null,
    mcp_logs_max_rows: null,
    mcp_logs_max_bytes: null,
    max_streams_per_user: null,
    max_stream_bytes_per_minute: null,
    max_stream_targets: null,
    bypass_shared: false,
    create_time: '',
    update_time: '',
    ...patch,
})

describe('override drafts', () => {
    it('starts a new override as on the resource, with its values ready for "own"', () => {
        const d = draftFromOverride(null, base)
        expect(d.maxConcurrentPerUser).toEqual({ mode: 'inherit', value: 10 })
        expect(d.ratePerUser).toEqual({ mode: 'inherit', requests: 2, periodMs: 3_600_000 })
        expect(d.timeout).toEqual({ mode: 'inherit', ms: 60_000 })
        expect(bodyFromDraft({ ...d, subject: 'alice' })).toEqual({
            subject: 'alice',
            max_concurrent_per_user: null,
            rate_per_user: null,
            timeout_ms: null,
            max_time_range_ms: null,
            mcp_logs_max_rows: null,
            mcp_logs_max_bytes: null,
            max_streams_per_user: null,
            max_stream_bytes_per_minute: null,
            max_stream_targets: null,
            bypass_shared: false,
        })
    })

    it('reads the three states back', () => {
        const d = draftFromOverride(
            override({
                max_concurrent_per_user: 0,
                rate_per_user: { requests: 5, period_ms: 60_000 },
                max_time_range_ms: 0,
                bypass_shared: true,
            }),
            base,
        )
        expect(d.maxConcurrentPerUser.mode).toBe('none')
        expect(d.ratePerUser).toEqual({ mode: 'own', requests: 5, periodMs: 60_000 })
        expect(d.maxTimeRange.mode).toBe('none')
        const body = bodyFromDraft(d)
        expect(body.max_concurrent_per_user).toBe(0)
        expect(body.rate_per_user).toEqual({ requests: 5, period_ms: 60_000 })
        expect(body.max_time_range_ms).toBe(0)
        expect(body.bypass_shared).toBe(true)
    })

    it('sends no limit on a rate as zero requests', () => {
        const d = draftFromOverride(override({ rate_per_user: { requests: 0, period_ms: 0 } }), base)
        expect(d.ratePerUser.mode).toBe('none')
        expect(bodyFromDraft(d).rate_per_user).toEqual({ requests: 0, period_ms: 0 })
    })

    it('never turns an emptied "own" number into no limit', () => {
        const d = draftFromOverride(null, base)
        d.maxConcurrentPerUser = { mode: 'own', value: null }
        expect(bodyFromDraft(d).max_concurrent_per_user).toBe(-1)
    })

    it('has two states for an MCP log limit, with the size in KiB', () => {
        const fresh = draftFromOverride(null, { ...base, mcp_logs_max_rows: 200 })
        expect(fresh.mcpLogsMaxRows).toEqual({ mode: 'inherit', value: 200 })
        expect(fresh.mcpLogsMaxKiB).toEqual({ mode: 'inherit', value: 32 })

        const d = draftFromOverride(override({ mcp_logs_max_rows: 20, mcp_logs_max_bytes: 16_384 }), base)
        expect(d.mcpLogsMaxRows).toEqual({ mode: 'own', value: 20 })
        expect(d.mcpLogsMaxKiB).toEqual({ mode: 'own', value: 16 })
        d.mcpLogsMaxKiB.value = 8
        const body = bodyFromDraft(d)
        expect(body.mcp_logs_max_rows).toBe(20)
        expect(body.mcp_logs_max_bytes).toBe(8192)
    })

    it('has three states for the stream limits, with the data in KiB per minute', () => {
        const fresh = draftFromOverride(null, base)
        expect(fresh.maxStreamsPerUser).toEqual({ mode: 'inherit', value: 3 })
        expect(fresh.maxStreamKiBPerMinute).toEqual({ mode: 'inherit', value: 1024 })
        expect(fresh.maxStreamTargets).toEqual({ mode: 'inherit', value: 50 })

        const d = draftFromOverride(
            override({ max_streams_per_user: 0, max_stream_bytes_per_minute: 2048, max_stream_targets: 7 }),
            base,
        )
        expect(d.maxStreamsPerUser.mode).toBe('none')
        expect(d.maxStreamKiBPerMinute).toEqual({ mode: 'own', value: 2 })
        expect(d.maxStreamTargets).toEqual({ mode: 'own', value: 7 })
        const body = bodyFromDraft(d)
        expect(body.max_streams_per_user).toBe(0)
        expect(body.max_stream_bytes_per_minute).toBe(2048)
        expect(body.max_stream_targets).toBe(7)
    })

    it('never turns an emptied "own" MCP log limit into "as on"', () => {
        const d = draftFromOverride(null, base)
        d.mcpLogsMaxRows = { mode: 'own', value: null }
        d.mcpLogsMaxKiB = { mode: 'own', value: null }
        const body = bodyFromDraft(d)
        expect(body.mcp_logs_max_rows).toBe(-1)
        expect(body.mcp_logs_max_bytes).toBe(-1)
    })
})

describe('overrideText', () => {
    it('says what the override sets and nothing about the rest', () => {
        const o = override({ max_concurrent_per_user: 0, rate_per_user: { requests: 5, period_ms: 60_000 } })
        expect(overrideText(o, 'max_concurrent_per_user')).toBe('No limit')
        expect(overrideText(o, 'rate_per_user')).toBe('5 per 1 m')
        expect(overrideText(o, 'timeout')).toBeNull()
        expect(overrideText(override({ max_time_range_ms: 0 }), 'max_time_range')).toBe('No limit')
        expect(overrideText(override({ timeout_ms: 120_000 }), 'timeout')).toBe('2 m')
        expect(overrideText(o, 'mcp_logs_max_rows')).toBeNull()
        expect(overrideText(override({ mcp_logs_max_rows: 20 }), 'mcp_logs_max_rows')).toBe('20')
        expect(overrideText(override({ mcp_logs_max_bytes: 16_384 }), 'mcp_logs_max_bytes')).toBe('16 KiB')
        expect(overrideText(o, 'max_streams_per_user')).toBeNull()
        expect(overrideText(override({ max_streams_per_user: 0 }), 'max_streams_per_user')).toBe('No limit')
        expect(overrideText(override({ max_stream_targets: 9 }), 'max_stream_targets')).toBe('9')
        expect(overrideText(override({ max_stream_bytes_per_minute: 1_048_576 }), 'max_stream_bytes_per_minute')).toBe(
            '1 MiB per minute',
        )
    })
})
