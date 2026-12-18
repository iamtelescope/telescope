import { lazy, Suspense, useMemo, useRef, useState, type ReactNode, type Ref } from 'react'
import { Button, Flex, Select, Skeleton, Spin, Text, Tooltip } from '@gravity-ui/uikit'
import { ArrowShapeDownToLine, Eye, EyeSlash, Link, PlayFill } from '@gravity-ui/icons'

import type { ContextColumnsData } from '@/api/explorer'
import type { Quota } from '@/api/guardrails'
import type { SavedView } from '@/api/savedViews'
import { canRawQuery, type Source } from '@/api/sources'
import { ColumnsEditor } from './ColumnsEditor'
import { ContextColumns } from './ContextColumns'
import { DatetimePicker } from './DatetimePicker'
import { ExplorerSettings } from './ExplorerSettings'
import { QueryEditor } from './QueryEditor'
import { PageActions } from '@/components/layout/Page'
import { executeBlocked, rangeRefusal } from './executeBlocked'
import { SavedViews, type ViewChangeHandler } from './SavedViews'
import { LIMITS, toViewData, type ExplorerState } from './useExplorerState'
import styles from './ExplorerControls.module.css'

/**
 * Monaco is far larger than the rest of the app put together, and only callers
 * with the raw_query grant who switch it on ever see it — so it is split out
 * and fetched on demand rather than shipped in the main bundle.
 */
const RawQueryEditor = lazy(() => import('./RawQueryEditor'))

interface ExplorerControlsProps {
    source: Source
    state: ExplorerState
    onChange: (patch: Partial<ExplorerState>) => void
    loading: boolean
    /** Controls have drifted from the results on screen. */
    dirty: boolean
    onExecute: () => void
    onCancel: () => void
    onShare: () => void
    onDownload: () => void
    downloadDisabled: boolean
    /** Per-kind scope options; null until fetched, or for kinds with none. */
    contextColumnsData: ContextColumnsData | null
    onContextColumnChange: (name: string, value: string) => void
    scopeOpen: boolean
    onScopeOpenChange: (open: boolean) => void
    /** The saved view in effect, or null for the default view. */
    currentView: SavedView | null
    onViewChange: ViewChangeHandler
    /** The reader's limits on this source; null until read, or when it failed. */
    quota: Quota | null
    /** Shown right under the query editor: the values chosen in the facets panel. */
    belowQuery?: ReactNode
}

