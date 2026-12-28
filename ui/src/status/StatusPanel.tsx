import { useCallback, useMemo, useState, type ReactNode } from 'react'
import { Card, DefinitionList, Flex, HelpMark, Label, Skeleton, Text } from '@gravity-ui/uikit'

import {
    getConnectionStatus,
    getSourceStatus,
    type ObjectStatus,
    type StatusBlock,
    type StatusChart,
} from '@/api/status'
import { RefreshButton } from '@/components/common/RefreshButton'
import { Timestamp } from '@/components/common/Timestamp'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { Chart, type ChartData } from '@/components/chart/Chart'
import { Section, SectionSkeleton } from '@/components/layout/Section'
import styles from './StatusPanel.module.css'

interface StatusPanelProps {
    kind: 'connection' | 'source'
    slug: string
}

/**
 * What the server holds for one connection or source right now, and what the
 * database behind it says about itself.
 *
 * Two kinds of numbers are on this page and they must not be mixed up. The
 * count of running queries comes from Postgres, so it is true for all replicas
 * of Telescope. The pool belongs to ONE replica - the one that answered - so
 * the page names that replica. The blocks below are read from the database on
 * each load, with a short timeout, and each one fails on its own: an account
 * that may not read `system.processes` still gets the version and the table.
 */
