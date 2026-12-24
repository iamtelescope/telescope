import { useCallback, useMemo, useRef, useState, type Ref } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Button, Drawer, Flex, Label, Select, Spin, Text } from '@gravity-ui/uikit'
import { Gear, PlayFill } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn, type SortEntry } from '@/components/table/DataTable'

import {
    filterColumns,
    getAuditFilterSchema,
    type AuditEvent,
    type AuditFilterField,
    type AuditLoader,
} from '@/api/audit'
import { Timestamp } from '@/components/common/Timestamp'
import { readStorage, removeStorage, writeStorage } from '@/app/storage'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { DataTableCard } from '@/components/common/DataTableCard'
import drawer from '@/components/common/drawer.module.css'
import type { SkeletonColumn } from '@/components/common/TableSkeleton'
import { FlyqlFilterField } from '@/components/form/FlyqlFilterField'
import { DatetimePicker } from '@/explorer/DatetimePicker'
import controls from '@/explorer/ExplorerControls.module.css'
import { localTimeZone, resolveBound, type RelativeRange } from '@/sdk/datetimeRanges'
import { AuditEventDetails } from './AuditEventDetails'
import { PartyName } from './PartyName'
import { partyOf, type AuditParty } from './objectHref'
import { ViaLabel } from './ViaLabel'
import styles from './AuditLog.module.css'

/** Days rather than the explorer's minutes: the log is read over weeks. */
export const AUDIT_PRESETS: RelativeRange[] = [
    { label: 'Last 1 hour', from: 'now-1h', to: 'now' },
    { label: 'Last 24 hours', from: 'now-24h', to: 'now' },
    { label: 'Last 7 days', from: 'now-7d', to: 'now' },
    { label: 'Last 30 days', from: 'now-30d', to: 'now' },
    { label: 'Last 90 days', from: 'now-90d', to: 'now' },
    { label: 'Last 365 days', from: 'now-365d', to: 'now' },
]

export const DEFAULT_FROM = 'now-7d'
export const DEFAULT_TO = 'now'

export const PAGE_SIZES = [25, 50, 100, 200]
const DEFAULT_PAGE_SIZE = 50
const PAGE_SIZE_KEY = 'telescope-audit-page-size'
const COLUMNS_KEY = 'telescope-audit-columns'

const dash = <Text color="hint">–</Text>
const text = (value: string | number | null | undefined) =>
    value === null || value === undefined || value === '' ? dash : String(value)
const party = (event: AuditEvent, which: AuditParty, onNavigate?: () => void) =>
    partyOf(event, which).name ? <PartyName event={event} party={which} onNavigate={onNavigate} /> : dash
const kind = (value: string | null) => (value ? value.replace('_', ' ') : dash)

type AuditColumn = DataTableColumn<AuditEvent> & { name: string; shown: boolean }

/** Every field a separate column, in the order of the record; the rest hidden until asked for. */
const ALL_COLUMNS: AuditColumn[] = [
    { id: 'time', name: 'Time', width: 180, shown: true, template: (e) => <Timestamp value={e.time} /> },
    { id: 'action', name: 'Action', shown: true, template: (e) => <Text variant="code-inline-2">{e.action}</Text> },
    {
        id: 'outcome',
        name: 'Outcome',
        shown: true,
        template: (e) =>
            e.outcome === 'denied' ? (
                <Label theme="danger" size="xs">
                    denied
                </Label>
            ) : (
                <Label theme="success" size="xs">
                    ok
                </Label>
            ),
    },
    { id: 'reason', name: 'Reason', shown: true, template: (e) => text(e.reason) },
    { id: 'category', name: 'Category', shown: false, template: (e) => e.category },
    { id: 'actor_kind', name: 'Actor type', shown: true, template: (e) => kind(e.actor_kind) },
    { id: 'actor_name', name: 'Actor', shown: true },
    { id: 'actor_id', name: 'Actor id', shown: false, template: (e) => text(e.actor_id) },
    { id: 'token_slug', name: 'Token', shown: false, template: (e) => text(e.token_slug) },
    { id: 'token_prefix', name: 'Token prefix', shown: false, template: (e) => text(e.token_prefix) },
    { id: 'target_kind', name: 'Target type', shown: true, template: (e) => kind(e.target_kind) },
    { id: 'target_slug', name: 'Target', shown: true },
    { id: 'target_id', name: 'Target id', shown: false, template: (e) => text(e.target_id) },
    { id: 'subject_kind', name: 'Subject type', shown: true, template: (e) => kind(e.subject_kind) },
    { id: 'subject_name', name: 'Subject', shown: true },
    { id: 'subject_id', name: 'Subject id', shown: false, template: (e) => text(e.subject_id) },
    { id: 'via', name: 'Via', shown: true, template: (e) => <ViaLabel event={e} /> },
    { id: 'ip', name: 'Address', shown: false, template: (e) => text(e.ip) },
    { id: 'user_agent', name: 'User-Agent', shown: false, template: (e) => text(e.user_agent) },
    { id: 'request_id', name: 'Request id', shown: false, template: (e) => text(e.request_id) },
]

