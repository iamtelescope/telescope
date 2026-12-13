import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Card, Drawer, Flex, Skeleton, Text } from '@gravity-ui/uikit'

import {
    fetchData,
    fetchContextColumnsData,
    fetchDataAndGraph,
    fetchGraphData,
    isCombinedMode,
    type ContextColumnsData,
    type DataResult,
    type GraphResult,
    type LogRow,
} from '@/api/explorer'
import type { SavedView } from '@/api/savedViews'
import type { Source } from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { QuotaButton } from '@/guardrails/QuotaButton'
import { useQuota } from '@/guardrails/useQuota'
import { TopProgress } from '@/components/common/TopProgress'
import { useNotify } from '@/app/useResponseToast'
import { validateFlyqlInputs, type FlyqlDiagnostic } from '@/sdk/flyqlValidator'
import { ExplorerControls } from './ExplorerControls'
import { FlyqlDiagnostics } from './FlyqlDiagnostics'
import { Histogram } from './Histogram'
import { CollectorStalled } from './CollectorStalled'
import { MetadataNotReady } from './MetadataNotReady'
import { LimitMessage } from './LimitMessage'
import { LogRowDrawer } from './LogRowDrawer'
import { LogTable } from './LogTable'
import type { ViewChangeHandler } from './SavedViews'
import { useExplorerState } from './useExplorerState'
import styles from './Explorer.module.css'

