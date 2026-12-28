import { describe, expect, it } from 'vitest'

import type { DataResult, LogRow, ParsedColumn } from '@/api/explorer'
import {
    LOAD_MORE_SLOW_ROWS,
    loadMoreIsSlow,
    loadMoreSizes,
    resultNotes,
    rowsShown,
    shortReadNote,
    shownSpan,
    withNextPage,
} from './loadMore'
import { LIMITS } from './useExplorerState'

const row = (unixtime: number): LogRow => ({
    time: { unixtime, datetime: '', microseconds: '000000' },
    severity: '',
    data: {},
})

const column = (name: string) => ({ name, root_name: name, display_name: name }) as ParsedColumn

const page = (rows: LogRow[], over: Partial<DataResult> = {}): DataResult => ({
    columns: [column('body')],
    rows,
    message: null,
    warnings: [],
    stopped: '',
    next_page_token: '',
    ...over,
})

const failed = { code: 'streams_failed', message: '1 of 3 log streams could not be read.' }
const truncated = { code: 'time_group_truncated', message: 'More rows share one timestamp.' }

describe('loadMoreSizes', () => {
    it('is the list of the Rows control when the limit is one of it', () => {
        expect(loadMoreSizes(50)).toEqual(LIMITS)
    })

    it('has a limit of its own in its place', () => {
        expect(loadMoreSizes(75)).toEqual([10, 20, 50, 75, 100, 200, 500, 1000])
        expect(loadMoreSizes(5000)).toEqual([...LIMITS, 5000])
        expect(LIMITS).not.toContain(75)
    })
})

describe('loadMoreIsSlow', () => {
    it('starts at the threshold', () => {
        expect(loadMoreIsSlow(LOAD_MORE_SLOW_ROWS - 1)).toBe(false)
        expect(loadMoreIsSlow(LOAD_MORE_SLOW_ROWS)).toBe(true)
    })
})

describe('withNextPage', () => {
    it('puts the older rows under the shown ones and takes the new token', () => {
        const next = withNextPage(
            page([row(5), row(4)], { next_page_token: 'a' }),
            page([row(3)], { next_page_token: 'b' }),
        )
        expect(next?.rows.map((r) => r.time.unixtime)).toEqual([5, 4, 3])
        expect(next?.next_page_token).toBe('b')
    })

    it('drops the message of the first read and keeps every warning once', () => {
        const next = withNextPage(
            page([row(5)], { message: 'Only 1 rows are shown.', warnings: [failed] }),
            page([row(4)], { warnings: [failed, truncated] }),
        )
        expect(next?.message).toBeNull()
        expect(next?.warnings).toEqual([failed, truncated])
    })

    it('refuses a page with other columns', () => {
        expect(withNextPage(page([row(5)]), page([row(4)], { columns: [column('level')] }))).toBeNull()
    })
})

describe('resultNotes', () => {
    it('does not repeat a warning that the message already has', () => {
        const message = `${failed.message} Only 5 rows are shown.`
        expect(resultNotes({ message, warnings: [failed, truncated] })).toBe(`${message} ${truncated.message}`)
        expect(resultNotes({ message: null, warnings: [failed] })).toBe(failed.message)
        expect(resultNotes({ message: null, warnings: [] })).toBe('')
    })
})

describe('rowsShown', () => {
    it('counts against the graph when there is one', () => {
        expect(rowsShown(4455, 12500)).toBe('4,455 of 12,500 rows shown')
        expect(rowsShown(50, 50)).toBe('50 of 50 rows shown')
        expect(rowsShown(50, undefined)).toBe('50 rows shown')
        expect(rowsShown(51, 50)).toBe('51 rows shown')
    })
})

describe('shortReadNote', () => {
    it('is there only when a limit ended the read', () => {
        const rows = [row(5), row(4)]
        expect(shortReadNote({ rows, stopped: 'the time ran out' }, 1000)).toBe(
            'Only 2 of the 1,000 rows asked for were loaded: the time ran out.',
        )
        expect(shortReadNote({ rows, stopped: '' }, 1000)).toBe('')
        expect(shortReadNote({ rows, stopped: 'the time ran out' }, 2)).toBe('')
    })
})

describe('shownSpan', () => {
    it('is there only while the range has more rows', () => {
        expect(shownSpan([row(5), row(4), row(3)], true)).toEqual([5, 3])
        expect(shownSpan([row(5), row(4), row(3)], false)).toBeNull()
        expect(shownSpan([row(5)], true)).toBeNull()
    })
})
