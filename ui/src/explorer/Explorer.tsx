import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Card, Drawer, Flex, Skeleton, Text } from '@gravity-ui/uikit'

import {
    fetchData,
    fetchContextColumnsData,
    fetchDataAndGraph,
    fetchFacets,
    fetchGraphData,
    isCombinedMode,
    type ContextColumnsData,
    type DataResult,
    type FacetsParams,
    type FacetsResponse,
    type FacetsResult,
    type GraphResult,
    type LogRow,
} from '@/api/explorer'
import type { UIResponse } from '@/api/http'
import type { SavedView } from '@/api/savedViews'
import { severityFromRules, type Source } from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { QuotaButton } from '@/guardrails/QuotaButton'
import { useQuota } from '@/guardrails/useQuota'
import { TopProgress } from '@/components/common/TopProgress'
import { useNotify } from '@/app/useResponseToast'
import { validateFlyqlInputs, type FlyqlDiagnostic } from '@/sdk/flyqlValidator'
import { ExplorerControls } from './ExplorerControls'
import { FlyqlDiagnostics } from './FlyqlDiagnostics'
import { FacetsPanel } from './FacetsPanel'
import { FacetsToggle } from './FacetsToggle'
import { SelectedFacets } from './SelectedFacets'
import {
    readFacetPanelPrefs,
    removeFacetValue,
    sourceFacetColumns,
    withNarrowedCounts,
    withoutNarrowedCounts,
    writeFacetPanelPrefs,
    type FacetPanelPrefs,
} from './facets'
import type { FacetValuesSource } from './useFacetValues'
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

/** How long a change of the selected facet values waits for one more before it counts them. */
const recountDelayMs = 600

/**
 * How much later than the rows the graph and the facets go: with one place left
 * under a concurrency limit, it is the rows that get it.
 */
const rowsHeadStartMs = 50

const wait = (ms: number) => new Promise<void>((resolve) => window.setTimeout(resolve, ms))

