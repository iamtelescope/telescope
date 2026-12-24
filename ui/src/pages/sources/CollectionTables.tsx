import { Label, Text, type LabelProps } from '@gravity-ui/uikit'

import type { CollectionContext } from '@/api/sources'
import { RefreshButton } from '@/components/common/RefreshButton'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { Timestamp } from '@/components/common/Timestamp'
import { Section } from '@/components/layout/Section'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import type { SourceCollection } from './useSourceCollection'
import styles from './CollectionTables.module.css'

const DASH = '—'

const STATES: Record<CollectionContext['state'], { text: string; theme: LabelProps['theme'] }> = {
    ready: { text: 'Ready', theme: 'success' },
    degraded: { text: 'Degraded', theme: 'warning' },
    error: { text: 'Error', theme: 'danger' },
    syncing: { text: 'Syncing', theme: 'info' },
    cold: { text: 'Not started', theme: 'unknown' },
    pending: { text: 'Pending', theme: 'unknown' },
}

const counted = (row: CollectionContext) => row.state !== 'pending'
const count = (
    id: 'namespaces' | 'pods' | 'containers' | 'watch_failures' | 'write_failures',
    name: string,
    width: number,
) => ({
    id,
    name,
    width,
    meta: { sort: true },
    template: (row: CollectionContext) => (counted(row) ? row[id].toLocaleString('en-US') : DASH),
})

const CONTEXT: DataTableColumn<CollectionContext> = { id: 'context', name: 'Context', width: 240, meta: { sort: true } }

const STATUS_COLUMNS: DataTableColumn<CollectionContext>[] = [
    CONTEXT,
    {
        id: 'state',
        name: 'State',
        width: 120,
        meta: { sort: true },
        template: (row) => <Label theme={STATES[row.state]?.theme}>{STATES[row.state]?.text ?? row.state}</Label>,
    },
    {
        id: 'synced_at',
        name: 'Synced',
        width: 180,
        meta: { sort: true },
        template: (row) => (row.synced_at ? <Timestamp value={row.synced_at} /> : DASH),
    },
    count('namespaces', 'Namespaces', 120),
    count('pods', 'Pods', 90),
    count('containers', 'Containers', 120),
    {
        id: 'error',
        name: 'Error',
        meta: { sort: true },
        template: (row) =>
            row.error ? (
                <div className={styles.error}>
                    <Text variant="body-1" color="danger-heavy">
                        {row.error}
                    </Text>
                </div>
            ) : (
                DASH
            ),
    },
]

const COLLECTOR_COLUMNS: DataTableColumn<CollectionContext>[] = [
    CONTEXT,
    count('watch_failures', 'Watch failures', 150),
    count('write_failures', 'Write failures', 150),
    {
        id: 'last_event_at',
        name: 'Last event',
        meta: { sort: true },
        template: (row) => (row.last_event_at ? <Timestamp value={row.last_event_at} relative /> : DASH),
    },
]

interface TableProps {
    title: string
    note?: string
    qa: string
    source: SourceCollection
    columns: DataTableColumn<CollectionContext>[]
}

function ContextsTable({ title, note, qa, source, columns }: TableProps) {
    const rows = source.status?.contexts
    return (
        <Section
            title={title}
            actions={
                <RefreshButton
                    loading={source.refreshing}
                    disabled={!rows && !source.error}
                    onClick={source.reload}
                    qa={`${qa}-refresh`}
                />
            }
            note={
                (note || (rows && source.error)) && (
                    <>
                        {note && (
                            <Text variant="body-1" color="secondary" as="div">
                                {note}
                            </Text>
                        )}
                        {rows && source.error && (
                            <Text variant="body-1" color="danger" as="div" qa={`${qa}-refresh-error`}>
                                The last refresh failed: {source.error}
                            </Text>
                        )}
                    </>
                )
            }
            flush={Boolean(rows) || !source.error}
            qa={qa}
        >
            {rows ? (
                <DataTable
                    data={rows}
                    columns={columns}
                    getRowId={(row) => row.context}
                    defaultSortState={[{ column: 'context', order: 'asc' }]}
                    scrollClassName={styles.scroll}
                    stickyHeader
                    emptyMessage="The connection gives this source no contexts."
                />
            ) : source.error ? (
                <Text variant="body-1" color="danger" qa={`${qa}-error`}>
                    {source.error}
                </Text>
            ) : (
                <TableSkeleton columns={columns} rows={3} />
            )}
        </Section>
    )
}

/** Each context of the source: whether it is collected, how much, and why not. */
export function CollectionContexts({ source }: { source: SourceCollection }) {
    return <ContextsTable title="Contexts" qa="collection-contexts" source={source} columns={STATUS_COLUMNS} />
}

/** How well the collection goes: what failed, and when a cluster last sent something. */
export function CollectorCounters({ source }: { source: SourceCollection }) {
    return (
        <ContextsTable
            title="Collector"
            note="Counted since the configuration of the source last changed. A watch that failed is opened again, and a write that failed is repeated."
            qa="collector-counters"
            source={source}
            columns={COLLECTOR_COLUMNS}
        />
    )
}
