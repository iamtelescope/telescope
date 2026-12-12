/**
 * One page of a server-side list -- the shape every paginated `/ui/v1` list
 * endpoint answers with (server/internal/web/weblist).
 */
export interface Page<T> {
    items: T[]
    /** Rows matching the filter across ALL pages, not just this one. */
    total: number
}

export type SortOrder = 'asc' | 'desc'

/**
 * The query every paginated list endpoint understands. Sort keys are the
 * endpoint's own names, not column names; an unknown one is rejected by the
 * server rather than ignored.
 */
export interface ListParams {
    limit?: number
    offset?: number
    q?: string
    sort?: string
    order?: SortOrder
}

/** What the page-size selector offers; 200 is the server's cap. */
export const PAGE_SIZE_OPTIONS = [5, 25, 50, 100, 200] as const

export const DEFAULT_PAGE_SIZE = 25

/** `?limit=..&offset=..` for a list path, leaving out what is unset. */
export function withListParams(path: string, params: ListParams & Record<string, string | number | undefined>): string {
    const query = new URLSearchParams()
    for (const [key, value] of Object.entries(params)) {
        if (value !== undefined && value !== '') {
            query.set(key, String(value))
        }
    }
    const qs = query.toString()
    return qs ? `${path}?${qs}` : path
}
