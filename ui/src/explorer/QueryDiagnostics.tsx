import { useMemo, useState } from 'react'
import {
    Button,
    Checkbox,
    ClipboardButton,
    Disclosure,
    Flex,
    Icon,
    Label,
    Tab,
    TabList,
    TabProvider,
    Text,
    type LabelProps,
} from '@gravity-ui/uikit'
import { ChartColumn, Check, Clock, LayoutSideContentLeft, ListUl, Pulse, Speedometer, Xmark } from '@gravity-ui/icons'

import { SqlHighlight } from '@/components/common/SqlHighlight'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import type { SentQuery } from '@/api/explorer'
import type { Quota } from '@/api/guardrails'
import { isRate, quotaLevel } from '@/guardrails/limitsMath'
import { QuotaDetails } from '@/guardrails/QuotaDetails'
import { runSummary, type DiagnosedRun } from './diagnosedRun'
import type { WindowState } from './windowedGraph'
import { formatCount, formatTook, formatSpan, windowRange } from './windowText'
import styles from './QueryDiagnostics.module.css'

interface QueryRow extends WindowState {
    number: number
    length: number
}

const STATUS: Record<WindowState['status'], { text: string; theme: LabelProps['theme']; icon?: typeof Check }> = {
    pending: { text: 'Waiting', theme: 'unknown', icon: Clock },
    running: { text: 'Running', theme: 'info' },
    done: { text: 'Done', theme: 'success', icon: Check },
    failed: { text: 'Failed', theme: 'danger', icon: Xmark },
}

interface StatusLabelProps {
    status: WindowState['status']
    stopped: boolean
    size?: LabelProps['size']
}

function StatusLabel({ status, stopped, size = 'xs' }: StatusLabelProps) {
    const { text, theme, icon } = STATUS[status]
    return (
        <Label
            size={size}
            theme={theme}
            loading={status === 'running'}
            icon={icon && <Icon data={icon} size={12} />}
            qa={`diagnosed-query-${status}`}
        >
            {status === 'pending' && stopped ? 'Not run' : text}
        </Label>
    )
}

function SentQueries({ queries }: { queries: SentQuery[] }) {
    return (
        <>
            {queries.map(({ id, sql }, i) => (
                <Flex key={i} direction="column" gap="spacing-2">
                    {/* Only ClickHouse has an id that Telescope sets itself. */}
                    {id && (
                        <Flex alignItems="center" gap="spacing-1">
                            <Text color="secondary">query_id</Text>
                            <Text variant="code-1" qa="diagnosed-query-id">
                                {id}
                            </Text>
                            <ClipboardButton text={id} size="xs" aria-label="Copy query_id" />
                        </Flex>
                    )}
                    <div className={styles.sql}>
                        <SqlHighlight value={sql} className={styles.sqlText} qa="diagnosed-query-sql" />
                        <ClipboardButton text={sql} size="s" aria-label="Copy SQL" />
                    </div>
                </Flex>
            ))}
        </>
    )
}

/**
 * The reads of the logs. The server does them in one request, and most often
 * the first window has enough rows, so a table would be one green line: each
 * read is a block with its numbers and its SQL instead.
 */
function LogsDetails({ run, timeZone }: { run: DiagnosedRun; timeZone: string }) {
    const several = run.windows.length > 1
    return (
        <Flex direction="column" gap="spacing-6" className={styles.details} qa="logs-diagnostics-details">
            {several && (
                <Text color="secondary">
                    {run.windows.length} queries, {formatTook(run.elapsedMs)}, {formatCount(run.rows)} rows
                </Text>
            )}
            {run.windows.map((window, i) => (
                <Flex key={window.from} direction="column" gap="spacing-3">
                    {several && <Text variant="subheader-2">Query {i + 1}</Text>}
                    <Flex gap="spacing-2" wrap>
                        <StatusLabel status={window.status} stopped size="s" />
                        {window.tookMs !== undefined && (
                            <Label size="s" value={formatTook(window.tookMs)}>
                                Duration
                            </Label>
                        )}
                        {window.rows !== undefined && (
                            <Label size="s" value={formatCount(window.rows)}>
                                Rows
                            </Label>
                        )}
                        <Label size="s" value={formatSpan(window.to - window.from)}>
                            Window
                        </Label>
                        <Label size="s" value={windowRange(window, timeZone)}>
                            Range
                        </Label>
                    </Flex>
                    {window.queries &&
                        (several ? (
                            <Disclosure summary="SQL">
                                <Flex direction="column" gap="spacing-2" className={styles.disclosed}>
                                    <SentQueries queries={window.queries} />
                                </Flex>
                            </Disclosure>
                        ) : (
                            <SentQueries queries={window.queries} />
                        ))}
                </Flex>
            ))}
        </Flex>
    )
}

