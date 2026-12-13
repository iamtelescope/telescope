import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import type { SortState } from '@/components/table/DataTable'

import type { UIResponse } from '@/api/http'
import { PAGE_SIZE_OPTIONS, type ListParams, type Page, type SortOrder } from '@/api/listing'
import { useAbortableEffect } from './useAbortableEffect'
import { useResponseToast } from './useResponseToast'
import {
    lastPage,
    listParamsFor,
    pageForNewSize,
    parseListState,
    parsePageSize,
    writeListState,
    type ListState,
} from './listState'
import { readStorage, writeStorage } from './storage'

const SEARCH_DEBOUNCE_MS = 300

/** Each table remembers its own page size, under this prefix and its `table` name. */
const PAGE_SIZE_STORAGE_PREFIX = 'telescope-list-page-size:'

interface ServerListOptions<T> {
    /**
     * Which table this is -- the key its remembered page size is kept under.
     * Unique per table, and stable: renaming it forgets what people picked.
     */
    table: string
    /**
     * Fetches one page. Must be stable (useCallback): a new function is a new
     * query, and refetches.
     */
    fetch: (params: ListParams, signal: AbortSignal) => Promise<UIResponse<Page<T>>>
    defaultSort: string
    defaultOrder?: SortOrder
    /**
     * Keep the page, filter and order in the URL (the default) or in the
     * component. In the component when the list does not own the page: a
     * settings panel over some other page, or two lists side by side, would
     * otherwise fight over the same `?page=`.
     */
    inUrl?: boolean
    /**
     * The sort keys the endpoint accepts -- the table's sortable column ids. A
     * URL naming any other one falls back to the default instead of asking the
     * server for something it will refuse.
     */
    sortKeys: readonly string[]
}

export interface ServerList<T> {
    items: T[]
    total: number
    /** True until the first page lands -- the skeleton's cue. */
    loading: boolean
    /** True while a later page, filter or order is in flight; the old rows stay up. */
    refreshing: boolean
    /**
     * The last request failed. The rows are cleared rather than left up under
     * a page number they do not belong to; the error itself has been toasted.
     */
    failed: boolean
    /** The filter as typed. It reaches the server a beat later. */
    search: string
    setSearch: (value: string) => void
    page: number
    pageSize: number
    pageSizeOptions: readonly number[]
    setPage: (page: number) => void
    setPageSize: (size: number) => void
    sortState: SortState
    setSortState: (state: SortState) => void
    reload: () => void
}

/**
 * A table whose rows the server pages, filters and orders. The page, filter and
 * order live in the URL; the filter is debounced so typing does not fire a
 * request per keystroke, and a superseded request is aborted so a slow stale
 * answer cannot overwrite a newer one.
 */
export function useServerList<T>({
    fetch,
    defaultSort,
    defaultOrder = 'asc',
    sortKeys,
    inUrl = true,
    table,
}: ServerListOptions<T>): ServerList<T> {
    const storageKey = PAGE_SIZE_STORAGE_PREFIX + table
    const toast = useResponseToast()
    const [urlParams, setUrlParams] = useSearchParams()
    const [localParams, setLocalParams] = useState(() => new URLSearchParams())
    const searchParams = inUrl ? urlParams : localParams
    const setSearchParams = useCallback(
        (next: (current: URLSearchParams) => URLSearchParams, options: { replace: boolean }) => {
            if (inUrl) {
                setUrlParams(next, options)
            } else {
                setLocalParams(next)
            }
        },
        [inUrl, setUrlParams],
    )
    // The viewer's remembered size: what a list opens at when its URL names
    // none. A size in the URL wins -- it is how a shared link reproduces the
    // rows it was copied from -- but opening one does not change this.
    const [preferredSize, setPreferredSize] = useState(() => parsePageSize(readStorage(storageKey)))
    const sortKeysKey = sortKeys.join(',')
    const defaults = useMemo(
        () => ({ sort: defaultSort, order: defaultOrder, sortKeys, size: preferredSize }),
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [defaultSort, defaultOrder, sortKeysKey, preferredSize],
    )
    const state = parseListState(searchParams, defaults)

    const [items, setItems] = useState<T[]>([])
    const [total, setTotal] = useState(0)
    const [loading, setLoading] = useState(true)
    const [refreshing, setRefreshing] = useState(false)
    const [failed, setFailed] = useState(false)
    const pageSize = state.size

    // useAbortableEffect lets a request outlive the component, so its answer
    // can land after the user has moved on. Writing the URL then would navigate
    // them back to this list; nothing may act on a response once unmounted.
    const mounted = useRef(false)
    useEffect(() => {
        mounted.current = true
        return () => {
            mounted.current = false
        }
    }, [])
    const [search, setSearchInput] = useState(state.q)
    const [generation, setGeneration] = useState(0)

    const update = useCallback(
        (patch: Partial<ListState>, replace = false) => {
            setSearchParams(
                (current) => {
                    const prev = parseListState(current, defaults)
                    return writeListState(current, { ...prev, ...patch }, defaults)
                },
                { replace },
            )
        },
        [setSearchParams, defaults],
    )

    // Back/forward can change the filter under the input; follow it.
    useEffect(() => {
        setSearchInput(state.q)
    }, [state.q])

    useEffect(() => {
        if (search.trim() === state.q) {
            return
        }
        const timer = setTimeout(() => update({ q: search.trim(), page: 1 }, true), SEARCH_DEBOUNCE_MS)
        return () => clearTimeout(timer)
    }, [search, state.q, update])

    useAbortableEffect(
        (signal) => {
            setRefreshing(true)
            void fetch(listParamsFor(state), signal).then((response) => {
                if (signal.aborted || response.aborted || !mounted.current) {
                    return
                }
                setLoading(false)
                setRefreshing(false)
                if (!response.result || !response.data) {
                    setFailed(true)
                    setItems([])
                    setTotal(0)
                    toast(response)
                    return
                }
                setFailed(false)
                const { items: rows, total: count } = response.data
                // A page that emptied under us -- the last row deleted, the
                // filter narrowed elsewhere -- steps back to the last real one.
                if (rows.length === 0 && state.page > lastPage(count, pageSize)) {
                    update({ page: lastPage(count, pageSize) }, true)
                    return
                }
                setItems(rows)
                setTotal(count)
            })
        },
        [fetch, state.q, state.page, state.sort, state.order, pageSize, generation],
    )

    const sortState = useMemo<SortState>(() => [{ column: state.sort, order: state.order }], [state.sort, state.order])

    return {
        items,
        total,
        loading,
        refreshing,
        failed,
        search,
        setSearch: setSearchInput,
        page: state.page,
        pageSize,
        pageSizeOptions: PAGE_SIZE_OPTIONS,
        setPage: (page) => update({ page }),
        setPageSize: (size) => {
            if (size === pageSize) {
                return
            }
            writeStorage(storageKey, String(size))
            setPreferredSize(size)
            update({ size, page: pageForNewSize(state.page, pageSize, size) }, true)
        },
        sortState,
        setSortState: (next) => {
            // Gravity cycles asc -> desc -> unsorted; the server always orders
            // by something, so "unsorted" means back to the default.
            const first = next[0]
            update({
                sort: first?.column ?? defaults.sort,
                order: first?.order ?? defaults.order,
                page: 1,
            })
        },
        reload: () => setGeneration((n) => n + 1),
    }
}
