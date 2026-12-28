import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Card, Drawer, Flex, Skeleton } from '@gravity-ui/uikit'

import {
    fetchData,
    fetchContextColumnsData,
    fetchDataAndGraph,
    fetchDataNext,
    fetchFacets,
    isCombinedMode,
    type ContextColumnsData,
    type DataParams,
    type DataResult,
    type FacetsParams,
    type FacetsResult,
    type GraphResult,
    type LogRow,
} from '@/api/explorer'
import type { SavedView } from '@/api/savedViews'
import { severityFromRules, type Source } from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useQuota } from '@/guardrails/useQuota'
import { EmptyState } from '@/components/common/EmptyState'
import { TopProgress } from '@/components/common/TopProgress'
import { useNotify } from '@/app/useResponseToast'
import { resolveBound } from '@/sdk/datetimeRanges'
import { validateFlyqlInputs, type FlyqlDiagnostic } from '@/sdk/flyqlValidator'
import { executeBlocked } from './executeBlocked'
import { ExplorerControls } from './ExplorerControls'
import { FlyqlDiagnostics } from './FlyqlDiagnostics'
import { FacetsPanel } from './FacetsPanel'
import { FacetsToggle } from './FacetsToggle'
import { SelectedFacets } from './SelectedFacets'
import {
    readFacetPanelPrefs,
    removeFacetValue,
    sourceFacetColumns,
    writeFacetPanelPrefs,
    type FacetPanelPrefs,
} from './facets'
import type { FacetValuesSource } from './useFacetValues'
import { facetsRun, graphRun, logsRun, type DiagnosedRun } from './diagnosedRun'
import {
    DIAGNOSTICS_CONTROL,
    DiagnosticsButton,
    LimitsWarning,
    QueryDiagnosticsPanel,
    type DiagnosticsTab,
} from './QueryDiagnostics'
import { useOutsidePress } from './useOutsidePress'
import { WindowProgress } from './WindowProgress'
import { Histogram } from './Histogram'
import { CollectorStalled } from './CollectorStalled'
import { MetadataNotReady } from './MetadataNotReady'
import { LimitMessage } from './LimitMessage'
import { LogRowDrawer } from './LogRowDrawer'
import { LogTable } from './LogTable'
import { LoadMoreBar } from './LoadMoreBar'
import { resultNotes, shortReadNote, withNextPage, type ExecutedQuery } from './loadMore'
import { graphParallelQueries, graphWindowSeconds, isTableKind } from '@/pages/sources/sourceDraft'
import type { ViewChangeHandler } from './SavedViews'
import { isScopeColumn, joinScopeValues, missingScopeFields, listScopeLabels, splitScopeValues } from './scopeSelection'
import { useExplorerState } from './useExplorerState'
import {
    cancelled,
    hasCounted,
    loadWindowedGraph,
    retryWindow,
    uncountedSpans,
    withPrevious,
    type GraphRequest,
    type WindowedGraph,
} from './windowedGraph'
import {
    countFacetsOnServer,
    facetsCounted,
    readFailure,
    haltedFacetsCount,
    newFacetsCount,
    withRangeCounts,
    shownRowsStart,
    type FacetsCount,
    type FacetsCountRequest,
} from './windowedFacets'
import drawer from '@/components/common/drawer.module.css'
import styles from './Explorer.module.css'

/** How often a not-yet-ready Kubernetes source rechecks its collection status. */
const metadataPollMs = 5000

/** How long a change of the selected facet values waits for one more before it counts them. */

/**
 * How much later than the rows the graph and the facets go: with one place left
 * under a concurrency limit, it is the rows that get it.
 */
const rowsHeadStartMs = 50

const wait = (ms: number) => new Promise<void>((resolve) => window.setTimeout(resolve, ms))

const NO_ROWS: LogRow[] = []

interface ExplorerProps {
    source: Source
    /** The saved view this explorer opened with, or null for the default. */
    savedView: SavedView | null
    /** Applying or clearing a view; the page reloads the explorer around it. */
    onViewChange: ViewChangeHandler
    /**
     * True when this mount is the result of a view being APPLIED, rather than a
     * page opened at its URL. The view's parameters are then in the controls but
     * have not been run, so the explorer waits for Execute instead of firing on
     * open — and says so by marking itself dirty.
     */
    viewApplied?: boolean
}