/** Why a read of facets failed, or an empty text. */
function facetsFailure(response: UIResponse<FacetsResponse>): string {
    if (!response.result) {
        return response.errors.join('; ') || 'Request failed'
    }
    if (!response.validation.result) {
        const fields = Object.entries(response.validation.fields).map(([field, message]) => `${field}: ${message}`)
        return [...response.validation.non_field, ...fields].join('; ') || 'invalid parameters given'
    }
    return ''
}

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
    const [graph, setGraph] = useState<GraphResult | null>(null)
    const [loading, setLoading] = useState(false)
    /**
     * The graph is a request of its own and routinely outlives the rows, so it
     * carries its own flag: one shared one left the finished half of the pair
     * looking like it was still running.
     */
    const [graphLoading, setGraphLoading] = useState(false)
    const [error, setError] = useState('')
    const [failed, setFailed] = useState(false)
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

    const facetColumns = useMemo(() => sourceFacetColumns(source), [source])
    const [facetPrefs, setFacetPrefs] = useState<FacetPanelPrefs>(() => readFacetPanelPrefs(source.slug))
    const facetsShown = facetPrefs.open && facetColumns.length > 0
    const [facets, setFacets] = useState<FacetsResult | null>(null)
    const [facetsLoading, setFacetsLoading] = useState(false)
    /** A new selection waits for its count: the panel says so from the click on. */
    const [recountPending, setRecountPending] = useState(false)
    const [facetsError, setFacetsError] = useState('')
    const facetsController = useRef<AbortController | null>(null)
    const lastFacetsParams = useRef<string | null>(null)
    const facetsRequest = useRef<FacetsParams | null>(null)
    /** The range the facets on screen are of; null until those of the last run land. */
    const facetsRange = useRef<{ from: number; to: number } | null>(null)
    /** What the facets on screen were read with: more values of one are read the same way. */
    const [facetsRead, setFacetsRead] = useState<{ run: number; narrow: string; params: FacetsParams | null }>({
        run: 0,
        narrow: '',
        params: null,
    })
    const setCountedNarrow = useCallback((narrow: string) => setFacetsRead((current) => ({ ...current, narrow })), [])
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
        async (params: FacetsParams, { delay = 0, recount = false } = {}) => {
            const range = recount ? facetsRange.current : null
            facetsRange.current = range
            facetsController.current?.abort()
            const ac = new AbortController()
            facetsController.current = ac
            setFacetsLoading(true)
            setFacetsError('')
            if (delay > 0) {
                await wait(delay)
            }
            const response = await fetchFacets(source.slug, { ...params, ...range }, ac.signal)
            if (response.aborted) {
                return
            }
            setFacetsLoading(false)
            const fail = () => {
                if (range) {
                    lastFacetsParams.current = null
                    setFacets((current) => current && withoutNarrowedCounts(current))
                    setCountedNarrow('')
                } else {
                    setFacets(null)
                }
            }
            const failure = facetsFailure(response)
            if (failure || !response.result) {
                fail()
                setFacetsError(failure)
            } else {
                const data = response.data
                if (!data) {
                    setFacets(null)
                } else if (range) {
                    setFacets((current) => (current ? withNarrowedCounts(current, data.facets) : data.facets))
                    setCountedNarrow(params.narrow_query ?? '')
                } else {
                    facetsRange.current = { from: data.from, to: data.to }
                    setFacets(data.facets)
                    setFacetsRead((current) => ({
                        run: current.run + 1,
                        narrow: params.narrow_query ?? '',
                        params: { ...params, from: data.from, to: data.to },
                    }))
                }
            }
        },
        [source.slug, setCountedNarrow],
    )

    const { quota, refresh: refreshQuota, peek: peekQuota } = useQuota(source.slug)
    /** Re-read the limits once a run settles, so the widget says where it left the reader. */
    const busy = loading || graphLoading || facetsLoading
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
                    error: facetsFailure(response),
                }
            },
        }),
        [facetsRead, source.slug, refreshQuota],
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
        setGraphLoading(state.showGraph)
        setError('')
        setFailed(false)
        setFieldErrors({})
        setGraphError('')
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
                fail()
                return
            }
            if (!dataResponse.result) {
                setError(dataResponse.errors.join('; ') || 'Request failed')
                fail()
                return
            }

            setResult(dataResponse.data ?? null)
        })

        if (!state.showGraph) {
            setGraph(null)
        }

        const graphDone = state.showGraph
            ? wait(rowsHeadStartMs)
                  .then(() => fetchGraphData(source.slug, graphParams, ac.signal))
                  .then((graphResponse) => {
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
                              [...graphResponse.validation.non_field, ...fields].join('; ') ||
                                  'invalid parameters given',
                          )
                      } else if (!graphResponse.result) {
                          setGraph(null)
                          setGraphError(graphResponse.errors.join('; ') || 'Request failed')
                      } else {
                          setGraph(graphResponse.data ?? null)
                      }
                  })
            : Promise.resolve()

        let facetsDone: Promise<void> = Promise.resolve()
        // The facets on screen stay until the new ones land, under a progress
        // bar, as the rows do. Hidden ones are dropped: opening the panel later
        // must read them afresh.
        if (!keepFacets) {
            lastFacetsParams.current = facetsShown ? facetsKey : null
            if (facetsShown) {
                facetsDone = loadFacets(facetsParams, { delay: rowsHeadStartMs })
            } else {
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
        state.timeZone,
        state.showGraph,
        state.graphGroupBy,
        commit,
        facetsShown,
        loadFacets,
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
        if (source.execute_query_on_open && !viewApplied && !holdAutoRun) {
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
        facetsController.current?.abort()
        // The facets on screen are still those of an earlier run, so the next
        // run must not take them for its own.
        if (facetsLoading) {
            lastFacetsParams.current = null
        }
        setLoading(false)
        setGraphLoading(false)
        setFacetsLoading(false)
    }

    const toggleFacets = () => {
        const open = !facetPrefs.open
        updateFacetPrefs({ open })
        if (open && facets === null && !facetsLoading && !loading && facetsRequest.current) {
            lastFacetsParams.current = JSON.stringify(facetsRequest.current)
            void loadFacets(facetsRequest.current)
        }
    }

    /**
     * A change of the selection counts the values again at once, without
     * Execute: under the query of the last run, not the one being typed, since
     * that is what the counts on screen are of.
     */
    const narrowQuery = facetsParams.narrow_query ?? ''
    const canRecount = !isCombinedMode(source.kind) && facetsShown && !failed && facets !== null
    useEffect(() => {
        if (!canRecount) {
            return
        }
        const next = () => {
            if (!facetsRequest.current) {
                return null
            }
            const params: FacetsParams = { ...facetsRequest.current }
            delete params.narrow_query
            if (narrowQuery) {
                params.narrow_query = narrowQuery
            }
            const key = JSON.stringify(params)
            return key === lastFacetsParams.current ? null : { params, key }
        }
        const now = next()
        if (!now) {
            return
        }
        if (!narrowQuery && facetsRange.current) {
            facetsController.current?.abort()
            setFacetsLoading(false)
            setFacetsError('')
            facetsRequest.current = now.params
            lastFacetsParams.current = now.key
            setFacets((current) => current && withoutNarrowedCounts(current))
            setCountedNarrow('')
            return
        }
        // The count in flight is of a selection that is gone: stopped now, not
        // when the next one starts. The progress bar stays on until that one lands.
        if (facetsLoading) {
            facetsController.current?.abort()
            lastFacetsParams.current = null
        }
        setRecountPending(true)
        const timer = window.setTimeout(() => {
            setRecountPending(false)
            // A run in the meantime has already asked for these counts.
            const due = next()
            if (due) {
                facetsRequest.current = due.params
                lastFacetsParams.current = due.key
                void loadFacets(due.params, { recount: true })
            }
        }, recountDelayMs)
        return () => {
            window.clearTimeout(timer)
            setRecountPending(false)
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [narrowQuery, canRecount, loadFacets, setCountedNarrow])

    const changeSelectedFacets = setSelectedFacets
    const moveSelectedFacets = moveFacetsToQuery

    const facetTypes = useMemo(() => Object.fromEntries(facetColumns.map((c) => [c.name, c.type])), [facetColumns])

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
    // Facets are a part of a result: before the first run there is neither the
    // panel nor its button, only the prompt.
    const aboutToAutoRun = source.execute_query_on_open && !viewApplied && !holdAutoRun && !autoRan.current
    const facetsWaitForRun = initial && facets === null && !facetsLoading && !aboutToAutoRun
    const facetsPanelOpen = facetsShown && !facetsWaitForRun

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
                        failed && quota ? (
                            <QuotaButton source={source.slug} quota={quota} onPeek={peekQuota} />
                        ) : undefined
                    }
                />
            )}

            {/* A chart that cannot be drawn says why. Warning rather than
                danger: the rows below are still valid, only the graph is not. */}
            {!failed && state.showGraph && graphError && (
                <Alert theme="warning" title="Failed to load graph" message={graphError} />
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
            {!failed && state.showGraph && graph && graph.timestamps.length > 0 && (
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
                            loading={facetsPanelLoading || recountPending}
                            error={facetsError}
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
                                    totalCount={graph?.total}
                                    message={result.message}
                                />
                            )}
                            {quota && !failed && (
                                <div className={styles.statusEnd}>
                                    <QuotaButton source={source.slug} quota={quota} onPeek={peekQuota} />
                                </div>
                            )}
                        </div>
                        {loading && result === null ? (
                            <Skeleton className={styles.tableSkeleton} />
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
                    </div>
                </div>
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