export function StatusPanel({ kind, slug }: StatusPanelProps) {
    const [status, setStatus] = useState<ObjectStatus | null>(null)
    const [error, setError] = useState<string | null>(null)
    const [loading, setLoading] = useState(true)
    const [generation, setGeneration] = useState(0)

    const load = useCallback(
        async (signal: AbortSignal) => {
            setLoading(true)
            const response = await (kind === 'connection' ? getConnectionStatus : getSourceStatus)(slug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setError(response.errors[0] ?? 'The status could not be loaded.')
                return
            }
            setError(null)
            setStatus(response.data)
        },
        [kind, slug],
    )
    // `generation` is the Refresh button: the same load, asked for again.
    useAbortableEffect((signal) => void load(signal), [load, generation])

    if (!status && loading) {
        return <StatusPanelSkeleton />
    }
    if (!status) {
        return (
            <div className={styles.panel}>
                <Section title="Status">
                    <Text variant="body-1" color="danger" qa="status-error">
                        {error}
                    </Text>
                </Section>
            </div>
        )
    }

    const pool = status.pool
    // The first block is the one that every kind reads first: when it has an
    // error, the database did not answer at all.
    const server = status.blocks.find((block) => block.key === 'server')
    // What ClickHouse itself runs for the account: a tile of the first row,
    // next to what Telescope counts. It has no block of its own.
    const running = status.blocks.find((block) => block.key === 'running')
    const history = status.blocks.find((block) => block.key === 'history')
    // The limits of the account stand under the pool, in the left column, and
    // the server next to them: both columns then start with what is live.
    const order = (block: StatusBlock) => (block.key === 'limits' ? 0 : 1)
    const narrow = status.blocks
        .filter((block) => block !== running && block !== history)
        .sort((a, b) => order(a) - order(b))
    // The pool is the first block of the left column, so it counts as one.
    const half = Math.max(Math.ceil((narrow.length + (pool ? 1 : 0)) / 2) - (pool ? 1 : 0), 0)

    return (
        <Flex direction="column" gap="spacing-2" className={styles.panel}>
            {/* The answer to "is it alive" in one line, before any detail. */}
            <Flex gap="spacing-2" alignItems="flex-start" justifyContent="space-between" wrap qa="status-queries">
                <Flex gap="spacing-2" wrap>
                    {server && (
                        <Tile label={kindNames[status.kind] ?? status.kind} qa="status-alive">
                            <Text variant="header-2" color={server.error ? 'danger' : 'positive'}>
                                {server.error ? 'Unreachable' : 'Reachable'}
                            </Text>
                        </Tile>
                    )}
                    {pool && (
                        <Tile label="Connection pool">
                            <Text variant="header-2" color={pool.last_error && !pool.open ? 'danger' : 'primary'}>
                                {pool.open ? 'Open' : pool.last_error ? 'Error' : 'Closed'}
                            </Text>
                        </Tile>
                    )}
                    <LoadTile
                        label="In-flight queries (Telescope)"
                        running={status.running_queries}
                        limit={status.max_concurrent}
                        qa="status-running"
                    />
                    {running && (
                        <Tile
                            label="In-flight queries (ClickHouse)"
                            note="Queries of the account of the connection that ClickHouse runs now. More than Telescope counts, for a long time: queries stay in ClickHouse after Telescope stopped waiting for them."
                        >
                            <Text variant="header-2" color={running.error ? 'secondary' : 'primary'}>
                                {running.items[0]?.value ?? 'no access'}
                            </Text>
                        </Tile>
                    )}
                    {status.connection && (
                        <LoadTile
                            label="In-flight queries of the connection"
                            running={status.connection.running_queries}
                            limit={status.connection.max_concurrent}
                            qa="status-connection-running"
                        />
                    )}
                </Flex>
                <RefreshButton
                    size="s"
                    loading={loading}
                    onClick={() => setGeneration((n) => n + 1)}
                    qa="status-refresh"
                />
            </Flex>
            {error && (
                <Text variant="body-1" color="danger">
                    The last refresh failed: {error}
                </Text>
            )}

            {/* Short lists of facts stand in two columns when there is room;
                charts and tables take the full width under them. */}
            <div className={styles.blocks}>
                {[narrow.slice(0, half), narrow.slice(half)].map((blocks, column) => (
                    <div key={column} className={styles.column}>
                        {column === 0 && pool && (
                            <Section title="Connection pool" qa="status-pool">
                                <DefinitionList nameMaxWidth={nameWidth}>
                                    <DefinitionList.Item
                                        name="Replica"
                                        note="Each replica of Telescope has its own pool. This is the pool of the replica that answered."
                                    >
                                        {status.replica || 'unknown'}
                                    </DefinitionList.Item>
                                    <DefinitionList.Item
                                        name="Connections"
                                        note="A pool that no query used for some time is closed. The next query opens it."
                                    >
                                        {pool.open
                                            ? `${pool.in_use} in use, ${pool.idle} free, at most ${pool.max_open}`
                                            : `closed, at most ${pool.max_open}`}
                                    </DefinitionList.Item>
                                    {!!pool.last_used_at && (
                                        <DefinitionList.Item name="Last query">
                                            <Timestamp value={pool.last_used_at} />
                                        </DefinitionList.Item>
                                    )}
                                    {!!pool.last_error && (
                                        <DefinitionList.Item name="Last error">
                                            <Text variant="body-1" color="danger">
                                                {pool.last_error}
                                                {!!pool.last_error_at && (
                                                    <>
                                                        {' ('}
                                                        <Timestamp value={pool.last_error_at} />)
                                                    </>
                                                )}
                                            </Text>
                                        </DefinitionList.Item>
                                    )}
                                </DefinitionList>
                            </Section>
                        )}
                        {blocks.map((block) => (
                            <BlockSection key={block.key} block={block} />
                        ))}
                    </div>
                ))}
            </div>
            {/* The last hour, from the query log of the database: each chart
                is a block of its own, two in a row. Without the log, one block
                says why. */}
            {history?.error && <BlockSection block={history} />}
            {history?.charts && history.charts.length > 0 && (
                <div className={styles.charts}>
                    {history.charts.map((chart) => (
                        <StatusChartView key={chart.key} chart={chart} />
                    ))}
                </div>
            )}
        </Flex>
    )
}

const nameWidth = 220

/** One fact to read from afar: its name, and the value under it. */
function Tile({ label, note, qa, children }: { label: string; note?: string; qa?: string; children: ReactNode }) {
    return (
        <Card view="outlined" className={styles.tile} qa={qa}>
            <Flex gap="spacing-1" alignItems="center">
                <Text variant="body-1" color="secondary">
                    {label}
                </Text>
                {note && <HelpMark>{note}</HelpMark>}
            </Flex>
            {children}
        </Card>
    )
}

