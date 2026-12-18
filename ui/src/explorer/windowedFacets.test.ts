import { afterEach, describe, expect, it, vi } from 'vitest'

import { fetchFacets, type FacetsParams, type FacetsResult, type LogRow } from '@/api/explorer'
import {
    countFacetsOnServer,
    facetsCountComplete,
    facetsCounted,
    haltedFacetsCount,
    mergeFacets,
    newFacetsCount,
    shownRowsStart,
    withRangeCounts,
    type FacetsCount,
} from './windowedFacets'

vi.mock('@/api/explorer', () => ({ fetchFacets: vi.fn() }))

const HOUR = 3_600_000
const MINUTE = 60_000

const facets = (total: number, values: [string | null, number, number?][], other = 0): FacetsResult => ({
    total,
    columns: [
        {
            name: 'level',
            values: values.map(([value, count, narrowed]) => ({
                value,
                count,
                ...(narrowed === undefined ? {} : { narrowed }),
            })),
            other,
            truncated: false,
        },
    ],
})

describe('shownRowsStart', () => {
    const row = (unixtime: number) => ({ time: { unixtime } }) as LogRow

    it('is the time of the oldest row, in whatever order the rows are', () => {
        expect(shownRowsStart([row(30), row(10), row(20)])).toBe(10)
        expect(shownRowsStart([])).toBeNull()
        expect(shownRowsStart([row(0)]), 'a row with no time').toBeNull()
    })
})

describe('mergeFacets', () => {
    it('sums the values, most rows first, and the rest', () => {
        const merged = mergeFacets(
            facets(10, [
                ['info', 6],
                ['error', 3],
            ]),
            facets(
                20,
                [
                    ['error', 9],
                    [null, 5],
                ],
                6,
            ),
        )
        expect(merged.total).toBe(30)
        expect(merged.columns[0].values).toEqual([
            { value: 'error', count: 12 },
            { value: 'info', count: 6 },
            { value: null, count: 5 },
        ])
        expect(merged.columns[0].other).toBe(6)
    })

    it('sums the narrowed counts, and a span without them counts as none', () => {
        const merged = mergeFacets(facets(10, [['info', 6, 2]]), facets(5, [['info', 4]]))
        expect(merged.columns[0].values).toEqual([{ value: 'info', count: 10, narrowed: 2 }])
    })

    it('keeps the keys of a Map column apart, and a key that only one span has', () => {
        const key = (name: string, count: number): FacetsResult => ({
            total: count,
            columns: [{ name: 'attrs', key: name, values: [{ value: 'x', count }], other: 0, truncated: false }],
            more_keys: ['attrs'],
        })
        const merged = mergeFacets(mergeFacets(key('a', 1), key('b', 2)), key('a', 3))
        expect(merged.columns.map((c) => [c.key, c.values[0].count])).toEqual([
            ['a', 4],
            ['b', 2],
        ])
        expect(merged.more_keys).toEqual(['attrs'])
    })
})

describe('withRangeCounts', () => {
    it('takes the order of the count, and marks the values that the rows did not have', () => {
        const shown = facets(3, [
            ['warn', 2],
            ['info', 1],
            ['gone', 1],
        ])
        const counted = facets(
            100,
            [
                ['info', 60],
                ['error', 30],
                ['warn', 8],
            ],
            2,
        )
        const merged = withRangeCounts(shown, counted)
        expect(merged.total).toBe(100)
        expect(merged.columns[0].other).toBe(2)
        expect(merged.columns[0].values).toEqual([
            { value: 'info', count: 60 },
            { value: 'error', count: 30, fresh: true },
            { value: 'warn', count: 8 },
        ])
    })

    it('marks a facet that the rows did not give as new, not its values', () => {
        const counted: FacetsResult = {
            total: 5,
            columns: [
                ...facets(5, [['info', 5]]).columns,
                { name: 'at', values: [{ value: '2026', count: 5 }], other: 0, truncated: false },
            ],
        }
        const merged = withRangeCounts(facets(1, [['info', 1]]), counted)
        expect(merged.columns[0].fresh).toBeUndefined()
        expect(merged.columns[1]).toMatchObject({ name: 'at', fresh: true, values: [{ value: '2026', count: 5 }] })
    })
})

