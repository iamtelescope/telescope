import {
    fetchFacets,
    type FacetColumnResult,
    type FacetsParams,
    type FacetsResponse,
    type FacetsResult,
    type FacetValueResult,
    type LogRow,
    type SentQuery,
} from '@/api/explorer'
import type { UIResponse } from '@/api/http'
import type { GraphWindow } from './windowedGraph'

/** Why a read of facets failed, or an empty text. */
export function facetsFailure(response: UIResponse<FacetsResponse>): string {
    if (!response.result) {
        return response.errors.join('; ') || 'Request failed'
    }
    if (!response.validation.result) {
        const fields = Object.entries(response.validation.fields).map(([field, message]) => `${field}: ${message}`)
        return [...response.validation.non_field, ...fields].join('; ') || 'invalid parameters given'
    }
    return ''
}

/** The time of the oldest row on screen, or null with no rows. */
export function shownRowsStart(rows: LogRow[]): number | null {
    let start = Infinity
    for (const row of rows) {
        if (row.time.unixtime > 0 && row.time.unixtime < start) {
            start = row.time.unixtime
        }
    }
    return Number.isFinite(start) ? start : null
}

const facetId = (facet: FacetColumnResult) => `${facet.name}\u0000${facet.key ?? '\u0000'}`

/** As the server orders them: most rows first, then by value, and the rows without one last. */
function serverOrder(a: FacetValueResult, b: FacetValueResult): number {
    if (a.count !== b.count) {
        return b.count - a.count
    }
    if (a.value === null || b.value === null) {
        return a.value === b.value ? 0 : a.value === null ? 1 : -1
    }
    return a.value < b.value ? -1 : a.value > b.value ? 1 : 0
}

function mergeFacet(a: FacetColumnResult, b: FacetColumnResult): FacetColumnResult {
    const narrowed = [...a.values, ...b.values].some((v) => v.narrowed !== undefined)
    const values = new Map<string | null, FacetValueResult>()
    for (const value of [...a.values, ...b.values]) {
        const sum = values.get(value.value)
        if (sum) {
            sum.count += value.count
            if (narrowed) {
                sum.narrowed = (sum.narrowed ?? 0) + (value.narrowed ?? 0)
            }
        } else {
            values.set(value.value, { ...value, ...(narrowed ? { narrowed: value.narrowed ?? 0 } : {}) })
        }
    }
    const narrowedOther = a.narrowed_other !== undefined || b.narrowed_other !== undefined
    return {
        name: a.name,
        ...(a.key === undefined ? {} : { key: a.key }),
        values: [...values.values()].sort(serverOrder),
        other: a.other + b.other,
        truncated: a.truncated || b.truncated,
        ...(narrowedOther ? { narrowed_other: (a.narrowed_other ?? 0) + (b.narrowed_other ?? 0) } : {}),
    }
}

/**
 * The counts of two spans of time as one. A value that one of them did not
 * list has its rows there under `other`, so its count is of the spans that
 * list it.
 */
export function mergeFacets(a: FacetsResult, b: FacetsResult): FacetsResult {
    const columns = new Map(a.columns.map((column) => [facetId(column), column]))
    for (const column of b.columns) {
        const known = columns.get(facetId(column))
        columns.set(facetId(column), known ? mergeFacet(known, column) : column)
    }
    const moreKeys = [...new Set([...(a.more_keys ?? []), ...(b.more_keys ?? [])])]
    return {
        total: a.total + b.total,
        columns: [...columns.values()],
        ...(moreKeys.length > 0 ? { more_keys: moreKeys } : {}),
    }
}

/**
 * The counts of the range in place of the ones of the rows on screen: in the
 * order of the count, most rows first, with the values and the facets that
 * the rows did not have marked as new.
 */
export function withRangeCounts(shown: FacetsResult, counted: FacetsResult): FacetsResult {
    const before = new Map(shown.columns.map((column) => [facetId(column), column]))
    return {
        ...counted,
        columns: counted.columns.map((column) => {
            const old = before.get(facetId(column))
            if (!old) {
                return { ...column, fresh: true }
            }
            const known = new Set(old.values.map(({ value }) => value))
            return {
                ...column,
                values: column.values.map((value) => (known.has(value.value) ? value : { ...value, fresh: true })),
            }
        }),
    }
}

export type FacetWindowStatus = 'done' | 'failed'

/** One part of the range that the server counted, or failed to. */
export interface FacetWindowState extends GraphWindow {
    status: FacetWindowStatus
    tookMs?: number
    rows?: number
    error?: string
    queries?: SentQuery[]
}

export interface FacetsCount {
    /** The counts of the span from `from` to `to`; null before the first answer. */
    facets: FacetsResult | null
    /** What the server sent to the database, newest first. */
    windows: FacetWindowState[]
    /** The span `facets` is of: `from` moves back with each answer, and equals `to` before the first. */
    from: number
    to: number
    /** The start of the whole range. */
    rangeFrom: number
    running: boolean
    error: string
    /** Of all the requests so far, the ones after "count more" too. */
    elapsedMs: number
}

export function newFacetsCount(from: number, to: number): FacetsCount {
    return { facets: null, windows: [], from: to, to, rangeFrom: from, running: true, error: '', elapsedMs: 0 }
}

/** What one count asks for. A later "count more" sends the same, whatever the controls say by then. */
export interface FacetsCountRequest {
    slug: string
    params: FacetsParams
    /** The time of the oldest row on screen: the first part of the count goes back to it. */
    anchor: number | null
}

export const facetsCounted = (count: FacetsCount) => count.from < count.to

export const facetsCountComplete = (count: FacetsCount) => count.from <= count.rangeFrom

/** The count as a cancel leaves it: the request in flight counted nothing. */
export function haltedFacetsCount(count: FacetsCount): FacetsCount {
    return { ...count, running: false }
}

/**
 * One request: the server counts back from where `before` stopped, part by
 * part, until the range ends or its time budget does, and answers once with
 * all of it. Null when the request was cancelled.
 */
export async function countFacetsOnServer(
    { slug, params, anchor }: FacetsCountRequest,
    before: FacetsCount,
    signal: AbortSignal,
): Promise<FacetsCount | null> {
    const began = performance.now()
    const first = !facetsCounted(before)
    const response = await fetchFacets(
        slug,
        {
            ...params,
            from: before.rangeFrom,
            to: before.from,
            facet_windows: true,
            ...(first && anchor !== null ? { facet_anchor: anchor } : {}),
        },
        signal,
    )
    if (response.aborted || signal.aborted) {
        return null
    }
    const failure = facetsFailure(response)
    const data = response.data
    const stopped = failure || data?.stopped || ''
    const sent = (data?.windows ?? []).map(
        ({ from, to, took_ms, rows, failed, queries }): FacetWindowState => ({
            from,
            to,
            status: failed ? 'failed' : 'done',
            tookMs: took_ms,
            rows: failed ? undefined : rows,
            error: failed ? stopped || 'Request failed' : undefined,
            queries,
        }),
    )
    const count: FacetsCount = {
        ...before,
        windows: [...before.windows.filter(({ status }) => status === 'done'), ...sent],
        running: false,
        elapsedMs: before.elapsedMs + performance.now() - began,
    }
    if (failure || !data?.facets) {
        return { ...count, error: failure || 'Request failed' }
    }
    return {
        ...count,
        facets: before.facets && !first ? mergeFacets(before.facets, data.facets) : data.facets,
        from: data.from,
        error: data.stopped ?? '',
    }
}
