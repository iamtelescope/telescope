import { describe, expect, it } from 'vitest'

import type { EffectiveGuardrails, Limits, QuotaCounter } from '@/api/guardrails'
import {
    bytesFromKiB,
    bytesText,
    countText,
    entityType,
    durationText,
    fillLevel,
    inEffect,
    limitText,
    formatDuration,
    joinDuration,
    kibFromBytes,
    mcpLogInEffect,
    mcpLogText,
    quotaLevel,
    rateText,
    splitDuration,
    streamBytesText,
    windowMs,
} from './limitsMath'

const counter = (used: number, limit: number): QuotaCounter => ({
    resource: { kind: 'source', name: 'nginx' },
    counter: 'concurrent_per_user',
    used,
    limit,
    period_ms: null,
    reset_in_ms: null,
})

describe('durations', () => {
    it('splits into the largest whole unit', () => {
        expect(splitDuration(60_000)).toEqual({ value: 1, unit: 'm' })
        expect(splitDuration(3_600_000)).toEqual({ value: 1, unit: 'h' })
        expect(splitDuration(86_400_000)).toEqual({ value: 1, unit: 'd' })
        expect(splitDuration(90_000)).toEqual({ value: 90, unit: 's' })
        expect(splitDuration(5_400_000)).toEqual({ value: 90, unit: 'm' })
        expect(splitDuration(30_000)).toEqual({ value: 30, unit: 's' })
    })

    it('joins back to milliseconds', () => {
        expect(joinDuration(90, 'm')).toBe(5_400_000)
        expect(joinDuration(1.5, 's')).toBe(1_500)
        expect(joinDuration(splitDuration(7_200_000).value, splitDuration(7_200_000).unit)).toBe(7_200_000)
    })

    it('formats the way the form reads', () => {
        expect(formatDuration(60_000)).toBe('1 m')
        expect(formatDuration(300_000)).toBe('5 m')
        expect(formatDuration(45_000)).toBe('45 s')
    })
})

describe('fill levels', () => {
    it('warns under a fifth left and is danger when spent', () => {
        expect(fillLevel(0, 10)).toBe('ok')
        expect(fillLevel(8, 10)).toBe('ok')
        expect(fillLevel(9, 10)).toBe('warning')
        expect(fillLevel(10, 10)).toBe('danger')
        expect(fillLevel(0, 1)).toBe('ok')
    })

    it('takes the fullest counter', () => {
        expect(quotaLevel([])).toBe('ok')
        expect(quotaLevel([counter(1, 10), counter(9, 10)])).toBe('warning')
        expect(quotaLevel([counter(9, 10), counter(3, 3)])).toBe('danger')
    })
})

describe('windowMs', () => {
    const now = 1_000_000_000

    it('reads relative bounds against now', () => {
        expect(windowMs('now-15m', 'now', now)).toBe(900_000)
        expect(windowMs('now-2h', 'now-1h', now)).toBe(3_600_000)
        expect(windowMs('now-7d', 'now', now)).toBe(604_800_000)
    })

    it('reads absolute and mixed bounds', () => {
        expect(windowMs(now - 5_000, now, now)).toBe(5_000)
        expect(windowMs(now - 60_000, 'now', now)).toBe(60_000)
    })

    it('gives up on a bound it cannot read', () => {
        expect(windowMs('yesterday', 'now', now)).toBeNull()
    })
})

describe('limit texts', () => {
    it('names an unset limit', () => {
        expect(countText(null)).toBe('No limit')
        expect(countText(10)).toBe('10')
        expect(rateText(null)).toBe('No limit')
        expect(rateText({ requests: 60, period_ms: 60_000 })).toBe('60 per 1 m')
        expect(durationText(null)).toBe('No limit')
        expect(durationText(30_000)).toBe('30 s')
    })
})

