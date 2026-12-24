import { useMemo, type ReactNode } from 'react'
import { Text } from '@gravity-ui/uikit'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { ConfiguredGuardrails } from '@/api/guardrails'
import type { ServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { managedColumn } from '@/components/common/ManagedLabel'
import { ObjectLink } from '@/components/common/ObjectLink'
import styles from '@/components/common/tableColumns.module.css'
import { entityType, limitText, NO_LIMIT, type LimitKey } from '@/guardrails/limitsMath'

interface ConfiguredTableProps {
    list: ServerList<ConfiguredGuardrails>
    filters: ReactNode
    filtered: boolean
}

const LIMIT_COLUMNS: { key: LimitKey; name: string }[] = [
    { key: 'max_concurrent', name: 'Concurrent, everyone' },
    { key: 'max_concurrent_per_user', name: 'Concurrent, per user' },
    { key: 'rate', name: 'Rate, everyone' },
    { key: 'rate_per_user', name: 'Rate, per user' },
    { key: 'timeout', name: 'Timeout' },
    { key: 'max_time_range', name: 'Longest range' },
]

/** Every connection and source with the limits set on it, idle or not. */
export function ConfiguredTable({ list, filters, filtered }: ConfiguredTableProps) {
    const columns = useMemo<DataTableColumn<ConfiguredGuardrails>[]>(
        () => [
            {
                id: 'resource',
                name: 'Entity',
                template: (c) => {
                    const href = `/${c.resource.kind === 'connection' ? 'connections' : 'sources'}/${c.resource.name}?tab=guardrails`
                    return (
                        <ObjectLink kind={c.resource.kind} href={href} qa={`guardrails-configured-${c.resource.name}`}>
                            {c.name || c.resource.name}
                        </ObjectLink>
                    )
                },
            },
            {
                id: 'type',
                name: 'Type',
                className: styles.shrink,
                meta: { shrink: true },
                template: (c) => <Text color="secondary">{entityType(c.resource.kind)}</Text>,
            },
            managedColumn((c) => c.guardrails.manager),
            ...LIMIT_COLUMNS.map(
                ({ key, name }): DataTableColumn<ConfiguredGuardrails> => ({
                    id: key,
                    name,
                    className: styles.shrink,
                    meta: { shrink: true },
                    template: (c) => {
                        const text = limitText(c.guardrails, key)
                        return text === NO_LIMIT ? <Text color="hint">{text}</Text> : text
                    },
                }),
            ),
        ],
        [],
    )

    return (
        <DataTableCard
            qa="guardrails-configured-table"
            loading={list.loading}
            refreshing={list.refreshing}
            columns={columns}
            isEmpty={list.items.length === 0}
            failed={list.failed}
            filtered={filtered}
            emptyText={list.failed ? 'Could not load the limits' : 'No connection or source yet'}
            search={list.search}
            onSearch={list.setSearch}
            searchPlaceholder="Filter by name or slug…"
            filters={filters}
            pagination={{
                page: list.page,
                pageSize: list.pageSize,
                pageSizeOptions: list.pageSizeOptions,
                total: list.total,
                onPageChange: list.setPage,
                onPageSizeChange: list.setPageSize,
            }}
        >
            <DataTable data={list.items} columns={columns} getRowId={(c) => `${c.resource.kind}:${c.resource.name}`} />
        </DataTableCard>
    )
}