export function Explorer({ source, savedView, onViewChange, viewApplied = false }: ExplorerProps) {
    const notify = useNotify()
    const {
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
    } = useExplorerState(source, savedView, viewApplied)
    const columnDescriptions = useMemo(
        () =>
            Object.fromEntries(
                Object.entries(source.columns ?? {}).map(([name, column]) => [name, column.description ?? '']),
            ),
        [source.columns],
    )

    const [result, setResult] = useState<DataResult | null>(null)
    /** The query that `result` is of. Load more reads this, not the controls. */
    const [executed, setExecuted] = useState<ExecutedQuery | null>(null)
    const [moreSize, setMoreSize] = useState(state.limit)
    const [moreLoading, setMoreLoading] = useState(false)
    const [moreError, setMoreError] = useState('')
    const moreController = useRef<AbortController | null>(null)
    const showFirstPage = (data: DataResult | null, params: DataParams) => {
        setResult(data)
        setExecuted(
            data && {
                params,
                nextPageToken: data.next_page_token,
                shortRead: shortReadNote(data, params.limit),
            },
        )
        setMoreSize(params.limit)
    }
    /** Docker and Kubernetes only: their graph comes with the rows. The others have `windowed`. */
    const [graph, setGraph] = useState<GraphResult | null>(null)
    const [windowed, setWindowed] = useState<WindowedGraph | null>(null)
    // What the chart draws: the bars of the last run stay until the new run counts their part.
    const [drawn, setDrawn] = useState<WindowedGraph | null>(null)
    // The whole chart is still a previous run of another shape.
    const [stale, setStale] = useState(false)
    const lastWindowed = useRef<{ graph: GraphResult; shape: string } | null>(null)
    /** What the run in `windowed` asked for, for a retry of one of its windows. */
    const graphRequest = useRef<(GraphRequest & { shape: string }) | null>(null)
    /** `shape` is the length of the range and the grouping: bars of another shape do not fit next to new ones. */
    const showWindowed = (next: WindowedGraph, from: number, to: number, shape: string) => {
        setWindowed(next)
        // One query replaces the whole chart at once: until then the old one stays as it is.
        if (next.running && next.windows.length === 1) {
            setStale(false)
            return
        }
        const last = lastWindowed.current
        setStale(next.running && !hasCounted(next) && last?.shape !== shape)
        if (next.running) {
            if (last && last.shape === shape) {
                setDrawn({
                    ...next,
                    graph: withPrevious(next.graph, last.graph, uncountedSpans(next.windows), from, to),
                })
            } else if (hasCounted(next)) {
                setDrawn(next)
            }
            return
        }
        setDrawn(hasCounted(next) ? next : null)
        lastWindowed.current = hasCounted(next) ? { graph: next.graph, shape } : null
    }
    const [loading, setLoading] = useState(false)
    /** Falls together with `loading`: only for a graph that comes with the rows. */
    const [graphLoading, setGraphLoading] = useState(false)
    const [error, setError] = useState('')
    const [failed, setFailed] = useState(false)
    const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
    const [diagnostics, setDiagnostics] = useState<FlyqlDiagnostic[]>([])
    const [selectedRow, setSelectedRow] = useState<LogRow | null>(null)
    /** How the server read the rows of the last run; the graph keeps its own in `windowed`. */
    const [logsRead, setLogsRead] = useState<DiagnosedRun | null>(null)
    /** What the diagnostics show, with the query counted from 1; null when the panel is closed. */
    const [diagnosed, setDiagnosed] = useState<{ tab: DiagnosticsTab; query: number } | null>(null)
    const reportsQueries = isTableKind(source.kind)
    const mainTab: DiagnosticsTab = reportsQueries ? 'logs' : 'limits'
    // One panel at a time: both stand at the right edge.
    // Stable, so that an edit in the controls does not draw the log table again.
    const openRow = useCallback((row: LogRow) => {
        setDiagnosed(null)
        setSelectedRow(row)
    }, [])
    const diagnose = (tab: DiagnosticsTab, query: number) => {
        setSelectedRow(null)
        setDiagnosed({ tab, query })
        if (tab === 'limits') {
            peekQuota()
        }
    }
    const toggleDiagnostics = (tab: DiagnosticsTab) => (diagnosed?.tab === tab ? setDiagnosed(null) : diagnose(tab, 1))
    /** The timezone the visible rows were rendered in, not the pending one. */
    const [shownTimeZone, setShownTimeZone] = useState(state.timeZone)

    const [contextColumnsData, setContextColumnsData] = useState<ContextColumnsData | null>(null)

    const facetColumns = useMemo(() => sourceFacetColumns(source), [source])
    const [facetPrefs, setFacetPrefs] = useState<FacetPanelPrefs>(() => readFacetPanelPrefs(source.slug))
    const facetsShown = facetPrefs.open && facetColumns.length > 0
    const [facets, setFacets] = useState<FacetsResult | null>(null)
    const [facetsLoading, setFacetsLoading] = useState(false)
    const [facetsError, setFacetsError] = useState('')
    const facetsController = useRef<AbortController | null>(null)
    const lastFacetsParams = useRef<string | null>(null)
    const facetsRequest = useRef<FacetsParams | null>(null)
    /** What the facets on screen were read with: more values of one are read the same way. */
    const [facetsRead, setFacetsRead] = useState<{ run: number; narrow: string; params: FacetsParams | null }>({
        run: 0,
        narrow: '',
        params: null,
    })
    const facetsOnScreen = useRef(facets)
    facetsOnScreen.current = facets
    /**
     * ClickHouse and StarRocks: the facets on screen are of the rows on screen
     * alone, until the count of the range lands. The number of those rows, or null.
     */
    const [facetsOfRows, setFacetsOfRows] = useState<number | null>(null)
    const facetsOfRowsNow = useRef(false)
    const showFacetsOfRows = (rows: number | null) => {
        facetsOfRowsNow.current = rows !== null
        setFacetsOfRows(rows)
    }
    /**
     * ClickHouse and StarRocks: the server counts the facets back from the rows
     * on screen and stops at a time budget. Null for the other kinds.
     */
    const [facetsCount, setFacetsCount] = useState<FacetsCount | null>(null)
    const facetsCountNow = useRef<FacetsCount | null>(null)
    const facetsCountRequest = useRef<FacetsCountRequest | null>(null)
    /** The range of the last run and the time of its oldest row: where a count starts. */
    const facetsSpan = useRef<{ from: number; to: number; anchor: number | null } | null>(null)
    const showFacetsCount = (next: FacetsCount | null) => {
        facetsCountNow.current = next
        setFacetsCount(next)
    }
    /** A count in flight is stopped where it is; what it has counted stays. */
    const haltFacetsCount = () => {
        if (facetsCountNow.current?.running) {
            showFacetsCount(haltedFacetsCount(facetsCountNow.current))
        }
    }
    const updateFacetPrefs = useCallback(
        (next: Partial<FacetPanelPrefs>) => {
            setFacetPrefs((current) => {
                const merged = { ...current, ...next }
                writeFacetPanelPrefs(source.slug, merged)
                return merged
            })
        },
        [source.slug],
    )

    const loadFacets = useCallback(
        async (params: FacetsParams, { delay = 0 } = {}) => {
            showFacetsCount(null)
            facetsController.current?.abort()
            const ac = new AbortController()
            facetsController.current = ac
            setFacetsLoading(true)
            setFacetsError('')
            if (delay > 0) {
                await wait(delay)
            }
            const response = await fetchFacets(source.slug, params, ac.signal)
            if (response.aborted) {
                return
            }
            setFacetsLoading(false)
            const failure = readFailure(response)
            const data = response.result ? response.data : undefined
            if (failure || !data) {
                setFacets(null)
                setFacetsError(failure)
                return
            }
            setFacets(data.facets)
            setFacetsRead((current) => ({
                run: current.run + 1,
                narrow: params.narrow_query ?? '',
                params: { ...params, from: data.from, to: data.to },
            }))
        },
        [source.slug],
    )

    /**
     * Asks the server to count back from where `before` stopped. The facets on
     * screen stay until the answer lands: it replaces them on a first count, and
     * adds to them on a later one.
     */
    const countFacets = useCallback(async (request: FacetsCountRequest, before: FacetsCount) => {
        facetsController.current?.abort()
        const ac = new AbortController()
        facetsController.current = ac
        facetsCountRequest.current = request
        showFacetsCount({ ...before, running: true, error: '' })
        setFacetsLoading(true)
        setFacetsError('')
        const next = await countFacetsOnServer(request, before, ac.signal)
        if (!next) {
            return
        }
        showFacetsCount(next)
        setFacetsLoading(false)
        setFacetsError(next.error)
        if (next.facets && facetsCounted(next)) {
            const { from, to } = next
            // Over the facets of the rows on screen the counts land in place.
            const inPlace = facetsOfRowsNow.current && !facetsCounted(before)
            const counted = next.facets
            showFacetsOfRows(null)
            setFacets((current) => (inPlace && current ? withRangeCounts(current, counted) : counted))
            setFacetsRead((current) => ({
                run: current.run + 1,
                narrow: request.params.narrow_query ?? '',
                params: { ...request.params, from, to },
            }))
        } else if (!facetsOfRowsNow.current) {
            // Those of the rows on screen stay under the failure: they are still true.
            setFacets(null)
        }
    }, [])

    /** A count from the start, over the range and the rows of the last run. */
    const startFacetsCount = useCallback(
        (params: FacetsParams) => {
            const span = facetsSpan.current
            if (!span) {
                return Promise.resolve()
            }
            return countFacets({ slug: source.slug, params, anchor: span.anchor }, newFacetsCount(span.from, span.to))
        },
        [source.slug, countFacets],
    )

    const { quota, refresh: refreshQuota, peek: peekQuota } = useQuota(source.slug)
    /** Re-read the limits once a run settles, so the widget says where it left the reader. */
    const busy = loading || graphLoading || Boolean(windowed?.running) || facetsLoading
    const wasBusy = useRef(false)
    useEffect(() => {
        if (wasBusy.current && !busy) {
            refreshQuota()
        }
        wasBusy.current = busy
    }, [busy, refreshQuota])

    const facetValuesSource = useMemo<FacetValuesSource>(
        () => ({
            run: facetsRead.run,
            narrow: facetsRead.narrow,
            mode: facetPrefs.search,
            load: async ({ column, key, limit, search, narrow }, signal) => {
                if (!facetsRead.params) {
                    return { aborted: true }
                }
                const response = await fetchFacets(
                    source.slug,
                    {
                        ...facetsRead.params,
                        narrow_query: narrow || undefined,
                        facet_columns: [column],
                        facet_key: key,
                        facet_limit: limit,
                        facet_search: search || undefined,
                        facet_search_mode: search && facetPrefs.search === 'like' ? 'like' : undefined,
                    },
                    signal,
                )
                if (response.aborted) {
                    return { aborted: true }
                }
                refreshQuota()
                return {
                    aborted: false,
                    facet: (response.result && response.data?.facets.columns[0]) || null,
                    error: readFailure(response),
                }
            },
        }),
        [facetsRead, facetPrefs.search, source.slug, refreshQuota],
    )

    const controller = useRef<AbortController | null>(null)

    /**
     * Bumped to refetch the scope data. Kubernetes metadata is collected in the
     * background, so a source that is not ready yet polls itself into existence
     * instead of making someone reload the page.
     */
    const [scopeReloads, setScopeReloads] = useState(0)
    const [scopeRead, setScopeRead] = useState(false)

    /**
     * What this source can be scoped by — Docker's containers, and later the
     * Kubernetes contexts. A failure is silent where it only costs the selector
     * and the query still works unscoped; for Kubernetes the response also
     * carries collection status, which gates the whole explorer below.
     */
    useAbortableEffect(
        (signal) => {
            void fetchContextColumnsData(source.slug, signal).then((response) => {
                if (response.aborted) {
                    return
                }
                setScopeRead(true)
                if (response.result && response.data) {
                    setContextColumnsData(response.data)
                }
            })
        },
        [source.slug, scopeReloads],
    )

    const metadata = contextColumnsData?.metadata
    // `collected` is false where nothing collects for this source and its scope
    // data came from the live path; that must not be read as "pending".
    const metadataPending = Boolean(metadata && metadata.collected && !metadata.ready)

    useEffect(() => {
        if (!metadataPending) {
            return
        }
        const timer = window.setTimeout(() => setScopeReloads((n) => n + 1), metadataPollMs)
        return () => window.clearTimeout(timer)
    }, [metadataPending, scopeReloads])

    const run = useCallback(async () => {
        controller.current?.abort()
        moreController.current?.abort()
        setMoreLoading(false)
        setMoreError('')
        commit()

        // Pre-flight the FlyQL inputs against the source schema. The URL is
        // committed first regardless, so a link to a broken query still
        // reproduces it — it just does not spend a round-trip proving it.
        const check = validateFlyqlInputs(source, { query: state.query, columns: state.columns })
        setDiagnostics(check.diagnostics)
        // A failed run shows its reason and nothing else: rows, graph and facets
        // of an earlier run under a failure would read as this run's result.
        const fail = () => {
            setFailed(true)
            setResult(null)
            setExecuted(null)
            setGraph(null)
        }
        if (!check.valid) {
            // A run that was in flight has just been aborted, and its handler
            // returns early without clearing this.
            setLoading(false)
            setGraphLoading(false)
            fail()
            return
        }

        const ac = new AbortController()
        controller.current = ac
        const facetsKey = JSON.stringify(facetsParams)
        // Kept only when nothing they depend on moved. A relative range (`now-5m`)
        // reads the same in the params on every run, yet the window has moved.
        const absoluteRange = typeof facetsParams.from === 'number' && typeof facetsParams.to === 'number'
        const keepFacets = absoluteRange && facets !== null && lastFacetsParams.current === facetsKey
        if (!keepFacets) {
            facetsController.current?.abort()
            setFacetsLoading(false)
            setFacetsError('')
        }
        facetsRequest.current = facetsParams

        setLoading(true)
        setError('')
        setFailed(false)
        setFieldErrors({})
        setShownTimeZone(state.timeZone)

        // Docker and Kubernetes stream once and derive the histogram from the
        // same pass, so they take one combined request instead of two.
        if (isCombinedMode(source.kind)) {
            // With values selected the rows are narrowed by them, so the facets
            // come from a request of their own -- sent now, beside the rows, not
            // after them.
            const ownFacets = state.selectedFacets.length > 0 && !keepFacets
            if (ownFacets) {
                lastFacetsParams.current = facetsKey
                if (facetsShown) {
                    void loadFacets(facetsParams, { delay: rowsHeadStartMs })
                } else {
                    setFacets(null)
                }
            }
            setGraphLoading(state.showGraph)
            const response = await fetchDataAndGraph(
                source.slug,
                { ...dataParams, group_by: state.showGraph ? state.graphGroupBy : '' },
                ac.signal,
            )
            if (response.aborted) {
                return
            }
            // One request carries both halves here, so the two flags fall
            // together.
            setLoading(false)
            setGraphLoading(false)
            if (state.selectedFacets.length === 0) {
                lastFacetsParams.current = facetsKey
                setFacets(response.result ? (response.data?.facets ?? null) : null)
            }
            if (response.result && !response.validation.result) {
                setFieldErrors(response.validation.fields)
                setError(response.validation.non_field.join('; '))
                fail()
                return
            }
            if (!response.result) {
                setError(response.errors.join('; ') || 'Request failed')
                fail()
                return
            }
            const combined = response.data
            showFirstPage(combined ?? null, dataParams)
            setGraph(combined?.graph ?? null)
            return
        }

        // Everything else takes two concurrent requests, and each settles its own
        // half of the view the moment it lands rather than waiting on the other
        // one. The graph is what carries the TOTAL row count, which
        // tells the reader that the result was truncated.
        //
        // The two are independent in both directions: a failed graph must not
        // blank the rows, and a failed query must not swallow the reason the
        // chart is missing.
        const dataBegan = performance.now()
        // With nothing selected the rows carry their own facets: the panel has
        // them at once, and the count of the range replaces them when it lands.
        const rowFacets = facetsShown && !keepFacets && state.selectedFacets.length === 0
        const dataDone = fetchData(
            source.slug,
            rowFacets ? { ...dataParams, row_facets: true } : dataParams,
            ac.signal,
        ).then((dataResponse): DataResult | null => {
            if (dataResponse.aborted) {
                return null
            }
            setLoading(false)
            setLogsRead(logsRun(dataResponse.data?.windows, performance.now() - dataBegan))

            if (dataResponse.result && !dataResponse.validation.result) {
                setFieldErrors(dataResponse.validation.fields)
                setError(dataResponse.validation.non_field.join('; '))
                fail()
                return null
            }
            if (!dataResponse.result) {
                setError(dataResponse.errors.join('; ') || 'Request failed')
                fail()
                return null
            }

            showFirstPage(dataResponse.data ?? null, dataParams)
            return dataResponse.data ?? null
        })

        // Only ClickHouse is read window by window; StarRocks gets one query. A
        // range that cannot be resolved is refused by the request for the rows.
        const now = Date.now()
        const from = resolveBound(state.from, now)
        const to = resolveBound(state.to, now)
        const request =
            state.showGraph && from !== null && to !== null && from < to
                ? {
                      slug: source.slug,
                      params: graphParams,
                      from,
                      to,
                      parallel: graphParallelQueries(source.data),
                      shape: `${to - from} ${state.graphGroupBy}`,
                  }
                : null
        graphRequest.current = request
        if (!request) {
            setWindowed(null)
            setDrawn(null)
            lastWindowed.current = null
        }
        const firstWindow = reportsQueries ? graphWindowSeconds(source.data) * 1000 : Infinity
        const graphDone = request
            ? loadWindowedGraph(request, firstWindow, ac.signal, (next) =>
                  showWindowed(next, request.from, request.to, request.shape),
              )
            : Promise.resolve()

        // The facets are counted after the rows: the count starts with the span
        // of the rows on screen. With nothing selected and nothing left to load,
        // they are all the rows of the range, and one window counts it.
        const facetsDone = dataDone.then((data) => {
            if (ac.signal.aborted) {
                return
            }
            if (!data || from === null || to === null || from >= to) {
                facetsSpan.current = null
                if (!keepFacets) {
                    lastFacetsParams.current = null
                    showFacetsCount(null)
                    showFacetsOfRows(null)
                    setFacetsLoading(false)
                    setFacets(null)
                }
                return
            }
            if (rowFacets && data.facets) {
                // More values of one are not read before the range is counted.
                const columns = data.facets.columns.map((column) => ({ ...column, truncated: false }))
                showFacetsCount(null)
                showFacetsOfRows(data.rows.length)
                setFacets({ ...data.facets, columns })
                setFacetsRead((current) => ({ run: current.run + 1, narrow: '', params: null }))
            }
            const whole = !data.next_page_token && !data.warnings.length && !facetsParams.narrow_query && !data.message
            facetsSpan.current = { from, to, anchor: whole ? from : shownRowsStart(data.rows) }
            if (!keepFacets && facetsShown) {
                return startFacetsCount(facetsParams)
            }
        })
        // The facets on screen stay until the new ones land, under a progress
        // bar, as the rows do. Hidden ones are dropped: opening the panel later
        // must read them afresh.
        if (!keepFacets) {
            lastFacetsParams.current = facetsShown ? facetsKey : null
            if (!rowFacets) {
                showFacetsOfRows(null)
            }
            if (facetsShown) {
                haltFacetsCount()
                setFacetsLoading(true)
            } else {
                showFacetsCount(null)
                setFacets(null)
            }
        }

        await Promise.all([dataDone, graphDone, facetsDone])
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [
        source,
        state.query,
        state.columns,
        dataParams,
        graphParams,
        facetsParams,
        facets,
        state.selectedFacets.length,
        state.from,
        state.to,
        state.timeZone,
        state.showGraph,
        state.graphGroupBy,
        commit,
        facetsShown,
        loadFacets,
        startFacetsCount,
    ])

    // `run` changes identity whenever the controls change, which must NOT
    // re-trigger the auto-run; the effect reads it through a ref so it can stay
    // keyed on mount alone.
    const runRef = useRef(run)
    runRef.current = run

    const missingScope = missingScopeFields(source, state.contextColumns)
    const [scopeOpen, setScopeOpen] = useState(false)

    // The auto-run owns its own AbortController (`controller`, aborted by the
    // next run and by Cancel), so the effect only has to fire once — which is
    // what useAbortableEffect gives it across StrictMode's remount.
    //
    // A view that was just applied does NOT run: it has replaced every control
    // on the page, and re-running on its behalf would spend a query the reader
    // never asked for. The dirty Execute button is the prompt instead.
    //
    // Nor does a page opened with raw SQL in its URL: the link may come from
    // someone else, and running it would execute their SQL with the reader's
    // grants. The SQL stays in the editor until the reader presses Execute.
    //
    // A Kubernetes source waits for its metadata: a run made while it is still
    // being collected can only fail, and its error would greet the reader the
    // moment the explorer appears.
    const autoRan = useRef(false)
    const waitForMetadata = source.kind === 'kubernetes' && (!scopeRead || metadataPending)
    useAbortableEffect(() => {
        if (autoRan.current || waitForMetadata) {
            return
        }
        autoRan.current = true
        if (source.execute_query_on_open && !viewApplied && !holdAutoRun && missingScope.length === 0) {
            void runRef.current()
        }
    }, [source.execute_query_on_open, viewApplied, holdAutoRun, waitForMetadata])

    /**
     * Dragging a span on the histogram narrows the range and re-runs.
     *
     * The re-run cannot be called inline after `patch`: `run` closes over the
     * state it was built with, so it would query the OLD range. Bumping a token
     * defers it to an effect that sees the patched state.
     */
    const [rangeToken, setRangeToken] = useState(0)

    const selectRange = useCallback(
        (from: number, to: number) => {
            patch({ from: Math.round(from), to: Math.round(to) })
            setRangeToken((token) => token + 1)
        },
        [patch],
    )

    useEffect(() => {
        if (rangeToken > 0) {
            void runRef.current()
        }
    }, [rangeToken])

    // A click on another row swaps the drawer's contents by itself, and the
    // controls of the diagnostics open or close their panel by themselves.
    useOutsidePress(selectedRow !== null, '[data-qa^="table-row-"]', () => setSelectedRow(null))
    useOutsidePress(diagnosed !== null, `[${DIAGNOSTICS_CONTROL}]`, () => setDiagnosed(null))

    const cancel = () => {
        controller.current?.abort()
        facetsController.current?.abort()
        // The facets on screen are still those of an earlier run, so the next
        // run must not take them for its own.
        if (facetsLoading) {
            lastFacetsParams.current = null
        }
        setLoading(false)
        setGraphLoading(false)
        setFacetsLoading(false)
        haltFacetsCount()
        if (windowed?.running) {
            const stopped = cancelled(windowed)
            setWindowed(stopped)
            setStale(false)
            // Without the old bars: nothing will replace them now.
            if (hasCounted(stopped)) {
                setDrawn(stopped)
            }
        }
    }

    const retryGraphQuery = (query: number) => {
        const request = graphRequest.current
        if (!request || !windowed || busy) {
            return
        }
        const ac = new AbortController()
        controller.current = ac
        // The bars to keep are the ones of this run, not of the one before it.
        lastWindowed.current = hasCounted(windowed) ? { graph: windowed.graph, shape: request.shape } : null
        void retryWindow(request, windowed, query - 1, ac.signal, (next) =>
            showWindowed(next, request.from, request.to, request.shape),
        )
    }

    /**
     * Reads the next, older rows of the query on screen and puts them under it.
     * The graph and the facets are of the whole range, so they stay as they are.
     */
    const loadMore = async () => {
        if (!result || !executed?.nextPageToken || moreLoading) {
            return
        }
        const ac = new AbortController()
        moreController.current = ac
        setMoreLoading(true)
        setMoreError('')
        const response = await fetchDataNext(
            source.slug,
            { ...executed.params, page_token: executed.nextPageToken, page_size: moreSize },
            ac.signal,
        )
        if (response.aborted || ac.signal.aborted) {
            return
        }
        setMoreLoading(false)
        refreshQuota()
        const failure = readFailure(response)
        if (failure || !response.data) {
            setMoreError(failure || 'Request failed')
            return
        }
        const next = withNextPage(result, response.data)
        if (!next) {
            setMoreError('The columns of the source have changed. Execute the query again to load more rows.')
            return
        }
        setResult(next)
        setExecuted({
            ...executed,
            nextPageToken: next.next_page_token,
            shortRead: shortReadNote(response.data, moreSize),
        })
    }

    const toggleFacets = () => {
        const open = !facetPrefs.open
        updateFacetPrefs({ open })
        if (open && facets === null && !facetsLoading && !loading && facetsRequest.current) {
            lastFacetsParams.current = JSON.stringify(facetsRequest.current)
            if (isCombinedMode(source.kind)) {
                void loadFacets(facetsRequest.current)
            } else {
                void startFacetsCount(facetsRequest.current)
            }
        }
    }

    /** Goes on from where the count stopped, with a new budget, under the query and selection of its run. */
    const countMoreFacets = () => {
        const count = facetsCountNow.current
        const request = facetsCountRequest.current
        if (!count || !request || count.running || facetsLoading) {
            return
        }
        void countFacets(request, { ...count, facets: facetsOnScreen.current })
    }

    const changeSelectedFacets = setSelectedFacets
    const moveSelectedFacets = moveFacetsToQuery

    const facetTypes = useMemo(() => Object.fromEntries(facetColumns.map((c) => [c.name, c.type])), [facetColumns])

    const share = async () => {
        await navigator.clipboard.writeText(window.location.href)
        notify('URL copied to clipboard')
    }

    const addExpression = useCallback(
        (path: string, operator: string, value: unknown) => {
            if (isScopeColumn(source, path)) {
                const chosen = splitScopeValues(state.contextColumns[path])
                const picked = String(value)
                if (operator !== '=' && !chosen.includes(picked)) {
                    notify(`${path} is a scope field: choose its values above the query`)
                    return
                }
                const next = operator === '=' ? [picked] : chosen.filter((v) => v !== picked)
                setContextColumn(path, joinScopeValues(next))
                notify('Scope was updated')
                return
            }
            addQueryExpression(path, operator, value)
            notify('Query was updated')
        },
        [source, state.contextColumns, setContextColumn, addQueryExpression, notify],
    )

    const download = () => {
        const blob = new Blob([JSON.stringify(result?.rows ?? [], null, 2)], { type: 'application/json' })
        const url = URL.createObjectURL(blob)
        const link = document.createElement('a')
        link.href = url
        link.download = `${source.slug}.json`
        document.body.appendChild(link)
        link.click()
        document.body.removeChild(link)
        URL.revokeObjectURL(url)
    }

    // Nothing has been asked for yet: either this source does not self-start, or
    // a view was just applied and is waiting on Execute. Both leave the card with
    // nothing to show, so both get the prompt rather than an empty box.
    const initial = result === null && !loading && !error
    // Facets are a part of a result: before the first run there is neither the
    // panel nor its button, only the prompt.
    const aboutToAutoRun = source.execute_query_on_open && !viewApplied && !holdAutoRun && !autoRan.current
    const facetsWaitForRun = initial && facets === null && !facetsLoading && !aboutToAutoRun
    const facetsPanelOpen = facetsShown && !facetsWaitForRun
    const blocked = executeBlocked(source, state, quota)
    const empty = result !== null && result.rows.length === 0 && !error && Object.keys(fieldErrors).length === 0

    const hasMore = Boolean(executed?.nextPageToken)

    /** Every part of the range is counted, so the total is the total. */
    const complete = windowed?.windows.every(({ status }) => status === 'done') ?? false
    const matching = graph?.total ?? (complete ? windowed?.graph.total : undefined)
    const uncounted = useMemo(() => uncountedSpans(drawn?.windows ?? []), [drawn])

    const graphActions = windowed && (
        <Flex alignItems="center" gap="spacing-3">
            {windowed.windows.length > 1 && windowed.windows.some(({ status }) => status !== 'done') && (
                <WindowProgress
                    windows={windowed.windows}
                    timeZone={shownTimeZone}
                    onSelect={(window) => diagnose('graph', windowed.windows.indexOf(window) + 1)}
                />
            )}
            {reportsQueries && (
                <DiagnosticsButton
                    tab="graph"
                    open={diagnosed?.tab === 'graph'}
                    onToggle={() => toggleDiagnostics('graph')}
                    run={graphRun(windowed)}
                />
            )}
        </Flex>
    )

    const selectedColumns = (result?.columns ?? []).map((c) => c.name)
    const facetsPanelLoading =
        facetsLoading || (loading && isCombinedMode(source.kind) && state.selectedFacets.length === 0)

    // Nothing on this screen can be answered until the first collection lands,
    // so the explorer is replaced rather than rendered over empty selectors.
    if (metadataPending && metadata) {
        return <MetadataNotReady status={metadata} />
    }

    return (
        <Flex direction="column" gap="spacing-2" className={styles.root} qa="explorer">
            {/* Warns rather than blocks: the metadata below is real, just no
                longer being refreshed. */}
            {metadata?.collected && <CollectorStalled status={metadata} />}

            <ExplorerControls
                source={source}
                state={state}
                onChange={patch}
                loading={busy}
                dirty={dirty}
                onExecute={() => void run()}
                onCancel={cancel}
                onShare={() => void share()}
                onDownload={download}
                downloadDisabled={loading || !result?.rows.length}
                contextColumnsData={contextColumnsData}
                onContextColumnChange={setContextColumn}
                scopeOpen={scopeOpen}
                onScopeOpenChange={setScopeOpen}
                currentView={savedView}
                onViewChange={onViewChange}
                quota={quota}
                belowQuery={
                    <SelectedFacets
                        selected={state.selectedFacets}
                        types={facetTypes}
                        onRemove={(s) => changeSelectedFacets(removeFacetValue(state.selectedFacets, s, s.value))}
                        onMoveToQuery={moveSelectedFacets}
                        onClear={() => changeSelectedFacets([])}
                    />
                }
            />

            <FlyqlDiagnostics diagnostics={diagnostics} />

            {Object.entries(fieldErrors).map(([field, message]) => (
                <Alert key={field} theme="danger" title={field} message={message} />
            ))}
            {/* The results card is hidden after a failure, and the quota with it,
                just when a limit may be the reason. */}
            {error && (
                <Alert
                    theme="danger"
                    title="Query failed"
                    message={error}
                    layout="horizontal"
                    align="center"
                    actions={
                        failed ? (
                            <Flex alignItems="center" gap="spacing-2">
                                <LimitsWarning quota={quota} onClick={() => diagnose('limits', 1)} />
                                <DiagnosticsButton
                                    tab="logs"
                                    open={diagnosed?.tab === mainTab}
                                    onToggle={() => toggleDiagnostics(mainTab)}
                                    run={null}
                                />
                            </Flex>
                        ) : undefined
                    }
                />
            )}

            {/* A first load has no chart to keep on screen, so the card stands in
                as a skeleton — the same treatment the rows below get, and it
                keeps the histogram from shoving them down when it lands. */}
            {!failed && state.showGraph && graphLoading && graph === null && (
                <Card view="outlined" className={styles.graph} qa="explorer-graph-loading">
                    <TopProgress qa="explorer-graph-progress" />
                    <Skeleton className={styles.graphSkeleton} />
                </Card>
            )}

            {/* Only once there is something to draw: an empty chart above the
                results is a band of dead space that pushes the rows down. */}
            {!failed && state.showGraph && graph && graph.total > 0 && (
                <Card view="outlined" className={styles.graph} qa="explorer-graph">
                    {graphLoading && <TopProgress qa="explorer-graph-progress" />}
                    <Histogram
                        graph={graph}
                        rows={result?.rows ?? NO_ROWS}
                        hasMore={hasMore}
                        timeZone={shownTimeZone}
                        groupByLabel={state.graphGroupBy}
                        onRangeSelect={selectRange}
                    />
                </Card>
            )}

            {!failed && state.showGraph && windowed && !(complete && windowed.graph.total === 0) && (
                <Card view="outlined" className={styles.graph} qa={drawn ? 'explorer-graph' : 'explorer-graph-loading'}>
                    {windowed.running && windowed.windows.length === 1 && <TopProgress qa="explorer-graph-progress" />}
                    <Flex direction="column" gap="spacing-2">
                        {windowed.error && (
                            // Warning rather than danger: the rows below are still valid.
                            <Alert
                                theme="warning"
                                title={hasCounted(windowed) ? 'The rest is not counted' : 'Failed to load graph'}
                                message={windowed.error}
                            />
                        )}
                        {drawn ? (
                            <div className={stale ? styles.staleGraph : undefined}>
                                <Histogram
                                    graph={drawn.graph}
                                    rows={complete ? (result?.rows ?? NO_ROWS) : NO_ROWS}
                                    hasMore={hasMore}
                                    timeZone={shownTimeZone}
                                    groupByLabel={state.graphGroupBy}
                                    onRangeSelect={selectRange}
                                    uncounted={uncounted}
                                    actions={graphActions}
                                />
                            </div>
                        ) : (
                            <>
                                <Flex justifyContent="flex-end">{graphActions}</Flex>
                                {windowed.running && <Skeleton className={styles.graphSkeleton} />}
                            </>
                        )}
                    </Flex>
                </Card>
            )}

            <Card
                view="outlined"
                className={failed ? `${styles.results} ${styles.gone}` : styles.results}
                qa="explorer-results"
            >
                {loading && <TopProgress qa="explorer-progress" />}
                <div
                    className={styles.split}
                    data-facets-split
                    data-skeletons={facetsShown && facetsPanelLoading && facets === null && loading && result === null}
                >
                    {facetColumns.length > 0 && (
                        <FacetsPanel
                            open={facetsPanelOpen}
                            columns={facetColumns}
                            facets={facets}
                            valuesSource={facetValuesSource}
                            loading={facetsPanelLoading}
                            error={facetsError}
                            count={facetsCount}
                            ofRows={facetsOfRows}
                            searchMode={facetPrefs.search}
                            onSearchModeChange={(search) => updateFacetPrefs({ search })}
                            onCountMore={countMoreFacets}
                            diagnostics={
                                reportsQueries && (
                                    <DiagnosticsButton
                                        tab="facets"
                                        compact
                                        open={diagnosed?.tab === 'facets'}
                                        onToggle={() => toggleDiagnostics('facets')}
                                        run={facetsRun(facetsCount)}
                                    />
                                )
                            }
                            severityColumn={source.severity_column}
                            severityRulesHref={severityFromRules(source.kind) ? `/sources/${source.slug}` : null}
                            width={facetPrefs.width}
                            onWidthChange={(width) => updateFacetPrefs({ width })}
                            selected={state.selectedFacets}
                            onSelectedChange={changeSelectedFacets}
                            onClose={toggleFacets}
                        />
                    )}
                    <div className={facetsPanelOpen ? `${styles.table} ${styles.tableBesidePanel}` : styles.table}>
                        {/* What the run returned on the left, where the reader stands
                    against the limits on the right: state, not parameters. */}
                        <div className={styles.status}>
                            {!facetsShown && !facetsWaitForRun && (
                                <FacetsToggle
                                    open={false}
                                    onToggle={toggleFacets}
                                    disabled={facetColumns.length === 0}
                                />
                            )}
                            {result && (
                                <LimitMessage
                                    rowsCount={result.rows.length}
                                    totalCount={matching}
                                    message={resultNotes(result)}
                                    canLoadMore={hasMore}
                                />
                            )}
                            {!failed && (
                                <Flex alignItems="center" gap="spacing-2" className={styles.statusEnd}>
                                    <LimitsWarning quota={quota} onClick={() => diagnose('limits', 1)} />
                                    <DiagnosticsButton
                                        tab="logs"
                                        open={diagnosed?.tab === mainTab}
                                        onToggle={() => toggleDiagnostics(mainTab)}
                                        run={reportsQueries && !loading ? logsRead : null}
                                    />
                                </Flex>
                            )}
                        </div>
                        {loading && result === null ? (
                            <Skeleton className={styles.tableSkeleton} />
                        ) : missingScope.length > 0 && (initial || empty) ? (
                            <EmptyState
                                qa="explorer-scope-required"
                                reason="needs-scope"
                                title="This source needs a scope"
                                description={`Choose ${listScopeLabels(source, missingScope)} to run a query.`}
                                actions={[{ text: 'Define scope', onClick: () => setScopeOpen(true) }]}
                            />
                        ) : initial ? (
                            <EmptyState
                                qa="explorer-ready"
                                reason="ready"
                                title="Ready to explore"
                                description={blocked || 'Nothing runs until you execute the query.'}
                                actions={blocked ? undefined : [{ text: 'Execute', onClick: () => void run() }]}
                            />
                        ) : empty ? (
                            <EmptyState
                                qa="explorer-no-rows"
                                reason="no-match"
                                title="No logs found"
                                description={
                                    // With a message the read was cut short, and the line above says how.
                                    result?.message
                                        ? undefined
                                        : `Nothing matches this time range${source.scope?.length ? ', scope' : ''} and query.`
                                }
                                actions={
                                    source.scope?.length
                                        ? [{ text: 'Change scope', onClick: () => setScopeOpen(true) }]
                                        : undefined
                                }
                            />
                        ) : result ? (
                            <>
                                <LogTable
                                    rows={result.rows}
                                    columns={result.columns}
                                    timeZone={shownTimeZone}
                                    onRowClick={openRow}
                                    descriptions={columnDescriptions}
                                />
                                {executed && (
                                    <LoadMoreBar
                                        rowsCount={result.rows.length}
                                        totalCount={matching}
                                        hasMore={hasMore}
                                        incomplete={resultNotes(result) !== ''}
                                        limit={executed.params.limit}
                                        size={moreSize}
                                        onSizeChange={setMoreSize}
                                        onLoad={() => void loadMore()}
                                        loading={moreLoading}
                                        disabled={loading}
                                        error={moreError}
                                        shortRead={executed.shortRead}
                                    />
                                )}
                            </>
                        ) : null}
                    </div>
                </div>
            </Card>

            <Drawer
                open={selectedRow !== null}
                onOpenChange={(open) => !open && setSelectedRow(null)}
                placement="right"
                hideVeil
                className={drawer.root}
                contentClassName={`${drawer.sheet} ${drawer.wide}`}
            >
                {selectedRow && (
                    <LogRowDrawer
                        source={source}
                        row={selectedRow}
                        timeZone={shownTimeZone}
                        selectedColumns={selectedColumns}
                        onAddExpression={addExpression}
                        onClose={() => setSelectedRow(null)}
                    />
                )}
            </Drawer>

            {/* Not modal, or it would close on any focus outside. Clicks
                outside are handled above, so that its own controls still work. */}
            <Drawer
                open={diagnosed !== null}
                onOpenChange={(open, _event, reason) => !open && reason === 'escape-key' && setDiagnosed(null)}
                placement="right"
                hideVeil
                disableModal
                disableOutsideClick
                disableBodyScrollLock
                className={drawer.root}
                contentClassName={`${drawer.sheet} ${styles.diagnosticsDrawer}`}
                aria-label="Diagnostics"
            >
                {diagnosed && (
                    <QueryDiagnosticsPanel
                        runs={
                            reportsQueries
                                ? { logs: logsRead, graph: graphRun(windowed), facets: facetsRun(facetsCount) }
                                : undefined
                        }
                        facets={facetColumns.length > 0}
                        reading={loading}
                        onRetry={(tab, query) => (tab === 'facets' ? countMoreFacets() : retryGraphQuery(query))}
                        retryDisabled={busy}
                        source={source.slug}
                        quota={quota}
                        tab={diagnosed.tab}
                        selected={diagnosed.query}
                        onSelect={diagnose}
                        timeZone={shownTimeZone}
                        showQueries={source.permissions.includes('view_request_diagnostics')}
                        onClose={() => setDiagnosed(null)}
                    />
                )}
            </Drawer>
        </Flex>
    )
}