describe('inEffect', () => {
    const own: Limits = {
        max_concurrent: null,
        max_concurrent_per_user: 10,
        rate: null,
        rate_per_user: { requests: 60, period_ms: 60_000 },
        timeout_ms: 60_000,
        max_time_range_ms: null,
        mcp_logs_max_rows: 200,
        mcp_logs_max_bytes: null,
        max_streams: null,
        max_streams_per_user: 3,
        max_stream_bytes_per_minute: null,
        max_stream_targets: 50,
    }
    const conn = { kind: 'connection' as const, name: 'ch' }
    const src = { kind: 'source' as const, name: 'nginx' }
    const effective: EffectiveGuardrails = {
        max_concurrent: { value: 50, from: conn },
        max_concurrent_per_user: { value: 10, from: src },
        rate: null,
        rate_per_user: { value: { requests: 60, period_ms: 60_000 }, from: src },
        timeout: { value_ms: 30_000, from: conn },
        max_time_range: null,
        mcp_logs_max_rows: { value: 100, from: conn },
        mcp_logs_max_bytes: { value: 131_072, from: null },
        max_streams: null,
        max_streams_per_user: { value: 2, from: conn },
        max_stream_bytes_per_minute: { value: 65_536, from: conn },
        max_stream_targets: { value: 50, from: src },
    }

    it('names the connection when its value is what applies', () => {
        expect(inEffect(own, effective, 'max_concurrent')).toEqual({ text: '50', from: conn })
        expect(inEffect(own, effective, 'timeout')).toEqual({ text: '30 s', from: conn })
    })

    it('names the connection for an MCP log limit it lowers, and not the server', () => {
        expect(mcpLogInEffect(own, effective, 'mcp_logs_max_rows')).toEqual({ text: '100', from: conn })
        expect(mcpLogInEffect(own, effective, 'mcp_logs_max_bytes')).toBeNull()
    })

    it('names the connection for a stream limit it sets', () => {
        expect(inEffect(own, effective, 'max_streams_per_user')).toEqual({ text: '2', from: conn })
        expect(inEffect(own, effective, 'max_stream_bytes_per_minute')).toEqual({
            text: '64 KiB per minute',
            from: conn,
        })
        expect(inEffect(own, effective, 'max_stream_targets')).toBeNull()
        expect(inEffect(own, effective, 'max_streams')).toBeNull()
    })

    it('reads the stream data per minute in MiB when it is whole', () => {
        expect(streamBytesText(null)).toBe('No limit')
        expect(streamBytesText(2 * 1_048_576)).toBe('2 MiB per minute')
        expect(streamBytesText(1536)).toBe('1.5 KiB per minute')
    })

    it('says nothing when the source value applies or nothing does', () => {
        expect(inEffect(own, effective, 'max_concurrent_per_user')).toBeNull()
        expect(inEffect(own, effective, 'rate_per_user')).toBeNull()
        expect(inEffect(own, effective, 'rate')).toBeNull()
        expect(inEffect(own, effective, 'max_time_range')).toBeNull()
    })

    it('reads every limit as text', () => {
        expect(limitText(own, 'rate_per_user')).toBe('60 per 1 m')
        expect(limitText(own, 'max_concurrent')).toBe('No limit')
        expect(limitText(own, 'timeout')).toBe('1 m')
    })
})

describe('entityType', () => {
    it('names the kind of entity', () => {
        expect(entityType('connection')).toBe('Connection')
        expect(entityType('source')).toBe('Source')
    })
})

describe('MCP log limits', () => {
    it('converts between KiB and bytes', () => {
        expect(bytesFromKiB(32)).toBe(32_768)
        expect(bytesFromKiB(1.5)).toBe(1536)
        expect(kibFromBytes(131_072)).toBe(128)
        expect(bytesText(65_536)).toBe('64 KiB')
        expect(bytesText(1500)).toBe('1.46 KiB')
    })

    it('reads an unset limit as the maximum of the server', () => {
        expect(mcpLogText('mcp_logs_max_rows', 200, 500)).toBe('200')
        expect(mcpLogText('mcp_logs_max_rows', null, 500)).toBe('Server maximum (500)')
        expect(mcpLogText('mcp_logs_max_bytes', null, 131_072)).toBe('Server maximum (128 KiB)')
        expect(mcpLogText('mcp_logs_max_bytes', 32_768, 131_072)).toBe('32 KiB')
        expect(mcpLogText('mcp_logs_max_rows', null, 0)).toBe('Server maximum')
    })
})