/** What one query sent to the database, or why it failed. */
function QueryDetails({ row, stopped }: { row: QueryRow; stopped: boolean }) {
    const waiting = row.status === 'running' || (row.status === 'pending' && !stopped)
    return (
        <Flex direction="column" gap="spacing-2" className={styles.details} qa="diagnosed-query-details">
            <Text variant="subheader-2">Query {row.number}</Text>
            {row.error && row.status === 'failed' && (
                <Text color="danger" className={styles.error}>
                    {row.error}
                </Text>
            )}
            {row.queries && <SentQueries queries={row.queries} />}
            {!row.queries?.length && row.status !== 'failed' && (
                <Text color="secondary">
                    {waiting ? 'The SQL is here when the query ends.' : 'No SQL for this query.'}
                </Text>
            )}
        </Flex>
    )
}

/** Marks what opens or closes the panel by itself, so a press on it is not a press outside. */
export const DIAGNOSTICS_CONTROL = 'data-diagnostics-control'
const control = { [DIAGNOSTICS_CONTROL]: '' }

export type RunTab = 'logs' | 'graph' | 'facets'
export type DiagnosticsTab = RunTab | 'limits'

interface QueryDiagnosticsPanelProps {
    /** The last run of each half, null when it sent no queries. Absent for a kind that reports none. */
    runs?: Record<RunTab, DiagnosedRun | null>
    /** The source has facets, counted by queries of their own. */
    facets: boolean
    /** The first rows are still being read: their queries come with the answer. */
    reading: boolean
    /** Counts a failed query of the graph or of the facets again. */
    onRetry: (tab: RunTab, query: number) => void
    retryDisabled: boolean
    source: string
    quota: Quota | null
    tab: DiagnosticsTab
    /** The number of the query whose details are shown, from 1. */
    selected: number
    onSelect: (tab: DiagnosticsTab, query: number) => void
    timeZone: string
    /** The reader holds `view_request_diagnostics`, so the server sends the SQL. */
    showQueries: boolean
    onClose: () => void
}

/** How the logs and the graph were read: the totals, each query with its time and rows, and its SQL. */
export function QueryDiagnosticsPanel({
    runs,
    facets,
    reading,
    onRetry,
    retryDisabled,
    source,
    quota,
    tab,
    selected,
    onSelect,
    timeZone,
    showQueries,
    onClose,
}: QueryDiagnosticsPanelProps) {
    const [showRange, setShowRange] = useState(false)
    const run = tab === 'limits' ? null : runs?.[tab]
    return (
        <div className={styles.panel} data-qa="query-diagnostics-panel">
            <Flex alignItems="center" gap="spacing-4">
                <Text variant="subheader-3">Diagnostics</Text>
                <Flex alignItems="center" gap="spacing-4" className={styles.headerEnd}>
                    {run && tab !== 'logs' && (
                        <Checkbox checked={showRange} onUpdate={setShowRange} qa="query-diagnostics-range">
                            Show time range
                        </Checkbox>
                    )}
                    <Button view="flat" onClick={onClose} aria-label="Close diagnostics">
                        <Button.Icon>
                            <Xmark />
                        </Button.Icon>
                    </Button>
                </Flex>
            </Flex>
            <TabProvider value={tab} onUpdate={(next) => onSelect(next as DiagnosticsTab, 1)}>
                <TabList>
                    {runs && (
                        <Tab value="logs" icon={<Icon data={ListUl} size={16} />}>
                            Logs
                        </Tab>
                    )}
                    {runs && (
                        <Tab value="graph" icon={<Icon data={ChartColumn} size={16} />}>
                            Graph
                        </Tab>
                    )}
                    {runs && facets && (
                        <Tab
                            value="facets"
                            icon={<Icon data={LayoutSideContentLeft} size={16} />}
                            qa="diagnostics-facets"
                        >
                            Facets
                        </Tab>
                    )}
                    <Tab value="limits" icon={<Icon data={Speedometer} size={16} />} qa="diagnostics-limits">
                        Limits
                    </Tab>
                </TabList>
            </TabProvider>
            {tab === 'limits' ? (
                quota ? (
                    <QuotaDetails source={source} quota={quota} />
                ) : (
                    <Text color="secondary">The limits could not be read.</Text>
                )
            ) : run && tab === 'logs' ? (
                <LogsDetails run={run} timeZone={timeZone} />
            ) : run ? (
                <RunDetails
                    run={run}
                    timeZone={timeZone}
                    showRange={showRange}
                    selected={selected}
                    onSelect={(query) => onSelect(tab, query)}
                    showQueries={showQueries}
                    onRetry={(query) => onRetry(tab, query)}
                    retryDisabled={retryDisabled}
                />
            ) : (
                <Text color="secondary">
                    {tab === 'logs' && reading
                        ? 'The queries are here when the logs are read.'
                        : 'No queries in the last run.'}
                </Text>
            )}
        </div>
    )
}

interface RunDetailsProps {
    run: DiagnosedRun
    timeZone: string
    showRange: boolean
    selected: number
    onSelect: (query: number) => void
    showQueries: boolean
    onRetry: (query: number) => void
    retryDisabled: boolean
}

