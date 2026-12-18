import { afterEach, describe, expect, it, vi } from 'vitest'

import { fetchGraphData } from '@/api/explorer'
import {
    cancelled,
    graphWindows,
    loadWindowedGraph,
    mergeGraphs,
    retryWindow,
    uncountedSpans,
    withPrevious,
    type WindowedGraph,
} from './windowedGraph'

vi.mock('@/api/explorer', () => ({ fetchGraphData: vi.fn() }))

const HOUR = 3_600_000

describe('graphWindows', () => {
    it('covers the range from new to old without gaps, and no window is too long', () => {
        const to = 1_800_000_000_000
        const from = to - 7 * 24 * HOUR
        const windows = graphWindows(from, to, HOUR)
        expect(windows).toHaveLength(11)
        expect(windows[0]).toEqual({ from: to - HOUR, to })
        expect(windows[windows.length - 1].from).toBe(from)
        windows.slice(1).forEach((w, i) => expect(w.to).toBe(windows[i].from))
        expect(Math.max(...windows.map((w) => w.to - w.from))).toBeLessThanOrEqual((to - from) / 8)
    })

    it('reads a range up to the first window at once', () => {
        expect(graphWindows(0, HOUR, HOUR)).toEqual([{ from: 0, to: HOUR }])
        expect(graphWindows(0, HOUR + 1, HOUR)).toHaveLength(2)
    })
})

describe('mergeGraphs', () => {
    it('sums an interval that two windows share, and keeps the groups apart', () => {
        const merged = mergeGraphs(
            [
                { timestamps: [10, 15, 20], data: { api: [2, 0, 5] }, total: 7 },
                { timestamps: [5, 10, 15], data: { api: [0, 3, 0], web: [1, 0, 0] }, total: 4 },
            ],
            5,
            25,
        )
        expect(merged).toEqual({
            timestamps: [5, 10, 20, 25],
            data: { api: [0, 5, 5, 0], web: [1, 0, 0, 0] },
            total: 11,
        })
    })
})

describe('withPrevious', () => {
    it('keeps the old bars only where nothing is counted, and never adds them to new ones', () => {
        const fresh = { timestamps: [10, 20, 30], data: { api: [1, 7, 8] }, total: 16 }
        const old = { timestamps: [0, 10, 20], data: { api: [0, 5, 6], web: [4, 0, 9] }, total: 24 }
        expect(withPrevious(fresh, old, [[5, 15]], 5, 40)).toEqual({
            timestamps: [5, 10, 20, 30, 40],
            data: { api: [0, 5, 7, 8, 0] },
            total: 16,
        })
    })
})

describe('uncountedSpans', () => {
    it('joins neighbours and leaves counted windows out', () => {
        expect(
            uncountedSpans([
                { from: 40, to: 50, status: 'running' },
                { from: 30, to: 40, status: 'done' },
                { from: 20, to: 30, status: 'failed' },
                { from: 0, to: 20, status: 'pending' },
            ]),
        ).toEqual([
            [40, 50],
            [0, 30],
        ])
    })
})

describe('loadWindowedGraph', () => {
    const params = { from: 0, to: 0, group_by: '', context_columns: {} }
    const answer = (errors: string[] = []) => ({
        result: errors.length === 0,
        errors,
        aborted: false,
        validation: { result: true, fields: {}, non_field: [] },
        data: { timestamps: [1], data: { Rows: [1] }, total: 1 },
    })
    const request = (parallel: number) => ({ slug: 's', params, from: 1, to: 24 * HOUR, parallel })
    const load = async (parallel: number) => {
        let last: WindowedGraph | undefined
        await loadWindowedGraph(request(parallel), HOUR, new AbortController().signal, (graph) => {
            last = graph
        })
        return last!
    }
    const retry = async (graph: WindowedGraph, index: number) => {
        let last: WindowedGraph | undefined
        await retryWindow(request(1), graph, index, new AbortController().signal, (next) => {
            last = next
        })
        return last!
    }

    afterEach(() => vi.mocked(fetchGraphData).mockReset())

    it('runs no more windows at once than asked, and counts all of them', async () => {
        let active = 0
        let most = 0
        vi.mocked(fetchGraphData).mockImplementation(async () => {
            most = Math.max(most, ++active)
            await new Promise((resolve) => setTimeout(resolve, 1))
            active--
            return answer() as never
        })
        const result = await load(3)
        expect(most).toBe(3)
        expect(result.running).toBe(false)
        expect(result.windows.every(({ status }) => status === 'done')).toBe(true)
        expect(result.graph.total).toBe(result.windows.length)
    })

    it('keeps the queries of a window, of a failed one too', async () => {
        const queries = [{ id: 'q1', sql: 'SELECT 1' }]
        const ok = answer()
        const failed = answer(['timeout'])
        vi.mocked(fetchGraphData)
            .mockResolvedValueOnce({ ...ok, data: { ...ok.data, queries } } as never)
            .mockResolvedValueOnce({ ...failed, data: { queries: [{ id: 'q2', sql: 'SELECT 2' }] } } as never)
        const { windows } = await load(1)
        expect(windows[0].queries).toEqual(queries)
        expect(windows[1]).toMatchObject({ error: 'timeout', queries: [{ id: 'q2', sql: 'SELECT 2' }] })
        expect(windows[2].queries).toBeUndefined()
    })

    it('starts no window after a failure and keeps what is counted', async () => {
        vi.mocked(fetchGraphData)
            .mockResolvedValueOnce(answer() as never)
            .mockResolvedValueOnce(answer(['timeout']) as never)
        const result = await load(1)
        expect(result.windows.slice(0, 3).map(({ status }) => status)).toEqual(['done', 'failed', 'pending'])
        expect(result).toMatchObject({ running: false, error: 'timeout', graph: { total: 1 } })
    })

    it('retries a failed window with its own bounds, then counts the rest', async () => {
        vi.mocked(fetchGraphData)
            .mockResolvedValueOnce(answer() as never)
            .mockResolvedValueOnce(answer(['timeout']) as never)
            .mockResolvedValue(answer() as never)
        const failed = await load(1)
        const result = await retry(failed, 1)
        const [, , retried] = vi.mocked(fetchGraphData).mock.calls
        expect(retried[1]).toMatchObject({ from: failed.windows[1].from, to: failed.windows[1].to, step_from: 1 })
        expect(result.windows.every(({ status }) => status === 'done')).toBe(true)
        expect(result).toMatchObject({ running: false, error: '', graph: { total: result.windows.length } })
        expect(vi.mocked(fetchGraphData)).toHaveBeenCalledTimes(result.windows.length + 1)
    })

    it('sends nothing else when the retry fails too', async () => {
        vi.mocked(fetchGraphData)
            .mockResolvedValueOnce(answer() as never)
            .mockResolvedValueOnce(answer(['timeout']) as never)
            .mockResolvedValueOnce(answer(['again']) as never)
        const result = await retry(await load(1), 1)
        expect(vi.mocked(fetchGraphData)).toHaveBeenCalledTimes(3)
        expect(result).toMatchObject({ running: false, error: 'again', graph: { total: 1 } })
    })

    it('leaves a retried window failed after a cancel, and others not counted', () => {
        const run = {
            graph: { timestamps: [], data: {}, total: 0 },
            windows: [
                { from: 2, to: 3, status: 'running' as const, error: 'timeout' },
                { from: 1, to: 2, status: 'running' as const },
            ],
            elapsedMs: 1,
            running: true,
            error: '',
        }
        expect(cancelled(run).windows.map(({ status }) => status)).toEqual(['failed', 'pending'])
    })
})