/**
 * Queries that run now, against the limit of queries at one time when there is
 * one. Only totals: who runs them is on the Guardrails tab, for who may see it.
 */
function LoadTile({ label, running, limit, qa }: { label: string; running: number; limit: number | null; qa: string }) {
    let color: 'primary' | 'warning' | 'danger' = 'primary'
    if (limit !== null && limit > 0) {
        color = running >= limit ? 'danger' : running >= limit * 0.8 ? 'warning' : color
    }
    return (
        <Tile label={label}>
            <Text variant="header-2" color={color}>
                <span data-qa={qa}>{running}</span>
                {limit !== null && ` of ${limit}`}
            </Text>
        </Tile>
    )
}

function StatusChartView({ chart }: { chart: StatusChart }) {
    const data = useMemo<ChartData>(
        () => ({
            series: {
                data: chart.series.map((series) => {
                    const points = series.data.map((value, index) => ({ x: chart.timestamps[index], y: value }))
                    // Parts of one whole are bars on top of each other; anything
                    // else is a line, where a sum would mean nothing.
                    if (chart.stacked) {
                        return { type: 'bar-x' as const, name: series.name, stacking: 'normal' as const, data: points }
                    }
                    // A minute with no value is a gap in the line, not a zero.
                    return { type: 'line' as const, name: series.name, nullMode: 'skip' as const, data: points }
                }),
            },
            xAxis: { type: 'datetime' },
            legend: { enabled: chart.series.length > 1, position: 'bottom' },
            tooltip: {
                valueFormat: { type: 'number', precision: chart.stacked ? 0 : 1, lang: 'en' },
                totals: { enabled: chart.stacked === true, label: 'Total' },
                // The same shape of date as everywhere else in the app.
                headerFormat: { type: 'date', format: 'YYYY-MM-DD HH:mm' },
            },
        }),
        [chart],
    )
    return (
        <div className={styles.chartCell}>
            <Section title={chart.title} qa={`status-block-history-${chart.key}`}>
                <div className={styles.chart} data-qa={`status-chart-${chart.key}`}>
                    <Chart data={data} />
                </div>
            </Section>
        </div>
    )
}

const kindNames: Record<string, string> = {
    clickhouse: 'ClickHouse',
    starrocks: 'StarRocks',
    docker: 'Docker',
    kubernetes: 'Kubernetes',
}

/** A list of short facts that the database gave, or why it gave none. */
function BlockSection({ block }: { block: StatusBlock }) {
    return (
        <Section title={block.title} qa={`status-block-${block.key}`}>
            <Flex direction="column" gap="spacing-3">
                {block.error && (
                    <Text variant="body-1" color="secondary" qa={`status-block-${block.key}-error`}>
                        {block.error}
                    </Text>
                )}
                {block.items.length > 0 && (
                    <DefinitionList nameMaxWidth={nameWidth}>
                        {block.items.map((item) => (
                            // The explanation of a row is behind its help mark:
                            // the page is a list of short facts.
                            <DefinitionList.Item key={item.label} name={item.label} note={item.note || undefined}>
                                <Flex gap="spacing-2" alignItems="center" wrap>
                                    {item.value}
                                    {item.warn && (
                                        <Label theme="warning" size="xs">
                                            Warning
                                        </Label>
                                    )}
                                </Flex>
                            </DefinitionList.Item>
                        ))}
                    </DefinitionList>
                )}
            </Flex>
        </Section>
    )
}

/** The headings that every kind has, so the tab does not jump when the answer lands. */
export function StatusPanelSkeleton() {
    return (
        <Flex direction="column" gap="spacing-2" className={styles.panel}>
            <Flex gap="spacing-2">
                <Skeleton className={styles.tileSkeleton} />
                <Skeleton className={styles.tileSkeleton} />
                <Skeleton className={styles.tileSkeleton} />
            </Flex>
            <div className={styles.blocks}>
                <div className={styles.column}>
                    <SectionSkeleton title="Connection pool" rows={3} />
                </div>
                <div className={styles.column}>
                    <SectionSkeleton title="Server" rows={3} />
                </div>
            </div>
        </Flex>
    )
}
