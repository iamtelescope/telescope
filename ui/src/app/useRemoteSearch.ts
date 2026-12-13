import { useCallback, useEffect, useRef, useState } from 'react'

import type { Page } from '@/api/listing'
import { useAbortableEffect } from './useAbortableEffect'

const FILTER_DEBOUNCE_MS = 250

/** Rows fetched at a time: on open, and again each time the end is scrolled to. */
export const REMOTE_SEARCH_LIMIT = 20

/** The value of the placeholder option `withMore` appends; never a real record's. */
export const LOAD_MORE_VALUE = '\u0000load-more'

export interface RemoteSearch<T> {
    /** Every row fetched so far for the current filter -- empty until the first answer. */
    items: T[]
    /** Rows matching the current filter on the server, fetched or not. */
    total: number
    /** The filter as typed. It reaches the server a beat later. */
    filter: string
    setFilter: (value: string) => void
    /** True while the first page for the current filter is in flight. */
    loading: boolean
    /** True while a further page is being appended. */
    loadingMore: boolean
    /**
     * The last request failed; what is shown may be incomplete. A failed further
     * page stops `loadMore` until `retryMore`, so a visible end-of-list marker
     * cannot keep firing requests at a failing server.
     */
    failed: boolean
    /** More rows match than have been fetched, and nothing has failed. */
    hasMore: boolean
    /**
     * Fetch the next page and append it. A no-op while one is in flight, after a
     * failure, or when nothing is left.
     */
    loadMore: () => void
    /** Clears a failed further page so `loadMore` tries it again. */
    retryMore: () => void
    /** Refetch from the first page, keeping the filter -- after something changed the set. */
    reload: () => void
    /**
     * Any record an answer has carried, by key -- so a picked one can still be
     * shown after a new search leaves it out. Without it Select falls back to
     * drawing the raw value (an id) while the pick is still armed.
     */
    find: (key: string) => T | undefined
    /**
     * The options with a disabled placeholder appended while more rows exist.
     * Rendered by `renderWithLoadMore` (components/common/LoadMoreRow), it is
     * the row whose coming into view fetches the next page.
     */
    withMore: <O extends { value: string }>(options: O[]) => (O | { value: string; content: string; disabled: true })[]
    /**
     * Spread onto a Gravity Select: the filter it types into, and no matching of
     * its own -- the server already filtered, and matching again here would hide
     * rows that matched on a field the option does not show.
     */
    selectProps: {
        filterable: true
        filter: string
        onFilterChange: (value: string) => void
        filterOption: () => true
        loading: boolean
    }
}

/**
 * The rows of a list the server pages, searched by what is typed and fetched a
 * page at a time as the list is scrolled -- for pickers and for drawer lists,
 * where a pager would be out of place.
 *
 * The filter is debounced, a superseded request is aborted so a slow stale
 * answer cannot replace a newer one, and an appended page is dropped if the
 * filter changed while it was in flight.
 */
export function useRemoteSearch<T>(
    load: (search: string, offset: number, signal: AbortSignal) => Promise<Page<T> | null>,
    deps: unknown[],
    keyOf: (item: T) => string,
    /** False holds off the first request -- for a picker that loads on first hover, not on mount. */
    enabled = true,
): RemoteSearch<T> {
    const seen = useRef(new Map<string, T>())
    const keyOfRef = useRef(keyOf)
    keyOfRef.current = keyOf
    const loadRef = useRef(load)
    loadRef.current = load

    const [filter, setFilter] = useState('')
    const [query, setQuery] = useState('')
    const [items, setItems] = useState<T[]>([])
    const [total, setTotal] = useState(0)
    /**
     * Rows the server has handed over for the current filter -- the next
     * page's offset. Not `items.length`: rows that shifted between requests
     * arrive twice and are dropped from `items`, and an offset that counted
     * only what was kept would fetch the same rows again.
     */
    const [consumed, setConsumed] = useState(0)
    const [loading, setLoading] = useState(true)
    const [loadingMore, setLoadingMore] = useState(false)
    const [failed, setFailed] = useState(false)
    const [generation, setGeneration] = useState(0)
    /** The request a further page belongs to; a newer first page orphans it. */
    const current = useRef<AbortController | null>(null)

    useEffect(() => {
        const timer = setTimeout(() => setQuery(filter.trim()), FILTER_DEBOUNCE_MS)
        return () => clearTimeout(timer)
    }, [filter])

    const remember = (rows: T[]) => {
        for (const row of rows) {
            seen.current.set(keyOfRef.current(row), row)
        }
    }

    useAbortableEffect(
        (signal) => {
            if (!enabled) {
                return
            }
            current.current?.abort()
            const controller = new AbortController()
            signal.addEventListener('abort', () => controller.abort())
            current.current = controller
            setLoading(true)
            setLoadingMore(false)
            void loadRef.current(query, 0, controller.signal).then((page) => {
                if (controller.signal.aborted) {
                    return
                }
                setLoading(false)
                setFailed(page === null)
                remember(page?.items ?? [])
                setItems(page?.items ?? [])
                setConsumed(page?.items.length ?? 0)
                setTotal(page?.total ?? 0)
            })
        },
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [query, generation, enabled, ...deps],
    )

    const loadMore = useCallback(() => {
        const controller = current.current
        if (!controller || controller.signal.aborted || loading || loadingMore || failed || consumed >= total) {
            return
        }
        setLoadingMore(true)
        void loadRef.current(query, consumed, controller.signal).then((page) => {
            if (controller.signal.aborted) {
                return
            }
            setLoadingMore(false)
            if (page === null) {
                setFailed(true)
                return
            }
            remember(page.items)
            setConsumed((n) => n + page.items.length)
            setItems((prev) => {
                // Rows can shift between requests; never show one twice.
                const have = new Set(prev.map((row) => keyOfRef.current(row)))
                return [...prev, ...page.items.filter((row) => !have.has(keyOfRef.current(row)))]
            })
            // An empty page past the old total means rows were deleted meanwhile:
            // the end is here, whatever the count said.
            setTotal(page.items.length === 0 ? consumed : page.total)
        })
    }, [query, consumed, total, loading, loadingMore, failed])

    const find = useCallback((key: string) => seen.current.get(key), [])
    const reload = useCallback(() => setGeneration((n) => n + 1), [])
    const retryMore = useCallback(() => setFailed(false), [])
    const hasMore = !failed && consumed < total
    const withMore = useCallback(
        <O extends { value: string }>(options: O[]) =>
            hasMore ? [...options, { value: LOAD_MORE_VALUE, content: '', disabled: true as const }] : options,
        [hasMore],
    )

    return {
        items,
        total,
        filter,
        setFilter,
        loading,
        loadingMore,
        failed,
        hasMore,
        loadMore,
        retryMore,
        reload,
        find,
        withMore,
        selectProps: {
            filterable: true,
            filter,
            onFilterChange: setFilter,
            filterOption: () => true,
            // Only the first page: a further one shows in the load-more row.
            loading,
        },
    }
}
