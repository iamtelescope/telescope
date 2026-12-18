import { useCallback, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'

import { isCombinedMode, type DataParams, type FacetsParams, type GraphParams } from '@/api/explorer'
import type { SavedView, SavedViewData } from '@/api/savedViews'
import { canRawQuery, type Source } from '@/api/sources'
import { availableTimeZones, localTimeZone } from '@/sdk/datetimeRanges'
import { flyqlValue } from '@/sdk/flyqlSerialize'
import {
    readSelectedFacets,
    selectedFacetsQuery,
    withSelectedFacets,
    writeSelectedFacets,
    type SelectedFacet,
} from './facets'

import { isScopeColumn, splitScopeValues } from './scopeSelection'

export const LIMITS = [10, 20, 50, 100, 200, 500, 1000]

export interface ExplorerState {
    columns: string
    query: string
    rawQuery: string
    /** Millis, or a relative expression like `now-5m`. */
    from: number | string
    to: number | string
    timeZone: string
    limit: number
    graphGroupBy: string
    showGraph: boolean
    contextColumns: Record<string, string>
    selectedFacets: SelectedFacet[]
}

// Re-exported so callers keep importing it from here. Both come from the sdk
// rather than being recomputed: `Intl.supportedValuesOf` omits UTC on some
// engines, and the local copy that lacked that fallback rejected
// `timeZone=UTC` from a URL or saved view and silently fell back to local time.
export { localTimeZone }

/**
 * Context columns the server reads as a LIST rather than a scalar.
 *
 * State keeps every context column as a comma-joined string, because that is
 * what survives a round trip through the query string. On the wire these have
 * to become real arrays: the Docker fetcher does `v.([]any)` and SILENTLY
 * ignores anything else, so a string here means the selector appears to work
 * and never actually filters.
 */
/*
 * Columns the server wants as a list rather than a string. They travel through
 * the URL comma-joined, so anything missing from this set silently arrives as
 * one string and matches nothing. `container` is Docker's container picker;
 * `scope` is the Kubernetes path selection.
 */
const MULTI_VALUE_CONTEXT_COLUMNS = new Set(['container', 'scope'])

// Exported for its own test: a column missing from the set above arrives as one
// string and silently filters nothing, which is exactly the kind of failure
// that shows up as "the filter does not work" weeks later.
export function toRequestContextColumns(columns: Record<string, string>, source?: Source): Record<string, unknown> {
    const out: Record<string, unknown> = {}
    for (const [name, value] of Object.entries(columns)) {
        const isScope = source !== undefined && isScopeColumn(source, name)
        if (isScope || MULTI_VALUE_CONTEXT_COLUMNS.has(name)) {
            const list = isScope ? splitScopeValues(value) : value.split(',').filter(Boolean)
            if (list.length > 0) {
                out[name] = list
            }
            continue
        }
        if (value) {
            out[name] = value
        }
    }
    return out
}

/** A run of digits and nothing else, optionally signed. */
const INTEGER = /^-?\d+$/

/** Ceiling on a hand-edited `limit`; the presets stop at 1000. */
const MAX_LIMIT = 10000

/** The value as a whole number, or null if it is not exactly one. */
function readInteger(value: string | null): number | null {
    if (value === null || !INTEGER.test(value.trim())) {
        return null
    }
    const parsed = Number(value.trim())
    return Number.isSafeInteger(parsed) ? parsed : null
}

/**
 * Millis when the value is a whole number, otherwise the relative expression as
 * typed — the server resolves `now-5m` itself.
 *
 * The test is the whole string, not `parseInt`, which stops at the first
 * non-digit and so read `2026junk` as the timestamp 2026. Anything that is not
 * a clean integer is passed through for the server to resolve or reject by name.
 */
function toMillisOrKeep(value: string): number | string {
    return readInteger(value) ?? value
}

/**
 * Whether the page opened with raw SQL it did not write itself: from the URL,
 * or from the saved view being opened, in the same precedence as `readState`.
 * Either may come from someone else, so the explorer waits for Execute.
 */
export function rawQueryFromLink(params: URLSearchParams, view?: SavedView | null): boolean {
    return (params.get('raw_query') ?? view?.data?.raw_query ?? '').trim() !== ''
}

function boolFromString(value: string | null, fallback: boolean): boolean {
    if (value === null) {
        return fallback
    }
    return value !== 'false' && value !== '0'
}

/**
 * Initial state, in precedence order: the URL, then the saved view being
 * opened, then the source's own defaults. The URL wins so that a link shared
 * out of a saved view still reproduces exactly what the sender was looking at.
 */
function readState(params: URLSearchParams, source: Source, view?: SavedView | null): ExplorerState {
    const saved: SavedViewData = view?.data ?? {}

    const contextColumns: Record<string, string> = {}
    for (const [key, value] of Object.entries(saved.context_columns ?? {})) {
        contextColumns[key] = value
    }
    for (const [key, value] of params.entries()) {
        if (key.startsWith('ctx_')) {
            contextColumns[key.slice(4)] = value
        }
    }

    // A URL is user-supplied: `parseInt` accepted `50junk` as 50 and passed
    // negatives and billions straight into the query. Non-preset values are
    // still honoured -- a shared link should reproduce what the sender saw, and
    // the Limit control folds the active value in -- but only within a range
    // the control could plausibly stand behind. The server independently
    // rejects <= 0; MAX_LIMIT is this side declining to ask for a million rows.
    const limitFromUrl = readInteger(params.get('limit'))
    const limit = limitFromUrl !== null && limitFromUrl > 0 && limitFromUrl <= MAX_LIMIT ? limitFromUrl : NaN

    const timeZone = params.get('timeZone') ?? saved.timeZone ?? localTimeZone

    return {
        columns: params.get('columns') ?? saved.columns ?? (source.default_chosen_columns ?? []).join(', '),
        query: params.get('query') ?? saved.query ?? '',
        // Dropped outright without the grant. Hiding the editor is not enough:
        // the clause would still ride along on every request, and the reader
        // would face a failure they can neither see nor clear. The gate applies
        // to a clause arriving from a view exactly as it does to one in the URL.
        rawQuery: canRawQuery(source) ? (params.get('raw_query') ?? saved.raw_query ?? '') : '',
        from: toMillisOrKeep(params.get('from') ?? String(saved.from ?? 'now-5m')),
        to: toMillisOrKeep(params.get('to') ?? String(saved.to ?? 'now')),
        // A view saved in a zone the browser no longer offers would break every
        // timestamp on screen, so it falls back rather than being trusted.
        timeZone: availableTimeZones.includes(timeZone) ? timeZone : localTimeZone,
        limit: Number.isNaN(limit) ? (saved.limit ?? 50) : limit,
        graphGroupBy: params.get('graph_group_by') ?? saved.graph_group_by ?? source.severity_column ?? '',
        showGraph: params.has('show_graph')
            ? boolFromString(params.get('show_graph'), true)
            : (saved.show_graph ?? true),
        contextColumns,
        selectedFacets: readSelectedFacets(params.get('facets'), new Set(Object.keys(source.columns ?? {}))),
    }
}

export function toViewData(state: ExplorerState): SavedViewData {
    return {
        columns: state.columns,
        query: state.query,
        raw_query: state.rawQuery,
        from: state.from,
        to: state.to,
        timeZone: state.timeZone,
        limit: state.limit,
        graph_group_by: state.graphGroupBy,
        show_graph: state.showGraph,
        context_columns: state.contextColumns,
    }
}

function writeState(state: ExplorerState, viewSlug?: string): Record<string, string> {
    const out: Record<string, string> = {
        columns: state.columns,
        from: String(state.from),
        to: String(state.to),
        timeZone: state.timeZone,
        limit: String(state.limit),
        show_graph: String(state.showGraph),
    }
    if (state.query) {
        out.query = state.query
    }
    if (state.rawQuery) {
        out.raw_query = state.rawQuery
    }
    if (state.graphGroupBy) {
        out.graph_group_by = state.graphGroupBy
    }
    for (const [key, value] of Object.entries(state.contextColumns)) {
        out[`ctx_${key}`] = value
    }
    if (state.selectedFacets.length > 0) {
        out.facets = writeSelectedFacets(state.selectedFacets)
    }
    // Carried through every execute, or running a query would silently detach
    // the explorer from the view it was opened from.
    if (viewSlug) {
        out.view = viewSlug
    }
    return out
}

/**
 * Explorer state, with the URL as the durable copy.
 *
 * Edits are held locally and only pushed to the URL on execute: typing in the
 * query box must not rewrite history on every keystroke, and the URL should
 * describe the results actually on screen rather than a half-typed query.
 */
export function useExplorerState(source: Source, view?: SavedView | null, seededDirty = false) {
    const [searchParams, setSearchParams] = useSearchParams()
    // Seeded once. Switching views remounts the explorer via its key, rather
    // than trying to reconcile a half-edited state with the incoming one.
    const [state, setState] = useState<ExplorerState>(() => readState(searchParams, source, view))
    const [holdAutoRun] = useState(() => rawQueryFromLink(searchParams, view))

    // What the URL said at the last execute, so the Execute button can show
    // that the on-screen controls have drifted from the visible results.
    const [executed, setExecuted] = useState<string | null>(null)

    const patch = useCallback((next: Partial<ExplorerState>) => {
        setState((current) => ({ ...current, ...next }))
    }, [])

    const setContextColumn = useCallback((name: string, value: string) => {
        setState((current) => ({
            ...current,
            contextColumns: { ...current.contextColumns, [name]: value },
        }))
    }, [])

    /** Append `column<op>value` to the query, as the row drawer's buttons do. */
    const addQueryExpression = useCallback((column: string, operator: string, value: unknown) => {
        setState((current) => {
            const encoded = flyqlValue(value)
            const prefix = current.query ? `${current.query} and ` : ''
            return { ...current, query: `${prefix}${column}${operator}${encoded}` }
        })
    }, [])

    const commit = useCallback(() => {
        const next = writeState(state, view?.slug)
        setSearchParams(next, { replace: false })
        setExecuted(JSON.stringify(next))
    }, [state, view?.slug, setSearchParams])

    const dirty = useMemo(() => {
        // Nothing has been run in this mount yet. Normally that means the
        // controls and the results agree; `seededDirty` is for the case where
        // they do not because the controls were just replaced wholesale --
        // applying a saved view -- and the query has not been re-run.
        if (executed === null) {
            return seededDirty || holdAutoRun
        }
        return JSON.stringify(writeState(state, view?.slug)) !== executed
    }, [state, view?.slug, executed, seededDirty, holdAutoRun])

    const requestContextColumns = useMemo(
        () => toRequestContextColumns(state.contextColumns, source),
        [state.contextColumns, source],
    )
    const columnTypes = useMemo(
        () =>
            Object.fromEntries(Object.entries(source.columns ?? {}).map(([name, column]) => [name, column.type ?? ''])),
        [source.columns],
    )
    const readQuery = useMemo(
        () => withSelectedFacets(state.query, state.selectedFacets, columnTypes),
        [state.query, state.selectedFacets, columnTypes],
    )

    const setSelectedFacets = useCallback((selectedFacets: SelectedFacet[]) => {
        setState((current) => ({ ...current, selectedFacets }))
    }, [])

    const moveFacetsToQuery = useCallback(() => {
        setState((current) => ({
            ...current,
            query: withSelectedFacets(current.query, current.selectedFacets, columnTypes),
            selectedFacets: [],
        }))
    }, [columnTypes])

    const dataParams = useMemo<DataParams>(() => {
        const params: DataParams = {
            columns: state.columns,
            limit: state.limit,
            from: state.from,
            to: state.to,
            context_columns: requestContextColumns,
        }
        if (readQuery) {
            params.query = readQuery
        }
        if (state.rawQuery) {
            params.raw_query = state.rawQuery
        }
        return params
    }, [state, readQuery, requestContextColumns])

    const graphParams = useMemo<GraphParams>(() => {
        const params: GraphParams = {
            from: state.from,
            to: state.to,
            group_by: state.graphGroupBy || '',
            context_columns: requestContextColumns,
        }
        if (readQuery) {
            params.query = readQuery
        }
        if (state.rawQuery) {
            params.raw_query = state.rawQuery
        }
        return params
    }, [state, readQuery, requestContextColumns])

    const facetsParams = useMemo<FacetsParams>(() => {
        const params: FacetsParams = { from: state.from, to: state.to, context_columns: requestContextColumns }
        if (state.query) {
            params.query = state.query
        }
        if (state.rawQuery) {
            params.raw_query = state.rawQuery
        }
        // Docker and Kubernetes count from the logs they read: a new selection
        // there is not worth reading them all again.
        if (state.selectedFacets.length > 0 && !isCombinedMode(source.kind)) {
            params.narrow_query = selectedFacetsQuery(state.selectedFacets, columnTypes)
        }
        return params
    }, [
        state.from,
        state.to,
        state.query,
        state.rawQuery,
        state.selectedFacets,
        requestContextColumns,
        columnTypes,
        source.kind,
    ])

    return {
        state,
        patch,
        setContextColumn,
        addQueryExpression,
        setSelectedFacets,
        moveFacetsToQuery,
        commit,
        dirty,
        dataParams,
        graphParams,
        facetsParams,
        holdAutoRun,
    }
}