describe('countFacetsOnServer', () => {
    const params = { from: 'now-1d', to: 'now', context_columns: {} } as FacetsParams
    const request = { slug: 's', params, anchor: 24 * HOUR - MINUTE }
    const window = (from: number, to: number, failed = false) => ({ from, to, took_ms: 5, rows: 1, failed })
    const ok = (result: FacetsResult, from: number, to: number, stopped?: string) =>
        ({
            aborted: false,
            result: true,
            errors: [],
            validation: { result: true, fields: {}, non_field: [] },
            data: { facets: result, from, to, range_from: 0, windows: [window(from, to)], stopped },
        }) as unknown as Awaited<ReturnType<typeof fetchFacets>>
    const failed = {
        aborted: false,
        result: false,
        errors: ['too slow'],
        data: { windows: [window(0, HOUR, true)] },
    } as unknown as Awaited<ReturnType<typeof fetchFacets>>
    const run = (before: FacetsCount) => countFacetsOnServer(request, before, new AbortController().signal)

    afterEach(() => vi.mocked(fetchFacets).mockReset())

    it('asks for the whole range once, with the time of the oldest row on screen', async () => {
        vi.mocked(fetchFacets).mockResolvedValue(ok(facets(7, [['info', 7]]), 0, 24 * HOUR))
        const count = await run(newFacetsCount(0, 24 * HOUR))
        expect(vi.mocked(fetchFacets)).toHaveBeenCalledTimes(1)
        expect(vi.mocked(fetchFacets).mock.calls[0][1]).toMatchObject({
            from: 0,
            to: 24 * HOUR,
            facet_windows: true,
            facet_anchor: 24 * HOUR - MINUTE,
        })
        expect(count && facetsCountComplete(count)).toBe(true)
        expect(count?.running).toBe(false)
        expect(count?.facets?.total).toBe(7)
        expect(count?.windows).toHaveLength(1)
    })

    it('goes on from where the server stopped, and adds to what is counted', async () => {
        vi.mocked(fetchFacets)
            .mockResolvedValueOnce(ok(facets(3, [['info', 3]]), 23 * HOUR, 24 * HOUR))
            .mockResolvedValueOnce(ok(facets(4, [['info', 4]]), 0, 23 * HOUR))
        const stopped = await run(newFacetsCount(0, 24 * HOUR))
        expect(stopped && facetsCounted(stopped)).toBe(true)
        expect(stopped && facetsCountComplete(stopped)).toBe(false)
        expect(stopped?.from).toBe(23 * HOUR)

        const more = await run(stopped as FacetsCount)
        const sent = vi.mocked(fetchFacets).mock.calls[1][1]
        expect([sent.from, sent.to]).toEqual([0, 23 * HOUR])
        expect(sent.facet_anchor, 'only the first count starts at the rows on screen').toBeUndefined()
        expect(more && facetsCountComplete(more)).toBe(true)
        expect(more?.facets?.total).toBe(7)
        expect(more?.facets?.columns[0].values).toEqual([{ value: 'info', count: 7 }])
        expect(more?.windows).toHaveLength(2)
    })

    it('keeps what is counted when a later request fails, and drops the failed part on the next try', async () => {
        vi.mocked(fetchFacets)
            .mockResolvedValueOnce(ok(facets(3, [['info', 3]]), HOUR, 24 * HOUR))
            .mockResolvedValueOnce(failed)
            .mockResolvedValueOnce(ok(facets(1, [['info', 1]]), 0, HOUR))
        const first = (await run(newFacetsCount(0, 24 * HOUR))) as FacetsCount
        const broken = (await run(first)) as FacetsCount
        expect(broken.error).toBe('too slow')
        expect(broken.from).toBe(HOUR)
        expect(broken.facets?.total).toBe(3)
        expect(broken.windows.map(({ status }) => status)).toEqual(['done', 'failed'])
        expect(broken.windows[1].error).toBe('too slow')

        const again = (await run(broken)) as FacetsCount
        expect(again.error).toBe('')
        expect(facetsCountComplete(again)).toBe(true)
        expect(again.windows.map(({ status }) => status)).toEqual(['done', 'done'])
    })

    it('says why the server stopped after the first part', async () => {
        vi.mocked(fetchFacets).mockResolvedValue(ok(facets(3, [['info', 3]]), HOUR, 24 * HOUR, 'the time ran out'))
        const count = await run(newFacetsCount(0, 24 * HOUR))
        expect(count?.error).toBe('the time ran out')
        expect(count?.facets?.total).toBe(3)
    })

    it('counts nothing when the request is cancelled', async () => {
        vi.mocked(fetchFacets).mockResolvedValue({ aborted: true } as unknown as Awaited<
            ReturnType<typeof fetchFacets>
        >)
        expect(await run(newFacetsCount(0, 24 * HOUR))).toBeNull()
        expect(haltedFacetsCount(newFacetsCount(0, 24 * HOUR)).running).toBe(false)
    })
})