/** The columns whose name may lead to a page of its own. */
const PARTY_COLUMNS: Record<string, AuditParty> = {
    actor_name: 'actor',
    target_slug: 'target',
    subject_name: 'subject',
}

/** What the endpoint calls a column: its fields are named as in the filter. */
const sortField = (id: string) => (id === 'time' ? 'create_time' : id)

/** Shown only with view_audit_log and in one's own history, so not to be ordered by without them. */
const CLIENT_COLUMNS = ['ip', 'user_agent']

const canSort = (id: string, showsClient: boolean) => showsClient || !CLIENT_COLUMNS.includes(id)

const COLUMN_OPTIONS = ALL_COLUMNS.map((c) => ({ value: c.id, content: c.name, disabled: c.id === 'time' }))

const DEFAULT_COLUMNS = ALL_COLUMNS.filter((c) => c.shown).map((c) => c.id)

/** Which columns are on; the reader's choice, remembered across pages. */
function readShown(): Set<string> {
    const saved = readStorage(COLUMNS_KEY)
    if (saved) {
        try {
            const ids = JSON.parse(saved) as unknown
            if (Array.isArray(ids)) {
                return new Set(ids.filter((id): id is string => ALL_COLUMNS.some((c) => c.id === id)))
            }
        } catch {
            // fall through to the defaults
        }
    }
    return new Set(DEFAULT_COLUMNS)
}

function readPageSize(): number {
    const saved = Number(readStorage(PAGE_SIZE_KEY))
    return PAGE_SIZES.includes(saved) ? saved : DEFAULT_PAGE_SIZE
}

const NEWEST_FIRST: SortEntry = { column: 'time', order: 'desc' }

/** The skeleton's columns: the ones on now, so nothing moves when the rows land. */
export function auditSkeletonColumns(): SkeletonColumn[] {
    const shown = readShown()
    return ALL_COLUMNS.filter((c) => shown.has(c.id)).map(({ id, name, width }) => ({ id, name, width }))
}

export function auditPageSize(): number {
    return readPageSize()
}

function boundParam(value: string | null, fallback: string): number | string {
    if (!value) {
        return fallback
    }
    return /^\d+$/.test(value) ? Number(value) : value
}

interface AuditLogProps {
    /** The whole log, an object's history or one's own. */
    loader: AuditLoader
    qa: string
    /**
     * Prefix of this view's keys in the URL, so a history tab does not take
     * `filter` from a list on the same page.
     */
    urlKey?: string
    /**
     * False where the log does not own the page - the settings panel, which
     * opens over another one - so the filter and window stay in the component.
     */
    inUrl?: boolean
    /** False when the server hides the client's address and User-Agent from this reader. */
    showsClient?: boolean
    /** A link in a record was followed: what stands over the page should close. */
    onNavigate?: () => void
}

/**
 * Records of the audit log, laid out like the explorer: Execute, rows per page
 * and the time window on top, a FlyQL filter below, every field a column that
 * can be shown or hidden. Newest first, paged Newer / Older on the server's
 * cursor; a record opens in a drawer with what changed, field by field.
 */
interface Controls {
    filter: string
    from: number | string
    to: number | string
    timeZone: string
    pageSize: number
}

