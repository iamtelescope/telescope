import { Fragment, useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import {
    Button,
    Checkbox,
    DefinitionList,
    Drawer,
    Flex,
    Icon,
    Label,
    Loader,
    Pagination,
    Popup,
    Select,
    Text,
    TextInput,
} from '@gravity-ui/uikit'
import { FileText, Tag } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import { ColumnSchema, FlyqlEditor } from 'flyql-react'

import { fetchScopeTree, type KubernetesPodParams, type ScopeRow, type ScopeTree, type StreamRow } from '@/api/explorer'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import {
    ANY,
    formatScopePath,
    formatScopePaths,
    isPathPartial,
    isPathSelected,
    parseScopePaths,
    toggleScopePath,
    type ScopePath,
} from './scopePaths'
import { formatMatch } from './streamsMatch'
import { StreamsMatchLabel } from './StreamsMatchLabel'
import { useScopeStreams } from './useScopeStreams'
import { useThemeControl } from '@/app/theme'
import { KindIcon } from '@/pages/connections/KindIcon'
import { transformerRegistry } from './flyqlRegistries'
import drawer from '@/components/common/drawer.module.css'
import styles from './ScopePanel.module.css'
import editorStyles from '@/components/form/FlyqlFilterField.module.css'

/**
 * The container filter's fields, which are the log row schema's own names -- an
 * expression here reads like a query in the editor below the panel, and both
 * resolve against the same columns.
 *
 * `context` and `namespace` are deliberately absent: the columns above select
 * them, and offering two ways to say the same thing only raises the question of
 * what happens when they disagree. The server still accepts them, so typing one
 * ANDs with the selection rather than failing.
 */
const CONTAINERS_SCHEMA = ColumnSchema.fromPlainObject({
    container: { type: 'string' },
    pod: { type: 'string' },
    status: { type: 'string' },
    node: { type: 'string' },
    workload: { type: 'string' },
    labels: { type: 'object' },
    annotations: { type: 'object' },
})

interface ScopePanelProps {
    open: boolean
    onClose: () => void
    slug: string
    /** The source's kind, for the header's logo. */
    kind: string
    /** The source's ceiling on streams per query. */
    limit: number
    /** Encoded `context:namespace:workload:container` paths, as applied. */
    value: string
    onChange: (next: string) => void
    /** FlyQL over the stream's own fields, ANDed with the paths, as applied. */
    filter: string
    onFilterChange: (next: string) => void
}

/** What the columns to the right of each level are showing. */
interface Focus {
    context?: string
    namespace?: string
    workload?: string
}

type Level = 'context' | 'namespace' | 'workload' | 'container'

/**
 * Browse what a source contains, as four linked columns.
 *
 * Clicking a row FOCUSES it -- the columns to its right narrow to what is
 * inside it. Ticking its checkbox SELECTS it. Keeping those apart is what lets
 * you look inside one namespace while a different one stays selected; a tree
 * where clicking did both could not. Containers are the exception: nothing sits
 * to their right, so there a click on the row selects.
 *
 * Clicking a focused row again clears the focus. Without that there is no way
 * back to "all of them" once a row has been clicked -- and in a column holding
 * a single value there is not even another row to click instead.
 *
 * The selection is a set of whole paths rather than four independent lists, so
 * "namespace default of context a" cannot quietly also admit namespace default
 * of context b.
 */
export function ScopePanel({
    open,
    onClose,
    slug,
    kind,
    limit,
    value,
    onChange,
    filter,
    onFilterChange,
}: ScopePanelProps) {
    const { theme } = useThemeControl()

    /*
     * Everything edited in here is a DRAFT until Apply.
     *
     * Writing through live would re-run the explorer's own request on every
     * tick, and a selection is built by ticking several boxes -- so most of
     * those intermediate states are ones nobody asked to see. The table below
     * previews the draft, which is what makes deferring safe: you can still see
     * what a change does before committing to it.
     */
    const [draft, setDraft] = useState(value)
    const [draftFilter, setDraftFilter] = useState(filter)
    const [tree, setTree] = useState<ScopeTree | null>(null)
    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')
    const [focus, setFocus] = useState<Focus>({})
    const [contextFilter, setContextFilter] = useState('')
    const [namespaceFilter, setNamespaceFilter] = useState('')
    const [workloadFilter, setWorkloadFilter] = useState('')
    const [containerFilter, setContainerFilter] = useState('')
    const [workloadKinds, setWorkloadKinds] = useState<string[]>([])
    const [mapPopup, setMapPopup] = useState<MapPopup | null>(null)
    /*
     * The filter editor measures its height once, as it mounts, and the Drawer
     * mounts its content under `display: none`: measured there it is zero, and
     * the field stays flat until someone types. So it waits for the slide-in.
     */
    const [shown, setShown] = useState(false)
    const onShown = useCallback(() => setShown(true), [])
    const onHidden = useCallback(() => setShown(false), [])

    // Seeded on each open, deliberately not on every change to the applied
    // values: a draft must not be overwritten while it is being edited.
    useEffect(() => {
        if (open) {
            setDraft(value)
            setDraftFilter(filter)
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [open])

    const draftParams = useMemo<KubernetesPodParams>(
        () => ({ scope: draft.split(',').filter(Boolean), containers_flyql_filter: draftFilter }),
        [draft, draftFilter],
    )

    useAbortableEffect(
        (signal) => {
            if (!open) {
                return
            }
            setLoading(true)
            void fetchScopeTree(slug, draftParams, signal).then((response) => {
                if (response.aborted) {
                    return
                }
                setLoading(false)
                if (response.result && response.data) {
                    setTree(response.data)
                    setError('')
                    return
                }
                setError(response.errors[0] ?? 'Could not read the scope')
            })
        },
        // The selection is deliberately absent: it does not change what the
        // source holds, and refetching on it would make choosing one namespace
        // erase the others from view.
        [open, slug],
    )

    /*
     * Dismiss on a click elsewhere.
     *
     * `hideVeil` forcibly disables the Drawer's own outside-click handling --
     * `disableOutsideClick = hideVeil || props.disableOutsideClick` -- so no
     * prop turns it back on, and without a veil nothing catches the click.
     *
     * mousedown, not click: the click that OPENED the panel has finished
     * dispatching by the time this attaches, so the panel cannot close itself
     * on the interaction that opened it.
     */
    useEffect(() => {
        if (!open) {
            return
        }
        const onMouseDown = (event: globalThis.MouseEvent) => {
            const target = event.target as Element | null
            if (
                !target?.closest ||
                target.closest('.g-drawer') ||
                // The Scope button toggles, so it must handle its own click:
                // closing here would let the click that follows reopen us.
                target.closest('[data-qa="open-scope"]') ||
                // A Select's menu is portalled to the body, so a click on an
                // option is, structurally, a click outside the drawer. The
                // FlyQL suggestion panel is portalled the same way.
                target.closest('.g-popup') ||
                target.closest('.flyql-panel')
            ) {
                return
            }
            onClose()
        }
        document.addEventListener('mousedown', onMouseDown)
        return () => document.removeEventListener('mousedown', onMouseDown)
    }, [open, onClose])

    const rows = useMemo(() => tree?.rows ?? [], [tree])
    const paths = useMemo(() => parseScopePaths(draft), [draft])

    /*
     * Back to the state the panel opens in on a source nobody has touched --
     * the selection, the expression, and every view control that hides rows.
     *
     * The view controls are included on purpose: a column filtered down to one
     * name looks exactly like a source that only holds one, so leaving them set
     * would make a reset selection still read as narrow.
     */
    const changed = draft !== value || draftFilter !== filter

    const apply = useCallback(() => {
        onChange(draft)
        onFilterChange(draftFilter)
        onClose()
    }, [draft, draftFilter, onChange, onFilterChange, onClose])

    const dirty =
        paths.length > 0 ||
        draftFilter !== '' ||
        contextFilter !== '' ||
        namespaceFilter !== '' ||
        workloadFilter !== '' ||
        containerFilter !== '' ||
        workloadKinds.length > 0 ||
        focus.context !== undefined

    const reset = useCallback(() => {
        setDraft('')
        setDraftFilter('')
        setContextFilter('')
        setNamespaceFilter('')
        setWorkloadFilter('')
        setContainerFilter('')
        setWorkloadKinds([])
        setFocus({})
    }, [])

    const toggle = useCallback((path: ScopePath) => setDraft(formatScopePaths(toggleScopePath(paths, path))), [paths])

    // Each column lists what exists under the focus to its left.
    const contexts = useMemo(() => countBy(rows, (row) => row.context, contextFilter), [rows, contextFilter])

    const namespaces = useMemo(
        () =>
            countBy(
                rows.filter((row) => !focus.context || row.context === focus.context),
                (row) => row.namespace,
                namespaceFilter,
            ),
        [rows, focus.context, namespaceFilter],
    )

    const workloadsInScope = useMemo(
        () =>
            groupByKind(
                rows.filter(
                    (row) =>
                        (!focus.context || row.context === focus.context) &&
                        (!focus.namespace || row.namespace === focus.namespace),
                ),
            ),
        [rows, focus.context, focus.namespace],
    )

    /*
     * Every kind the SOURCE holds, not only those in the focused branch: a set
     * of options that changes as you move between namespaces is one you cannot
     * hold a setting in -- tick Job, step into a namespace that has none, and
     * the option itself disappears from under the tick.
     *
     * Alphabetical, by what is written on the option: a dropdown is something
     * you scan for a name you already have in mind, unlike the list below it,
     * where the ranking earns its keep by burying the Jobs.
     */
    const kindOptions = useMemo(() => {
        const kinds = new Set<string>()
        for (const row of rows) {
            kinds.add(row.workload_kind ?? '')
        }
        return [...kinds]
            .map((kind) => ({ value: kind, content: kind || 'No workload' }))
            .sort((a, b) => a.content.localeCompare(b.content))
    }, [rows])

    const workloads = useMemo(
        () =>
            workloadsInScope.filter(
                (item) =>
                    (workloadKinds.length === 0 || workloadKinds.includes(item.group ?? '')) &&
                    matchesFilter(item.name, workloadFilter),
            ),
        [workloadsInScope, workloadKinds, workloadFilter],
    )

    const containers = useMemo(() => {
        const counts = new Map<string, number>()
        for (const row of rows) {
            if (focus.context && row.context !== focus.context) continue
            if (focus.namespace && row.namespace !== focus.namespace) continue
            if (focus.workload !== undefined && (row.workload_name ?? '') !== focus.workload) continue
            for (const name of row.container_names ?? []) {
                if (!matchesFilter(name, containerFilter)) {
                    continue
                }
                counts.set(name, (counts.get(name) ?? 0) + perContainer(row))
            }
        }
        return [...counts.entries()]
            .map(([name, count]) => ({ name, count: Math.round(count) }))
            .sort((a, b) => a.name.localeCompare(b.name))
    }, [rows, focus, containerFilter])

    /*
     * What the selection resolves to, one page at a time and resolved by the
     * SERVER -- the counts describe the whole match, so the panel can report
     * the real fan-out while holding a hundred rows.
     */
    const streams = useScopeStreams(slug, draftParams, open)

    // Null until a page has arrived: zero counts before that read exactly like
    // "nothing matches", which is a different thing.
    const match = streams.loaded ? { pods: streams.pods, streams: streams.total } : null

    /*
     * Labels and annotations are unbounded in both count and length, so the
     * cell is a count that opens the pairs on demand rather than a column wide
     * enough to hold them.
     */
    const mapCell = useCallback((entries: Record<string, string>, icon: typeof Tag) => {
        const pairs = Object.entries(entries ?? {})
        if (pairs.length === 0) {
            return <Text color="secondary">—</Text>
        }
        return (
            <Button
                view="flat"
                size="s"
                onClick={(event) => setMapPopup({ anchor: event.currentTarget, entries: pairs })}
            >
                <Button.Icon>
                    <Icon data={icon} size={14} />
                </Button.Icon>
                {pairs.length}
            </Button>
        )
    }, [])

    const resultColumns = useMemo<DataTableColumn<StreamRow>[]>(
        () => [
            { id: 'context', name: 'Context' },
            { id: 'namespace', name: 'Namespace' },
            { id: 'workload', name: 'Workload', template: ({ workload }) => workload || '—' },
            { id: 'pod', name: 'Pod' },
            { id: 'container', name: 'Container' },
            { id: 'labels', name: 'Labels', template: ({ labels }) => mapCell(labels, Tag) },
            { id: 'annotations', name: 'Annotations', template: ({ annotations }) => mapCell(annotations, FileText) },
        ],
        [mapCell],
    )

    /*
     * A path is built from the focus ABOVE the level being ticked, so a
     * namespace always means "this namespace, of this context" -- never the
     * same name wherever it happens to appear. Levels below are `*`.
     */
    const pathFor = useCallback(
        (level: Level, item: string): ScopePath => ({
            context: level === 'context' ? item : (focus.context ?? ANY),
            namespace: level === 'namespace' ? item : level === 'context' ? ANY : (focus.namespace ?? ANY),
            workload: level === 'workload' ? item : level === 'container' ? (focus.workload ?? ANY) : ANY,
            container: level === 'container' ? item : ANY,
        }),
        [focus],
    )

    const column = useCallback(
        (level: Level, title: string, items: CountedItem[]) => ({
            title,
            items,
            isChecked: (item: string) => isPathSelected(paths, pathFor(level, item)),
            isPartial: (item: string) => isPathPartial(paths, pathFor(level, item)),
            onToggle: (item: string) => toggle(pathFor(level, item)),
        }),
        [paths, pathFor, toggle],
    )

    /*
     * The columns are held as elements rather than rendered inline, so a render
     * that changes none of their inputs -- a keystroke in the filter below them
     * -- reuses the same element and React skips the subtree entirely.
     *
     * They are the expensive part of this panel by a wide margin: a fleet-sized
     * source puts thousands of workloads in one unvirtualised list, and
     * rebuilding all four lists per keystroke is what makes typing crawl.
     */
    const contextsColumn = useMemo(
        () => (
            <ScopeColumn
                {...column('context', 'Contexts', contexts)}
                filter={contextFilter}
                onFilter={setContextFilter}
                focused={focus.context}
                onFocus={(item) => setFocus((c) => (c.context === item ? {} : { context: item }))}
            />
        ),
        [column, contexts, contextFilter, focus.context],
    )

    const namespacesColumn = useMemo(
        () => (
            <ScopeColumn
                {...column('namespace', 'Namespaces', namespaces)}
                filter={namespaceFilter}
                onFilter={setNamespaceFilter}
                focused={focus.namespace}
                onFocus={(item) =>
                    setFocus((c) => ({
                        context: c.context,
                        namespace: c.namespace === item ? undefined : item,
                    }))
                }
            />
        ),
        [column, namespaces, namespaceFilter, focus.namespace],
    )

    const workloadsColumn = useMemo(
        () => (
            <ScopeColumn
                {...column('workload', 'Workloads', workloads)}
                filter={workloadFilter}
                onFilter={setWorkloadFilter}
                extra={
                    <Select
                        multiple
                        hasClear
                        size="s"
                        placeholder="All kinds"
                        // Only once something is on: an empty multiselect
                        // would carry a permanent "0".
                        hasCounter={workloadKinds.length > 0}
                        value={workloadKinds}
                        onUpdate={setWorkloadKinds}
                        options={kindOptions}
                    />
                }
                focused={focus.workload}
                onFocus={(item) => setFocus((c) => ({ ...c, workload: c.workload === item ? undefined : item }))}
            />
        ),
        [column, workloads, workloadFilter, workloadKinds, kindOptions, focus.workload],
    )

    const containersColumn = useMemo(
        () => (
            <ScopeColumn
                {...column('container', 'Containers', containers)}
                filter={containerFilter}
                onFilter={setContainerFilter}
            />
        ),
        [column, containers, containerFilter],
    )

    return (
        <Drawer
            open={open}
            onOpenChange={(next) => !next && onClose()}
            placement="right"
            className={drawer.root}
            hideVeil
            disableBodyScrollLock
            contentClassName={`${drawer.sheet} ${drawer.wide}`}
            onTransitionIn={onShown}
            onTransitionOutComplete={onHidden}
        >
            <div className={styles.panel}>
                <div className={styles.header}>
                    {/* The source's own logo, because what a scope IS depends on
                        the kind: four Kubernetes levels here, something else
                        wherever this pattern is reused. */}
                    <KindIcon kind={kind} size={20} />
                    <Text variant="subheader-2">Scope</Text>
                    {error && (
                        <Text variant="body-1" color="danger">
                            {error}
                        </Text>
                    )}
                    {loading && <Loader size="s" />}
                    <div className={styles.spacer} />
                    {/* The full reading here, where there is room for it;
                        the warning beside it is the same component as in the
                        toolbar, reading the DRAFT rather than what is applied. */}
                    <Label size="s" loading={streams.loading}>
                        {formatMatch(match)}
                    </Label>
                    <StreamsMatchLabel result={match} error={streams.error} limit={limit} />
                </div>

                <div className={styles.columns}>
                    {contextsColumn}
                    {namespacesColumn}
                    {workloadsColumn}
                    {containersColumn}
                </div>

                <div className={styles.paths}>
                    {paths.length === 0 ? (
                        /* Selecting nothing IS a selection -- everything -- and
                           spelling it in the same notation as the rest makes
                           that legible, instead of leaving an empty strip that
                           reads as "not configured yet". Nothing to close: it
                           is what removing the last path returns you to. */
                        <Label size="s" theme="unknown" title="Everything the source holds">
                            {formatScopePath({
                                context: ANY,
                                namespace: ANY,
                                workload: ANY,
                                container: ANY,
                            })}
                        </Label>
                    ) : (
                        paths.map((path) => {
                            const token = formatScopePath(path)
                            return (
                                <Label
                                    key={token}
                                    type="close"
                                    size="s"
                                    title={token}
                                    onCloseClick={() =>
                                        setDraft(formatScopePaths(paths.filter((p) => formatScopePath(p) !== token)))
                                    }
                                >
                                    {token}
                                </Label>
                            )
                        })
                    )}
                </div>

                {/* Between what was selected and what it resolves to, because
                    it narrows the one into the other: the table below is the
                    paths above AND this expression. */}
                {/*
                 * Escape typed in here is the editor's own: it closes the
                 * suggestion panel. The Drawer listens for Escape on the
                 * DOCUMENT in the bubble phase (floating-ui's useDismiss, with
                 * capture off), so stopping the bubble at this wrapper -- after
                 * the textarea has already handled it -- keeps the key from
                 * also closing the sheet the field lives in.
                 */}
                <div
                    className={`${editorStyles.editor} ${styles.filter}`}
                    data-qa="containers-flyql-filter"
                    onKeyDown={(event) => {
                        if (event.key === 'Escape') {
                            event.stopPropagation()
                        }
                    }}
                >
                    {shown && (
                        <FlyqlEditor
                            multiline={false}
                            hasClear
                            value={draftFilter}
                            onChange={setDraftFilter}
                            columns={CONTAINERS_SCHEMA}
                            registry={transformerRegistry}
                            dark={theme === 'dark'}
                            placeholder='container != "istio-proxy" and labels.app = "api"'
                        />
                    )}
                </div>

                <div className={styles.result}>
                    <DataTable
                        data={streams.items}
                        columns={resultColumns}
                        getRowId={streamId}
                        scrollClassName={styles.resultScroll}
                        stickyHeader
                        emptyMessage="Nothing matches the current selection."
                    />
                </div>

                <Popup
                    open={mapPopup !== null}
                    anchorElement={mapPopup?.anchor}
                    placement="bottom-end"
                    offset={4}
                    onOpenChange={(next) => !next && setMapPopup(null)}
                >
                    {/* The same property/value reading as a connection's
                        details, so a key and its value are told apart the same
                        way everywhere in the app. */}
                    <div className={styles.mapPopup}>
                        {/* Keys like `app.kubernetes.io/managed-by` are one
                            unbroken token, and the global rule keeps terms from
                            wrapping -- so the term column needs a ceiling or it
                            takes the whole popup. */}
                        <DefinitionList responsive nameMaxWidth={220}>
                            {mapPopup?.entries.map(([key, value]) => (
                                <DefinitionList.Item key={key} name={key}>
                                    <span className={styles.mapValue}>{value}</span>
                                </DefinitionList.Item>
                            ))}
                        </DefinitionList>
                    </div>
                </Popup>

                {streams.total > streams.pageSize && (
                    <div className={styles.pager}>
                        <Pagination
                            size="s"
                            page={streams.page}
                            pageSize={streams.pageSize}
                            total={streams.total}
                            onUpdate={streams.setPage}
                        />
                    </div>
                )}

                <div className={styles.footer}>
                    <Text variant="body-1" color="secondary">
                        {paths.length === 0 ? 'Everything' : `${paths.length} selected`}
                    </Text>
                    <div className={styles.spacer} />
                    <Button view="flat" onClick={reset} disabled={!dirty}>
                        Reset
                    </Button>
                    <Button view="normal" onClick={onClose}>
                        Cancel
                    </Button>
                    <Button view="action" onClick={apply} disabled={!changed}>
                        Apply
                    </Button>
                </div>
            </div>
        </Drawer>
    )
}

interface CountedItem {
    name: string
    count: number
    /** Heading this item files under; only the workloads column uses it. */
    group?: string
}

interface ScopeColumnProps {
    title: string
    items: CountedItem[]
    filter?: string
    onFilter?: (next: string) => void
    focused?: string
    onFocus?: (item: string) => void
    /** Extra control for this column's head, on the title's own line. */
    extra?: ReactNode
    isChecked: (item: string) => boolean
    isPartial: (item: string) => boolean
    onToggle: (item: string) => void
}

function ScopeColumn({
    title,
    items,
    filter,
    onFilter,
    focused,
    onFocus,
    isChecked,
    isPartial,
    onToggle,
    extra,
}: ScopeColumnProps) {
    return (
        <div className={styles.column}>
            <div className={styles.columnHead}>
                <Flex className={styles.headRow} alignItems="center" gap="spacing-2">
                    <Text variant="subheader-1">{title}</Text>
                    <Text variant="caption-2" color="secondary">
                        {items.length}
                    </Text>
                    {extra && <div className={styles.headExtra}>{extra}</div>}
                </Flex>
                {onFilter && (
                    <TextInput size="s" value={filter ?? ''} onUpdate={onFilter} placeholder="Filter" hasClear />
                )}
            </div>

            <div className={styles.list}>
                {items.map((item, index) => (
                    <Fragment key={item.name}>
                        {item.group !== undefined && item.group !== items[index - 1]?.group && (
                            <div className={styles.groupHead}>{item.group || 'No workload'}</div>
                        )}
                        {/*
                         * Clicking focuses -- except in the last column, which
                         * has nothing to its right to narrow, so there a click
                         * on the row is the selection itself.
                         */}
                        <div
                            className={`${styles.row} ${focused === item.name ? styles.focused : ''}`}
                            onClick={() => (onFocus ? onFocus(item.name) : onToggle(item.name))}
                        >
                            {/* Ticking must not also move the focus. */}
                            <span onClick={(event) => event.stopPropagation()}>
                                <Checkbox
                                    size="m"
                                    checked={isChecked(item.name)}
                                    indeterminate={isPartial(item.name)}
                                    onUpdate={() => onToggle(item.name)}
                                />
                            </span>
                            <span className={styles.name} title={item.name || '(no workload)'}>
                                {item.name || '(no workload)'}
                            </span>
                            <span className={styles.count}>{item.count}</span>
                        </div>
                    </Fragment>
                ))}
                {items.length === 0 && (
                    <div className={styles.empty}>
                        <Text variant="body-1" color="secondary">
                            {filter ? 'Nothing matches' : 'Nothing here'}
                        </Text>
                    </div>
                )}
            </div>
        </div>
    )
}

/**
 * Containers are spread evenly across the names a combination has: every pod in
 * it runs the same template, so one name accounts for one stream per pod.
 */
function perContainer(row: ScopeRow): number {
    const names = row.container_names ?? []
    return names.length > 0 ? row.containers / names.length : 0
}

/** Substring, case-insensitive; an empty filter keeps everything. */
function matchesFilter(name: string, filter: string): boolean {
    const needle = filter.trim().toLowerCase()
    return needle === '' || name.toLowerCase().includes(needle)
}

/** Distinct values with how many streams each accounts for. */
function countBy(rows: ScopeRow[], key: (row: ScopeRow) => string, filter: string): CountedItem[] {
    const counts = new Map<string, number>()
    for (const row of rows) {
        const name = key(row)
        if (!matchesFilter(name, filter)) {
            continue
        }
        counts.set(name, (counts.get(name) ?? 0) + row.containers)
    }
    return [...counts.entries()].map(([name, count]) => ({ name, count })).sort((a, b) => a.name.localeCompare(b.name))
}

interface MapPopup {
    anchor: HTMLElement
    entries: [string, string][]
}

// A pod name is unique only within its namespace, and a namespace only within
// its context, so the whole path is the identity.
function streamId({ context, namespace, pod, container }: StreamRow): string {
    return [context, namespace, pod, container].join('\u0000')
}

/**
 * Long-lived workloads lead, custom resources follow, one-shot Jobs last.
 *
 * A cluster running CronJobs accumulates one Job per run, so ranking Jobs last
 * keeps the handful of Deployments people actually want off the bottom of a
 * list hundreds long.
 */
function kindRank(kind: string): number {
    return { Deployment: 0, StatefulSet: 1, DaemonSet: 2, Job: 4 }[kind] ?? 3
}

/** Workloads split by kind, in `kindRank` order and alphabetical within it. */
function groupByKind(rows: ScopeRow[]): CountedItem[] {
    const counts = new Map<string, CountedItem>()
    for (const row of rows) {
        const name = row.workload_name ?? ''
        const existing = counts.get(name)
        if (existing) {
            existing.count += row.containers
            continue
        }
        counts.set(name, { name, count: row.containers, group: row.workload_kind ?? '' })
    }

    return [...counts.values()].sort(
        (a, b) =>
            kindRank(a.group ?? '') - kindRank(b.group ?? '') ||
            (a.group ?? '').localeCompare(b.group ?? '') ||
            a.name.localeCompare(b.name),
    )
}
