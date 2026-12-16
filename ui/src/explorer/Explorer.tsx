import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Card, Drawer, Flex, Skeleton } from '@gravity-ui/uikit'

import {
    fetchData,
    fetchContextColumnsData,
    fetchDataAndGraph,
    isCombinedMode,
    type ContextColumnsData,
    type DataResult,
    type GraphResult,
    type LogRow,
} from '@/api/explorer'
import type { SavedView } from '@/api/savedViews'
import type { Source } from '@/api/sources'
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
import { graphRun, logsRun, type DiagnosedRun } from './diagnosedRun'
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
import styles from './Explorer.module.css'

/** How often a not-yet-ready Kubernetes source rechecks its collection status. */
const metadataPollMs = 5000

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
    const { state, patch, setContextColumn, addQueryExpression, commit, dirty, dataParams, graphParams, holdAutoRun } =
        useExplorerState(source, savedView, viewApplied)
    const columnDescriptions = useMemo(
        () =>
            Object.fromEntries(
                Object.entries(source.columns ?? {}).map(([name, column]) => [name, column.description ?? '']),
            ),
        [source.columns],
    )

    const [result, setResult] = useState<DataResult | null>(null)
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
    const openRow = (row: LogRow) => {
        setDiagnosed(null)
        setSelectedRow(row)
    }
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

    const { quota, refresh: refreshQuota, peek: peekQuota } = useQuota(source.slug)
    /** Re-read the limits once a run settles, so the widget says where it left the reader. */
    const busy = loading || graphLoading || Boolean(windowed?.running)
    const wasBusy = useRef(false)
    useEffect(() => {
        if (wasBusy.current && !busy) {
            refreshQuota()
        }
        wasBusy.current = busy
    }, [busy, refreshQuota])

    const controller = useRef<AbortController | null>(null)

    /**
     * Bumped to refetch the scope data. Kubernetes metadata is collected in the
     * background, so a source that is not ready yet polls itself into existence
     * instead of making someone reload the page.
     */
    const [scopeReloads, setScopeReloads] = useState(0)

    /**
     * What this source can be scoped by — Docker's containers, and later the
     * Kubernetes contexts. A failure is silent where it only costs the selector
     * and the query still works unscoped; for Kubernetes the response also
     * carries collection status, which gates the whole explorer below.
     */
    useAbortableEffect(
        (signal) => {
            void fetchContextColumnsData(source.slug, signal).then((response) => {
                if (!response.aborted && response.result && response.data) {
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
        commit()

        // Pre-flight the FlyQL inputs against the source schema. The URL is
        // committed first regardless, so a link to a broken query still
        // reproduces it — it just does not spend a round-trip proving it.
        const check = validateFlyqlInputs(source, { query: state.query, columns: state.columns })
        setDiagnostics(check.diagnostics)
        if (!check.valid) {
            // A run that was in flight has just been aborted, and its handler
            // returns early without clearing this.
            setLoading(false)
            setGraphLoading(false)
            return
        }

        const ac = new AbortController()
        controller.current = ac

        setLoading(true)
        setError('')
        setFieldErrors({})
        setShownTimeZone(state.timeZone)

        // Docker and Kubernetes stream once and derive the histogram from the
        // same pass, so they take one combined request instead of two.
        if (isCombinedMode(source.kind)) {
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
            if (response.result && !response.validation.result) {
                setFieldErrors(response.validation.fields)
                setError(response.validation.non_field.join('; '))
                return
            }
            if (!response.result) {
                setError(response.errors.join('; ') || 'Request failed')
                return
            }
            const combined = response.data
            setResult(combined ? { columns: combined.columns, rows: combined.rows, message: combined.message } : null)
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
        const dataDone = fetchData(source.slug, dataParams, ac.signal).then((dataResponse) => {
            if (dataResponse.aborted) {
                return
            }
            setLoading(false)
            setLogsRead(logsRun(dataResponse.data?.windows, performance.now() - dataBegan))

            if (dataResponse.result && !dataResponse.validation.result) {
                setFieldErrors(dataResponse.validation.fields)
                setError(dataResponse.validation.non_field.join('; '))
                return
            }
            if (!dataResponse.result) {
                setError(dataResponse.errors.join('; ') || 'Request failed')
                return
            }

            setResult(dataResponse.data ?? null)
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

        await Promise.all([dataDone, graphDone])
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [
        source,
        state.query,
        state.columns,
        dataParams,
        graphParams,
        state.from,
        state.to,
        state.timeZone,
        state.showGraph,
        state.graphGroupBy,
        commit,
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
    useAbortableEffect(() => {
        if (source.execute_query_on_open && !viewApplied && !holdAutoRun && missingScope.length === 0) {
            void runRef.current()
        }
    }, [source.execute_query_on_open, viewApplied, holdAutoRun])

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
        setLoading(false)
        setGraphLoading(false)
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
    const blocked = executeBlocked(source, state, quota)
    const empty = result !== null && result.rows.length === 0 && !error && Object.keys(fieldErrors).length === 0

    /** Every part of the range is counted, so the total is the total. */
    const complete = windowed?.windows.every(({ status }) => status === 'done') ?? false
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
            />

            <FlyqlDiagnostics diagnostics={diagnostics} />

            {Object.entries(fieldErrors).map(([field, message]) => (
                <Alert key={field} theme="danger" title={field} message={message} />
            ))}
            {error && <Alert theme="danger" title="Query failed" message={error} />}

            {/* A first load has no chart to keep on screen, so the card stands in
                as a skeleton — the same treatment the rows below get, and it
                keeps the histogram from shoving them down when it lands. */}
            {state.showGraph && graphLoading && graph === null && (
                <Card view="outlined" className={styles.graph} qa="explorer-graph-loading">
                    <TopProgress qa="explorer-graph-progress" />
                    <Skeleton className={styles.graphSkeleton} />
                </Card>
            )}

            {/* Only once there is something to draw: an empty chart above the
                results is a band of dead space that pushes the rows down. */}
            {state.showGraph && graph && graph.total > 0 && (
                <Card view="outlined" className={styles.graph} qa="explorer-graph">
                    {graphLoading && <TopProgress qa="explorer-graph-progress" />}
                    <Histogram
                        graph={graph}
                        rows={result?.rows ?? []}
                        timeZone={shownTimeZone}
                        groupByLabel={state.graphGroupBy}
                        onRangeSelect={selectRange}
                    />
                </Card>
            )}

            {state.showGraph && windowed && !(complete && windowed.graph.total === 0) && (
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

            <Card view="outlined" className={styles.results} qa="explorer-results">
                {loading && <TopProgress qa="explorer-progress" />}
                {/* What the run returned on the left, where the reader stands
                    against the limits on the right: state, not parameters. */}
                <div className={styles.status}>
                    {result && (
                        <LimitMessage
                            rowsCount={result.rows.length}
                            totalCount={graph?.total ?? (complete ? windowed?.graph.total : undefined)}
                            message={result.message}
                        />
                    )}
                    <Flex alignItems="center" gap="spacing-2" className={styles.statusEnd}>
                        <LimitsWarning quota={quota} onClick={() => diagnose('limits', 1)} />
                        <DiagnosticsButton
                            tab="logs"
                            open={diagnosed?.tab === mainTab}
                            onToggle={() => toggleDiagnostics(mainTab)}
                            run={reportsQueries && !loading ? logsRead : null}
                        />
                    </Flex>
                </div>
                {loading && result === null ? (
                    <Skeleton style={{ height: 400 }} />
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
                    <LogTable
                        rows={result.rows}
                        columns={result.columns}
                        timeZone={shownTimeZone}
                        onRowClick={openRow}
                        descriptions={columnDescriptions}
                    />
                ) : null}
            </Card>

            <Drawer
                open={selectedRow !== null}
                onOpenChange={(open) => !open && setSelectedRow(null)}
                placement="right"
                hideVeil
                className={styles.drawerRoot}
                contentClassName={styles.drawer}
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
                className={styles.drawerRoot}
                contentClassName={styles.diagnosticsDrawer}
                aria-label="Diagnostics"
            >
                {diagnosed && (
                    <QueryDiagnosticsPanel
                        runs={reportsQueries ? { logs: logsRead, graph: graphRun(windowed) } : undefined}
                        reading={loading}
                        onRetry={retryGraphQuery}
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