function RunDetails({
    run,
    timeZone,
    showRange,
    selected,
    onSelect,
    showQueries,
    onRetry,
    retryDisabled,
}: RunDetailsProps) {
    const rows = useMemo<QueryRow[]>(
        () => run.windows.map((window, i) => ({ ...window, number: i + 1, length: window.to - window.from })),
        [run.windows],
    )
    const hasFailed = rows.some(({ status }) => status === 'failed')
    const columns = useMemo<DataTableColumn<QueryRow>[]>(
        () => [
            { id: 'number', name: '#', width: 56, meta: { sort: true } },
            ...(showRange
                ? [{ id: 'range', name: 'Time range', width: 320, template: (q: QueryRow) => windowRange(q, timeZone) }]
                : []),
            {
                id: 'length',
                name: 'Window',
                width: 130,
                meta: { sort: true },
                template: (q) => formatSpan(q.length),
            },
            {
                id: 'tookMs',
                name: 'Duration',
                width: 100,
                align: 'end',
                meta: { sort: true },
                template: (q) => (q.tookMs === undefined ? '—' : formatTook(q.tookMs)),
            },
            {
                id: 'rows',
                name: 'Rows',
                width: 140,
                align: 'end',
                meta: { sort: true },
                template: (q) => (q.rows === undefined ? '—' : formatCount(q.rows)),
            },
            {
                id: 'status',
                name: 'Status',
                width: 110,
                template: (q) => <StatusLabel status={q.status} stopped={!run.running} />,
            },
            ...(hasFailed
                ? [
                      {
                          id: 'retry',
                          name: '',
                          width: 90,
                          template: (q: QueryRow) =>
                              q.status === 'failed' && (
                                  <Button
                                      size="xs"
                                      disabled={retryDisabled}
                                      onClick={(event) => {
                                          // The row has a click of its own.
                                          event.stopPropagation()
                                          onRetry(q.number)
                                      }}
                                      qa="diagnosed-query-retry"
                                  >
                                      Retry
                                  </Button>
                              ),
                      },
                  ]
                : []),
        ],
        [showRange, timeZone, run.running, onRetry, hasFailed, retryDisabled],
    )

    const expandable = showQueries || rows.some(({ error }) => error)
    const row = rows.find(({ number }) => number === selected)
    const details = row && (showQueries || row.error) ? row : undefined
    const done = rows.filter(({ status }) => status === 'done').length
    return (
        <>
            <Text color="secondary">
                {done} of {rows.length} queries, {formatTook(run.elapsedMs)}, {formatCount(run.rows)} rows
            </Text>
            <div className={styles.queries}>
                <DataTable
                    data={rows}
                    columns={columns}
                    getRowId={(q) => String(q.number)}
                    onRowClick={expandable ? (q) => onSelect(q.number) : undefined}
                    rowClassName={(q) => (q.number === details?.number ? styles.selected : undefined)}
                    qa="query-diagnostics-queries"
                />
            </div>
            {details && <QueryDetails row={details} stopped={!run.running} />}
        </>
    )
}

/** Shown only when a rate limit is nearly or fully used up. Concurrency is back at zero between runs. */
export function LimitsWarning({ quota, onClick }: { quota: Quota | null; onClick: () => void }) {
    const level = quotaLevel(quota?.counters.filter((c) => isRate(c.counter)) ?? [])
    if (level === 'ok') {
        return null
    }
    const title = level === 'danger' ? 'A rate limit is reached' : 'A rate limit is nearly reached'
    return (
        <Button
            view={level === 'danger' ? 'flat-danger' : 'flat-warning'}
            size="s"
            onClick={onClick}
            qa="limits-warning"
            {...control}
            title={title}
            aria-label={title}
        >
            <Button.Icon>
                <Speedometer />
            </Button.Icon>
        </Button>
    )
}

interface DiagnosticsButtonProps {
    tab: RunTab
    open: boolean
    onToggle: () => void
    /** The run the button sums up; null while it is read, or for a source that reports no queries. */
    run: DiagnosedRun | null
    /** Only the icon: the summary is in the title. For a place with little room. */
    compact?: boolean
}

export function DiagnosticsButton({ tab, open, onToggle, run, compact = false }: DiagnosticsButtonProps) {
    const title = { logs: 'Logs diagnostics', graph: 'Graph diagnostics', facets: 'Facets diagnostics' }[tab]
    const summary = runSummary(run)
    return (
        <Button
            view="flat-secondary"
            size="s"
            selected={open}
            onClick={onToggle}
            qa={`${tab}-diagnostics`}
            {...control}
            title={compact && summary ? `${title}: ${summary}` : title}
            aria-label={summary ? `${title}: ${summary}` : title}
        >
            <Button.Icon>
                <Pulse />
            </Button.Icon>
            {(!compact && summary) || null}
        </Button>
    )
}
