import { describe, expect, it } from 'vitest'

import type { Limits } from '@/api/guardrails'
import { draftFromLimits, limitsFromDraft } from './limitsForm'

const sourceDefaults: Limits = {
    max_concurrent: null,
    max_concurrent_per_user: 10,
    rate: null,
    rate_per_user: null,
    timeout_ms: 60_000,
    max_time_range_ms: null,
    mcp_logs_max_rows: null,
    mcp_logs_max_bytes: null,
    max_streams: null,
    max_streams_per_user: 3,
    max_stream_bytes_per_minute: null,
    max_stream_targets: 50,
}

describe('limits form', () => {
    it('round-trips what the server sends', () => {
        const full: Limits = {
            max_concurrent: 20,
            max_concurrent_per_user: 5,
            rate: { requests: 1000, period_ms: 3_600_000 },
            rate_per_user: { requests: 60, period_ms: 60_000 },
            timeout_ms: 30_000,
            max_time_range_ms: 86_400_000,
            mcp_logs_max_rows: 200,
            mcp_logs_max_bytes: 65_536,
            max_streams: 40,
            max_streams_per_user: 2,
            max_stream_bytes_per_minute: 1_048_576,
            max_stream_targets: 100,
        }
        expect(limitsFromDraft(draftFromLimits(full))).toEqual(full)
        expect(limitsFromDraft(draftFromLimits(sourceDefaults))).toEqual(sourceDefaults)
    })

    it('keeps a value while the limit is off, and sends null for it', () => {
        const draft = draftFromLimits(sourceDefaults)
        expect(draft.maxConcurrent).toEqual({ on: false, value: 10 })
        draft.maxConcurrentPerUser.on = false
        expect(limitsFromDraft(draft).max_concurrent_per_user).toBeNull()
        draft.maxConcurrentPerUser.on = true
        expect(limitsFromDraft(draft).max_concurrent_per_user).toBe(10)
    })

    it('sends an emptied number as 0 for the server to reject', () => {
        const draft = draftFromLimits(sourceDefaults)
        draft.maxConcurrentPerUser.value = null
        expect(limitsFromDraft(draft).max_concurrent_per_user).toBe(0)
    })

    it('takes the MCP answer size in KiB and sends bytes', () => {
        const draft = draftFromLimits({ ...sourceDefaults, mcp_logs_max_rows: 100, mcp_logs_max_bytes: 32_768 })
        expect(draft.mcpLogsMaxRows).toBe(100)
        expect(draft.mcpLogsMaxKiB).toBe(32)
        draft.mcpLogsMaxKiB = 48
        expect(limitsFromDraft(draft).mcp_logs_max_bytes).toBe(49_152)
    })

    it('takes the stream data in KiB per minute and sends bytes', () => {
        const draft = draftFromLimits(sourceDefaults)
        expect(draft.maxStreamKiBPerMinute).toEqual({ on: false, value: 1024 })
        expect(draft.maxStreamsPerUser).toEqual({ on: true, value: 3 })
        expect(limitsFromDraft(draft).max_stream_bytes_per_minute).toBeNull()
        draft.maxStreamKiBPerMinute = { on: true, value: 512 }
        expect(limitsFromDraft(draft).max_stream_bytes_per_minute).toBe(524_288)
        draft.maxStreamTargets.value = null
        expect(limitsFromDraft(draft).max_stream_targets).toBe(0)
    })

    it('sends an emptied MCP log limit as null: the maximum of the server', () => {
        const draft = draftFromLimits({ ...sourceDefaults, mcp_logs_max_rows: 100, mcp_logs_max_bytes: 32_768 })
        draft.mcpLogsMaxRows = null
        draft.mcpLogsMaxKiB = null
        const sent = limitsFromDraft(draft)
        expect(sent.mcp_logs_max_rows).toBeNull()
        expect(sent.mcp_logs_max_bytes).toBeNull()
    })
})