export function AuditLog({ loader, qa, urlKey = '', inUrl = true, showsClient = true, onNavigate }: AuditLogProps) {
    const [searchParams, setSearchParams] = useSearchParams()
    const keys = {
        filter: `${urlKey}filter`,
        from: `${urlKey}from`,
        to: `${urlKey}to`,
        tz: `${urlKey}tz`,
        sort: `${urlKey}sort`,
        order: `${urlKey}order`,
    }

    // As in the explorer: the controls are edited locally, seeded once from
    // the URL, and only Execute applies them - to the results and to the URL.
    const [controlsState, setControls] = useState<Controls>(() => {
        const read = (key: string) => (inUrl ? searchParams.get(key) : null)
        return {
            filter: read(keys.filter) ?? '',
            from: boundParam(read(keys.from), DEFAULT_FROM),
            to: boundParam(read(keys.to), DEFAULT_TO),
            timeZone: read(keys.tz) ?? localTimeZone,
            pageSize: readPageSize(),
        }
    })
    const [applied, setApplied] = useState<Controls>(controlsState)
    const [run, setRun] = useState(0)
    // Unlike the controls, an order applies at once, like a page.
    const [sort, setSort] = useState<SortEntry>(() => {
        const column = inUrl ? searchParams.get(keys.sort) : null
        const sortable = ALL_COLUMNS.some((c) => c.id === column && canSort(c.id, showsClient))
        return column && sortable
            ? { column, order: searchParams.get(keys.order) === 'desc' ? 'desc' : 'asc' }
            : NEWEST_FIRST
    })
    const [shown, setShown] = useState(readShown)
    const [items, setItems] = useState<AuditEvent[]>([])
    const [total, setTotal] = useState(0)
    const [loading, setLoading] = useState(true)
    const [refreshing, setRefreshing] = useState(false)
    const [pageIndex, setPageIndex] = useState(0)
    const [error, setError] = useState('')
    const [selected, setSelected] = useState<AuditEvent | null>(null)

    const [schema, setSchema] = useState<AuditFilterField[] | null>(null)
    useAbortableEffect((signal) => {
        void getAuditFilterSchema(signal).then((r) => {
            if (r.result && r.data) {
                setSchema(r.data.fields)
            }
        })
    }, [])
    const filterSchema = useMemo(() => filterColumns(schema), [schema])

    const patch = useCallback((change: Partial<Controls>) => setControls((current) => ({ ...current, ...change })), [])

    // The window is resolved once per run and kept for its pages, so a page
    // reached later reads the same records: offsets cannot shift under it.
    const windowRef = useRef<{ run: number; applied: Controls; start: Date; end: Date } | null>(null)

    useAbortableEffect(
        (signal) => {
            let window = windowRef.current
            if (window === null || window.run !== run || window.applied !== applied) {
                const now = Date.now()
                const start = resolveBound(applied.from, now)
                const end = resolveBound(applied.to, now)
                if (start === null || end === null) {
                    setLoading(false)
                    setError('The time window cannot be read.')
                    return
                }
                window = { run, applied, start: new Date(start), end: new Date(end) }
                windowRef.current = window
            }
            setRefreshing(true)
            setError('')
            void loader(
                {
                    filter: applied.filter,
                    start: window.start,
                    end: window.end,
                    pageSize: applied.pageSize,
                    offset: pageIndex * applied.pageSize,
                    sort: sortField(sort.column),
                    order: sort.order,
                },
                signal,
            ).then((response) => {
                if (response.aborted) {
                    return
                }
                setLoading(false)
                setRefreshing(false)
                if (!response.result || !response.data) {
                    setItems([])
                    setTotal(0)
                    setError(response.errors.join('; ') || 'The audit log could not be read.')
                    return
                }
                setItems(response.data.items)
                setTotal(response.data.total)
            })
        },
        [loader, applied, run, pageIndex, sort],
    )

    const execute = () => {
        const next = { ...controlsState, filter: controlsState.filter.trim() }
        setControls(next)
        setApplied(next)
        setRun((n) => n + 1)
        setPageIndex(0)
        setSelected(null)
        writeStorage(PAGE_SIZE_KEY, String(next.pageSize))
        if (!inUrl) {
            return
        }
        setSearchParams((current) => {
            const out = new URLSearchParams(current)
            const set = (key: string, value: string, fallback: string) =>
                value === fallback ? out.delete(key) : out.set(key, value)
            set(keys.filter, next.filter, '')
            set(keys.from, String(next.from), DEFAULT_FROM)
            set(keys.to, String(next.to), DEFAULT_TO)
            set(keys.tz, next.timeZone, localTimeZone)
            return out
        })
    }

    const changeSort = (to: SortEntry) => {
        setSort(to)
        setPageIndex(0)
        setSelected(null)
        if (!inUrl) {
            return
        }
        setSearchParams((current) => {
            const out = new URLSearchParams(current)
            const plain = to.column === NEWEST_FIRST.column && to.order === NEWEST_FIRST.order
            if (plain) {
                out.delete(keys.sort)
                out.delete(keys.order)
            } else {
                out.set(keys.sort, to.column)
                out.set(keys.order, to.order)
            }
            return out
        })
    }

    // The page under the link can be this very one, for another object.
    const follow = useCallback(() => {
        setSelected(null)
        onNavigate?.()
    }, [onNavigate])

    const sortState = useMemo(() => [sort], [sort])
    const columns = useMemo(
        () =>
            ALL_COLUMNS.filter((c) => shown.has(c.id)).map((c): AuditColumn => {
                const which = PARTY_COLUMNS[c.id]
                return {
                    ...c,
                    template: which ? (e) => party(e, which, follow) : c.template,
                    meta: { sort: canSort(c.id, showsClient) },
                }
            }),
        [shown, showsClient, follow],
    )
    const shownIds = useMemo(() => ALL_COLUMNS.filter((c) => shown.has(c.id)).map((c) => c.id), [shown])
    const defaultColumns = shownIds.join() === DEFAULT_COLUMNS.join()
    // The key goes away instead of being written with today's set, so a later
    // change of the defaults reaches this reader.
    const resetColumns = () => {
        removeStorage(COLUMNS_KEY)
        setShown(new Set(DEFAULT_COLUMNS))
    }
    const dirty = JSON.stringify({ ...controlsState, filter: controlsState.filter.trim() }) !== JSON.stringify(applied)

    return (
        <Flex direction="column" gap="spacing-2" qa={qa}>
            <Flex gap="spacing-2" alignItems="center" wrap>
                <Button
                    view="action"
                    className={dirty ? controls.dirty : undefined}
                    onClick={execute}
                    qa={`${qa}-execute`}
                >
                    <Button.Icon>
                        {refreshing ? (
                            <Spin size="xs" className={controls.spinIcon} />
                        ) : (
                            <PlayFill width={12} height={12} />
                        )}
                    </Button.Icon>
                    Execute
                </Button>
                <DatetimePicker
                    from={controlsState.from}
                    to={controlsState.to}
                    timeZone={controlsState.timeZone}
                    presets={AUDIT_PRESETS}
                    onRangeSelect={(range) => patch({ from: range.from, to: range.to, timeZone: range.timeZone })}
                />
                <div className={controls.spacer} />
                {/* A multiple Select with a button for its control: a change
                    applies at once. Time cannot be hidden. */}
                <Select
                    multiple
                    value={shownIds}
                    options={COLUMN_OPTIONS}
                    popupPlacement="bottom-end"
                    onUpdate={(ids) => {
                        const next = ids.includes('time') ? ids : ['time', ...ids]
                        setShown(new Set(next))
                        writeStorage(COLUMNS_KEY, JSON.stringify(next))
                    }}
                    renderPopup={({ renderList }) => (
                        <>
                            {renderList()}
                            <div className={styles.resetColumns}>
                                <Button
                                    view="flat"
                                    width="max"
                                    disabled={defaultColumns}
                                    onClick={resetColumns}
                                    qa={`${qa}-columns-reset`}
                                >
                                    Reset to default
                                </Button>
                            </div>
                        </>
                    )}
                    renderControl={({ open, ref, triggerProps }) => (
                        <Button
                            ref={ref as Ref<HTMLButtonElement>}
                            view="outlined"
                            selected={open}
                            qa={`${qa}-columns`}
                            {...triggerProps}
                        >
                            <Button.Icon>
                                <Gear />
                            </Button.Icon>
                            Columns
                        </Button>
                    )}
                />
            </Flex>
            <div data-qa={`${qa}-filter`}>
                <FlyqlFilterField
                    value={controlsState.filter}
                    onChange={(filter) => patch({ filter })}
                    onSubmit={execute}
                    columns={filterSchema}
                    placeholder='action = "source.update" and actor_name = "alice"'
                />
            </div>
            {error && (
                <Text color="danger" qa={`${qa}-error`}>
                    {error}
                </Text>
            )}
            <DataTableCard
                qa={`${qa}-table`}
                loading={loading}
                refreshing={refreshing && !loading}
                columns={columns}
                isEmpty={items.length === 0}
                failed={Boolean(error)}
                filtered={Boolean(applied.filter)}
                emptyText="No records"
                emptyDescription="Nothing was recorded in this window."
                pagination={{
                    page: pageIndex + 1,
                    pageSize: applied.pageSize,
                    pageSizeOptions: PAGE_SIZES,
                    total,
                    onPageChange: (page) => {
                        setPageIndex(page - 1)
                        setSelected(null)
                    },
                    onPageSizeChange: (size) => {
                        writeStorage(PAGE_SIZE_KEY, String(size))
                        setControls((current) => ({ ...current, pageSize: size }))
                        setApplied((current) => ({ ...current, pageSize: size }))
                        setPageIndex(0)
                        setSelected(null)
                    },
                }}
            >
                <DataTable
                    data={items}
                    columns={columns}
                    getRowId={(e) => String(e.id)}
                    rowClassName={(e) => (e.id === selected?.id ? `${styles.row} ${styles.selected}` : styles.row)}
                    onRowClick={(e) => setSelected(e)}
                    sortState={sortState}
                    onSortStateChange={(next) => changeSort(next[0])}
                    disableDataSorting
                    alwaysSorted
                />
            </DataTableCard>
            <Drawer
                open={selected !== null}
                onOpenChange={(open) => !open && setSelected(null)}
                placement="right"
                hideVeil
                className={drawer.root}
                contentClassName={`${drawer.sheet} ${drawer.wide}`}
            >
                {selected && (
                    <AuditEventDetails event={selected} onClose={() => setSelected(null)} onNavigate={follow} />
                )}
            </Drawer>
        </Flex>
    )
}