/** How often a not-yet-ready Kubernetes source rechecks its collection status. */
const metadataPollMs = 5000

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
    const [graph, setGraph] = useState<GraphResult | null>(null)
    const [loading, setLoading] = useState(false)
    /**
     * The graph is a request of its own and routinely outlives the rows, so it
     * carries its own flag: one shared one left the finished half of the pair
     * looking like it was still running.
     */
    const [graphLoading, setGraphLoading] = useState(false)
    const [error, setError] = useState('')
    const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
    /**
     * The graph request fails independently of the data one — most often on a
     * `group_by` the source cannot group on. Kept separate so a broken chart
     * reports itself instead of silently vanishing, and never blanks the rows.
     */
    const [graphError, setGraphError] = useState('')
    const [diagnostics, setDiagnostics] = useState<FlyqlDiagnostic[]>([])
    const [selectedRow, setSelectedRow] = useState<LogRow | null>(null)
    /** The timezone the visible rows were rendered in, not the pending one. */
    const [shownTimeZone, setShownTimeZone] = useState(state.timeZone)

    const [contextColumnsData, setContextColumnsData] = useState<ContextColumnsData | null>(null)

    const { quota, refresh: refreshQuota, peek: peekQuota } = useQuota(source.slug)
    /** Re-read the limits once a run settles, so the widget says where it left the reader. */
    const busy = loading || graphLoading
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
        setGraphLoading(state.showGraph)
        setError('')
        setFieldErrors({})
        setGraphError('')
        setShownTimeZone(state.timeZone)

        // Docker and Kubernetes stream once and derive the histogram from the
        // same pass, so they take one combined request instead of two.
        if (isCombinedMode(source.kind)) {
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
        // one. The graph request is what carries the TOTAL row count, so it is
        // made even before the histogram is drawn -- without it there is no way
        // to tell the reader that the result was truncated.
        //
        // The two are independent in both directions: a failed graph must not
        // blank the rows, and a failed query must not swallow the reason the
        // chart is missing.
        const dataDone = fetchData(source.slug, dataParams, ac.signal).then((dataResponse) => {
            if (dataResponse.aborted) {
                return
            }
            setLoading(false)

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

        if (!state.showGraph) {
            setGraph(null)
        }

        const graphDone = state.showGraph
            ? fetchGraphData(source.slug, graphParams, ac.signal).then((graphResponse) => {
                  if (graphResponse.aborted) {
                      return
                  }
                  setGraphLoading(false)

                  if (graphResponse.result && !graphResponse.validation.result) {
                      const fields = Object.entries(graphResponse.validation.fields).map(
                          ([field, message]) => `${field}: ${message}`,
                      )
                      setGraph(null)
                      setGraphError(
                          [...graphResponse.validation.non_field, ...fields].join('; ') || 'invalid parameters given',
                      )
                  } else if (!graphResponse.result) {
                      setGraph(null)
                      setGraphError(graphResponse.errors.join('; ') || 'Request failed')
                  } else {
                      setGraph(graphResponse.data ?? null)
                  }
              })
            : Promise.resolve()

        await Promise.all([dataDone, graphDone])
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [
        source,
        state.query,
        state.columns,
        dataParams,
        graphParams,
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
        if (source.execute_query_on_open && !viewApplied && !holdAutoRun) {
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

    /**
     * Dismiss the row detail on a click elsewhere.
     *
     * The drawer has no veil, so clicks reach the page underneath — which is
     * what lets another row swap the drawer's contents. That row's own handler
     * does the swapping, so clicks landing on a row are left alone here;
     * closing them would fight it and the drawer would flicker shut and open.
     *
     * mousedown rather than click: the click that OPENED the drawer has already
     * finished dispatching by the time this effect attaches, so the drawer
     * cannot close itself on the very interaction that opened it.
     */
    useEffect(() => {
        if (selectedRow === null) {
            return
        }
        const onMouseDown = (event: globalThis.MouseEvent) => {
            const target = event.target as Element | null
            if (!target?.closest) {
                return
            }
            if (target.closest('[data-qa="log-row-drawer"]') || target.closest('.g-drawer')) {
                return
            }
            if (target.closest('[data-qa^="table-row-"]')) {
                return
            }
            setSelectedRow(null)
        }
        document.addEventListener('mousedown', onMouseDown)
        return () => document.removeEventListener('mousedown', onMouseDown)
    }, [selectedRow])

    const cancel = () => {
        controller.current?.abort()
        setLoading(false)
        setGraphLoading(false)
    }

    const share = async () => {
        await navigator.clipboard.writeText(window.location.href)
        notify('URL copied to clipboard')
    }

    const addExpression = useCallback(
        (path: string, operator: string, value: unknown) => {
            addQueryExpression(path, operator, value)
            notify('Query was updated')
        },
        [addQueryExpression, notify],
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
                loading={loading || graphLoading}
                dirty={dirty}
                onExecute={() => void run()}
                onCancel={cancel}
                onShare={() => void share()}
                onDownload={download}
                downloadDisabled={loading || !result?.rows.length}
                contextColumnsData={contextColumnsData}
                onContextColumnChange={setContextColumn}
                currentView={savedView}
                onViewChange={onViewChange}
                quota={quota}
            />

            <FlyqlDiagnostics diagnostics={diagnostics} />

            {Object.entries(fieldErrors).map(([field, message]) => (
                <Alert key={field} theme="danger" title={field} message={message} />
            ))}
            {error && <Alert theme="danger" title="Query failed" message={error} />}

            {/* A chart that cannot be drawn says why. Warning rather than
                danger: the rows below are still valid, only the graph is not. */}
            {state.showGraph && graphError && (
                <Alert theme="warning" title="Failed to load graph" message={graphError} />
            )}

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
            {state.showGraph && graph && graph.timestamps.length > 0 && (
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

            <Card view="outlined" className={styles.results} qa="explorer-results">
                {loading && <TopProgress qa="explorer-progress" />}
                {/* What the run returned on the left, where the reader stands
                    against the limits on the right: state, not parameters. */}
                <div className={styles.status}>
                    {result && (
                        <LimitMessage
                            rowsCount={result.rows.length}
                            totalCount={graph?.total}
                            message={result.message}
                        />
                    )}
                    {quota && (
                        <div className={styles.statusEnd}>
                            <QuotaButton source={source.slug} quota={quota} onPeek={peekQuota} />
                        </div>
                    )}
                </div>
                {loading && result === null ? (
                    <Skeleton style={{ height: 400 }} />
                ) : initial ? (
                    <Flex direction="column" alignItems="center" gap="spacing-2" className={styles.initial}>
                        <Text variant="subheader-2">Ready to explore</Text>
                        <Text variant="body-1" color="secondary">
                            This source is configured not to load data automatically.
                        </Text>
                        <Text variant="body-1" color="secondary">
                            Press Execute to run the query.
                        </Text>
                    </Flex>
                ) : result ? (
                    <LogTable
                        rows={result.rows}
                        columns={result.columns}
                        timeZone={shownTimeZone}
                        onRowClick={setSelectedRow}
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
        </Flex>
    )
}
