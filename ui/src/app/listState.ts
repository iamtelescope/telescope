import { DEFAULT_PAGE_SIZE, PAGE_SIZE_OPTIONS, type ListParams, type SortOrder } from '@/api/listing'

/**
 * Where a server-side list is: which page, which filter, which order. It lives
 * in the URL so a list can be linked to and Back steps through the pages.
 */
export interface ListState {
    q: string
    /** 1-based, the way Gravity's Pagination counts. */
    page: number
    sort: string
    order: SortOrder
    /** Rows per page. A page number means nothing without it. */
    size: number
}

export interface ListDefaults {
    sort: string
    order: SortOrder
    /** The sort keys the endpoint accepts; anything else in the URL is dropped. */
    sortKeys: readonly string[]
    /** The viewer's remembered page size -- used when the URL names none. */
    size: number
}

/**
 * Past this a page number is a typo, not a place: the offset it implies would
 * outgrow what the URL and the server can carry as an integer. A page that is
 * merely past the end is still let through -- the list steps back from that
 * itself, once it knows the total.
 */
export const MAX_PAGE = 1_000_000

/**
 * Reads the list's state out of the query string. Anything malformed or
 * unsupported falls back to its default rather than reaching the server: a
 * hand-edited or stale URL should still open the list, not an error.
 */
export function parseListState(params: URLSearchParams, defaults: ListDefaults): ListState {
    const raw = params.get('page') ?? ''
    const page = /^\d+$/.test(raw) ? Number(raw) : NaN
    const sort = params.get('sort') ?? ''
    const order = params.get('order')
    const size = Number(params.get('size'))
    return {
        q: params.get('q') ?? '',
        page: Number.isSafeInteger(page) && page > 0 && page <= MAX_PAGE ? page : 1,
        sort: defaults.sortKeys.includes(sort) ? sort : defaults.sort,
        order: order === 'asc' || order === 'desc' ? order : defaults.order,
        size: isPageSizeOption(size) ? size : defaults.size,
    }
}

function isPageSizeOption(size: number): boolean {
    return (PAGE_SIZE_OPTIONS as readonly number[]).includes(size)
}

/**
 * The query string with the list's state written in. Defaults are left out so
 * the plain list keeps a plain URL, and every other parameter -- a detail
 * page's `?tab=` -- is kept.
 */
export function writeListState(params: URLSearchParams, state: ListState, defaults: ListDefaults): URLSearchParams {
    const next = new URLSearchParams(params)
    const set = (key: string, value: string, fallback: string) => {
        if (value === fallback) {
            next.delete(key)
        } else {
            next.set(key, value)
        }
    }
    set('q', state.q, '')
    set('page', String(state.page), '1')
    set('sort', state.sort, defaults.sort)
    set('order', state.order, defaults.order)
    // The size is written whenever it is not what this viewer would get
    // anyway -- their remembered size -- so moving between pages never
    // switches it under them. Past page 1 it is always written: `?page=2`
    // names different rows at 25 per page than at 100, and the link must open
    // the rows it was copied from whatever size the recipient prefers.
    if (state.page > 1 || state.size !== defaults.size) {
        next.set('size', String(state.size))
    } else {
        next.delete('size')
    }
    return next
}

/** What the list endpoint is asked for. */
export function listParamsFor(state: ListState): ListParams {
    return {
        limit: state.size,
        offset: (state.page - 1) * state.size,
        q: state.q || undefined,
        sort: state.sort,
        order: state.order,
    }
}

/** The last page that has rows -- 1 for an empty list. */
export function lastPage(total: number, pageSize: number): number {
    return Math.max(1, Math.ceil(total / pageSize))
}

/**
 * The remembered page size, if it is still one the selector offers -- an
 * option dropped since it was saved falls back to the default.
 */
export function parsePageSize(stored: string | null): number {
    const size = Number(stored)
    return isPageSizeOption(size) ? size : DEFAULT_PAGE_SIZE
}

/**
 * The page that, at the new size, still holds the row that was first on screen
 * -- so changing the size reshapes the list around where you were instead of
 * jumping to whatever the old page number now points at.
 */
export function pageForNewSize(page: number, oldSize: number, newSize: number): number {
    return Math.floor(((page - 1) * oldSize) / newSize) + 1
}