export function ExplorerControls({
    source,
    state,
    onChange,
    loading,
    dirty,
    onExecute,
    onCancel,
    onShare,
    onDownload,
    downloadDisabled,
    contextColumnsData,
    onContextColumnChange,
    scopeOpen,
    onScopeOpenChange,
    currentView,
    onViewChange,
    quota,
    belowQuery,
}: ExplorerControlsProps) {
    /**
     * Collapses the scope selectors and both editors, leaving only the action
     * bar. On a long result the filters are a fixed strip of screen that has
     * already done its job, and hiding them buys back four rows of table.
     */
    const [hideFilters, setHideFilters] = useState(false)

    /**
     * Opens automatically when a raw query arrives from the URL, so a shared
     * link does not hide the SQL it is actually running.
     */
    const [showRawQuery, setShowRawQuery] = useState(Boolean(state.rawQuery))

    /**
     * The SQL as it was when the editor was last collapsed. Collapsing must
     * clear the live value — an invisible WHERE clause applied to every
     * subsequent search is a trap — but throwing the text away means a
     * mis-click costs the whole query, so it is parked here and restored.
     */
    const stashedRawQuery = useRef('')

    const rangeError = rangeRefusal(state, quota)
    const blocked = executeBlocked(source, state, quota)
    const execute = blocked ? () => {} : onExecute

    const toggleRawQuery = (next: boolean) => {
        setShowRawQuery(next)
        if (next) {
            if (stashedRawQuery.current) {
                onChange({ rawQuery: stashedRawQuery.current })
            }
            return
        }
        stashedRawQuery.current = state.rawQuery
        onChange({ rawQuery: '' })
    }

    /**
     * A shared link can carry any `limit`, not just one of the presets. Folding
     * the active value in keeps the Select from rendering blank and from
     * silently rewriting the limit the sender was actually looking at.
     */
    const limitOptions = useMemo(() => {
        const values = LIMITS.includes(state.limit) ? LIMITS : [...LIMITS, state.limit].sort((a, b) => a - b)
        return values.map((n) => ({ value: String(n), content: String(n) }))
    }, [state.limit])

    return (
        // The whole block, editors included -- the documentation shots want the
        // controls as one picture, and `explorer-filters` below is only the half
        // that folds away.
        <Flex direction="column" gap="spacing-2" qa="explorer-controls">
            <Flex gap="spacing-2" alignItems="center" wrap>
                {/* One button that flips to Cancel, so a running query is always
                    stoppable from the same place it was started. */}
                {/* A disabled button takes no pointer events, so the tooltip hangs on
                    a wrapper around it. */}
                <Tooltip content={blocked} disabled={loading || !blocked} openDelay={150}>
                    <span className={styles.executeWrap} data-qa="explorer-execute-wrap">
                        <Button
                            view="action"
                            // Orange only while it can be pressed: it would override
                            // the grey of a disabled button.
                            className={dirty && !blocked ? styles.dirty : undefined}
                            onClick={loading ? onCancel : execute}
                            disabled={!loading && Boolean(blocked)}
                            qa="explorer-execute"
                        >
                            <Button.Icon>
                                {loading ? (
                                    <Spin size="xs" className={styles.spinIcon} />
                                ) : (
                                    <PlayFill width={12} height={12} />
                                )}
                            </Button.Icon>
                            {loading ? 'Cancel' : 'Execute'}
                        </Button>
                    </span>
                </Tooltip>

                {/*
                 * Rendered as a Button so it matches the two controls beside
                 * it: same border, and the same `selected` highlight while its
                 * popup is open. A default Select trigger is an input box, and
                 * it has no open state to show at all.
                 *
                 * `triggerProps` carries the click, keyboard and aria wiring
                 * Select needs; Button forwards unknown props to its <button>,
                 * so spreading them keeps the control accessible.
                 */}
                <Select
                    value={[String(state.limit)]}
                    onUpdate={(v) => onChange({ limit: Number(v[0]) })}
                    options={limitOptions}
                    renderControl={({ open, ref, triggerProps }) => (
                        <Button
                            ref={ref as Ref<HTMLButtonElement>}
                            view="outlined"
                            selected={open}
                            qa="explorer-limit"
                            {...triggerProps}
                        >
                            Rows: {state.limit}
                        </Button>
                    )}
                />

                <DatetimePicker
                    from={state.from}
                    to={state.to}
                    timeZone={state.timeZone}
                    onRangeSelect={(range) => onChange(range)}
                />

                {/*
                 * Next to the time range, because it answers the same kind of
                 * question: which slice of the source a run reads. It is also
                 * the one control a Kubernetes query cannot do without, so it
                 * stays out of the block Hide folds away.
                 */}
                <ContextColumns
                    source={source}
                    value={state.contextColumns}
                    onChange={onContextColumnChange}
                    data={contextColumnsData}
                    scopeOpen={scopeOpen}
                    onScopeOpenChange={onScopeOpenChange}
                    onScopeApply={() => {
                        onScopeOpenChange(false)
                        execute()
                    }}
                />

                {/* Takes the slack, so Settings sits at the far end of the
                    row whatever precedes it. */}
                <div className={styles.spacer} />

                <ExplorerSettings
                    source={source}
                    showRawQuery={showRawQuery}
                    onRawQueryChange={toggleRawQuery}
                    showGraph={state.showGraph}
                    graphGroupBy={state.graphGroupBy}
                    onChange={onChange}
                />

                {/*
                 * These four act on the page rather than on the query: they
                 * share it, export it, switch which one is loaded, or fold the
                 * editors away. So they belong with the breadcrumbs, in the
                 * bar the page already has, and this row is left to the
                 * controls that shape what runs.
                 *
                 * Portalled rather than lifted -- they read the query state,
                 * the current view and the filters toggle, all of which live
                 * here.
                 */}
                <PageActions>
                    <Button view="outlined" qa="explorer-share" onClick={onShare} disabled={loading}>
                        <Button.Icon>
                            <Link />
                        </Button.Icon>
                        Share URL
                    </Button>

                    <Button view="outlined" qa="explorer-download" onClick={onDownload} disabled={downloadDisabled}>
                        <Button.Icon>
                            <ArrowShapeDownToLine />
                        </Button.Icon>
                        Download
                    </Button>

                    <SavedViews
                        source={source}
                        currentView={currentView}
                        viewData={toViewData(state)}
                        onChange={onViewChange}
                    />

                    <Button view="outlined" onClick={() => setHideFilters(!hideFilters)} qa="explorer-toggle-filters">
                        <Button.Icon>{hideFilters ? <Eye /> : <EyeSlash />}</Button.Icon>
                        {hideFilters ? 'Show' : 'Hide'}
                    </Button>
                </PageActions>
            </Flex>

            {rangeError && (
                <Text color="danger" qa="explorer-range-error">
                    {rangeError}
                </Text>
            )}

            {/* Kept mounted while hidden: the editors own uncommitted text, and
                unmounting would discard whatever was half-typed. */}
            <Flex
                direction="column"
                gap="spacing-2"
                className={hideFilters ? `${styles.filters} ${styles.hidden}` : styles.filters}
                qa="explorer-filters"
            >
                <ColumnsEditor
                    source={source}
                    value={state.columns}
                    onChange={(v) => onChange({ columns: v })}
                    onSubmit={execute}
                    from={state.from}
                    to={state.to}
                    contextColumns={state.contextColumns}
                />

                <QueryEditor
                    source={source}
                    value={state.query}
                    onChange={(v) => onChange({ query: v })}
                    onSubmit={execute}
                    from={state.from}
                    to={state.to}
                    contextColumns={state.contextColumns}
                />

                {belowQuery}

                {/* Additional to the FlyQL editors, not a replacement — a raw
                    clause narrows the same query further. Re-checked against
                    the permission here so a stale toggle cannot show it. */}
                {showRawQuery && canRawQuery(source) && (
                    <Flex direction="column" gap="spacing-1" qa="raw-query-section">
                        {/* No heading here: the editor carries its own, inside
                            the strip Monaco reserves at its top. */}
                        <Suspense fallback={<Skeleton className={styles.rawQueryLoading} />}>
                            <RawQueryEditor
                                source={source}
                                value={state.rawQuery}
                                onChange={(v) => onChange({ rawQuery: v })}
                                onSubmit={execute}
                            />
                        </Suspense>
                    </Flex>
                )}
            </Flex>
        </Flex>
    )
}
