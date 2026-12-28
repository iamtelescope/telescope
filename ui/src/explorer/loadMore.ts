import type { DataPage, DataParams, DataResult, LogRow, ReadWarning } from '@/api/explorer'
import { LIMITS } from './useExplorerState'

/** With this many rows on screen, every further load can slow the browser down. */
export const LOAD_MORE_SLOW_ROWS = 10_000

/**
 * The query whose rows are on screen, as it was sent. Load more reads this and
 * never the controls: they may have been edited since.
 */
export interface ExecutedQuery {
    params: DataParams
    /** Where the next, older rows start; empty when the range has no more. */
    nextPageToken: string
    /** Why the last read gave fewer rows than asked for, see `shortReadNote`. */
    shortRead: string
}

/** The sizes of the Rows control, with the limit of the query when it is not one of them. */
export function loadMoreSizes(limit: number): number[] {
    return LIMITS.includes(limit) ? LIMITS : [...LIMITS, limit].sort((a, b) => a - b)
}

export function loadMoreIsSlow(rows: number): boolean {
    return rows >= LOAD_MORE_SLOW_ROWS
}

function mergeWarnings(shown: ReadWarning[], next: ReadWarning[]): ReadWarning[] {
    const known = new Set(shown.map(({ message }) => message))
    return [...shown, ...next.filter(({ message }) => !known.has(message))]
}

/**
 * The rows on screen with the next page under them, or null when the page has
 * other columns: the source was changed after the query ran, and its rows do
 * not fit the table.
 */
export function withNextPage(shown: DataResult, next: DataPage): DataResult | null {
    if (JSON.stringify(shown.columns) !== JSON.stringify(next.columns)) {
        return null
    }
    return {
        ...shown,
        rows: [...shown.rows, ...next.rows],
        // It says where the first read stopped, and the rows now go past that.
        message: null,
        warnings: mergeWarnings(shown.warnings, next.warnings),
        stopped: next.stopped,
        next_page_token: next.next_page_token,
    }
}

/** What the server says about the rows on screen, each thing once. */
export function resultNotes({ message, warnings }: Pick<DataResult, 'message' | 'warnings'>): string {
    const rest = warnings.map((warning) => warning.message).filter((text) => !message?.includes(text))
    return [message, ...rest].filter(Boolean).join(' ')
}

const count = (n: number) => n.toLocaleString('en-US')

/** How much of what matches is on screen. The total is the one of the graph: undefined without a graph. */
export function rowsShown(rows: number, total: number | undefined): string {
    // Rows written after the graph was counted can take the table past its total.
    return total === undefined || total < rows
        ? `${count(rows)} rows shown`
        : `${count(rows)} of ${count(total)} rows shown`
}

/** Says why a read gave fewer rows than asked for, when a limit ended it and not the range. */
export function shortReadNote({ rows, stopped }: Pick<DataPage, 'rows' | 'stopped'>, asked: number): string {
    return stopped && rows.length < asked
        ? `Only ${count(rows.length)} of the ${count(asked)} rows asked for were loaded: ${stopped}.`
        : ''
}

/** The span of the rows on screen, or null when they are all the rows of the range. */
export function shownSpan(rows: LogRow[], hasMore: boolean): [number, number] | null {
    if (rows.length <= 1 || !hasMore) {
        return null
    }
    return [rows[0].time.unixtime, rows[rows.length - 1].time.unixtime]
}
