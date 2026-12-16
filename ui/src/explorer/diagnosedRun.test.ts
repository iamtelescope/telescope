import { describe, expect, it } from 'vitest'

import { logsRun, runSummary, type DiagnosedRun } from './diagnosedRun'
import type { WindowStatus } from './windowedGraph'

describe('logsRun', () => {
    it('is nothing for a source that reports no windows', () => {
        expect(logsRun(undefined, 10)).toBeNull()
        expect(logsRun([], 10)).toBeNull()
    })

    it('sums the rows and shows no count for a failed window', () => {
        const queries = [{ id: 'q', sql: 'SELECT 1' }]
        const run = logsRun(
            [
                { from: 5, to: 9, took_ms: 20, rows: 3, failed: false, queries },
                { from: 1, to: 5, took_ms: 40, rows: 0, failed: true },
            ],
            70,
        )
        expect(run).toMatchObject({ rows: 3, elapsedMs: 70, running: false })
        expect(run?.windows[0]).toMatchObject({ status: 'done', tookMs: 20, rows: 3, queries })
        expect(run?.windows[1]).toMatchObject({ status: 'failed', tookMs: 40, rows: undefined })
    })
})

describe('runSummary', () => {
    const run = (statuses: WindowStatus[], more: Partial<DiagnosedRun> = {}): DiagnosedRun => ({
        windows: statuses.map((status) => ({ from: 0, to: 1, status })),
        elapsedMs: 1234,
        rows: 0,
        running: false,
        ...more,
    })

    it('counts the queries and says how long the run took', () => {
        expect(runSummary(run(['done']))).toBe('1 query, 1.2 s')
        expect(runSummary(run(['done', 'done', 'done', 'done']))).toBe('4 queries, 1.2 s')
    })

    it('names the failed queries in place of the time', () => {
        expect(runSummary(run(['done', 'done', 'done', 'failed', 'pending', 'pending']))).toBe('4 queries, 1 failed')
    })

    it('is empty before the end, and when nothing was sent', () => {
        expect(runSummary(null)).toBe('')
        expect(runSummary(run(['done', 'running'], { running: true }))).toBe('')
        expect(runSummary(run(['pending', 'pending']))).toBe('')
    })
})
