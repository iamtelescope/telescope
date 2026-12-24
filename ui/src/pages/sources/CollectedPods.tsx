import { useCallback } from 'react'

import { listCollectedPods, type CollectedPod } from '@/api/sources'
import type { ListParams } from '@/api/listing'
import { useServerList } from '@/app/useServerList'
import { RefreshButton } from '@/components/common/RefreshButton'
import { DataTableCard } from '@/components/common/DataTableCard'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

/** The columns marked `sort: true` below -- what the server orders by. */
const SORT_KEYS = ['context', 'namespace', 'pod', 'phase', 'node', 'workload'] as const

const COLUMNS: DataTableColumn<CollectedPod>[] = [
    { id: 'context', name: 'Context', width: 200, meta: { sort: true } },
    { id: 'namespace', name: 'Namespace', width: 180, meta: { sort: true } },
    { id: 'pod', name: 'Pod', meta: { sort: true } },
    { id: 'phase', name: 'Phase', width: 110, meta: { sort: true } },
    { id: 'node', name: 'Node', width: 220, meta: { sort: true } },
    {
        id: 'workload',
        name: 'Workload',
        width: 240,
        meta: { sort: true },
        template: (pod) => (pod.workload ? `${pod.workload_kind} ${pod.workload}`.trim() : '—'),
    },
]

/** The pods the collector holds for a source, as the server pages them. */
export function CollectedPods({ slug }: { slug: string }) {
    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listCollectedPods(slug, params, signal),
        [slug],
    )
    const list = useServerList({
        table: 'collected-pods',
        fetch,
        defaultSort: 'context',
        sortKeys: SORT_KEYS,
        inUrl: false,
    })

    return (
        <DataTableCard
            qa="collected-pods"
            loading={list.loading}
            refreshing={list.refreshing}
            columns={COLUMNS}
            isEmpty={list.items.length === 0}
            failed={list.failed}
            emptyText={
                list.failed
                    ? 'Could not load the collected pods'
                    : list.search
                      ? 'No pods match the filter'
                      : 'Nothing is collected yet'
            }
            emptyDescription={list.failed || list.search ? undefined : 'The Status tab says how far each context is.'}
            search={list.search}
            onSearch={list.setSearch}
            searchPlaceholder="Filter by context, namespace, pod, phase, node or workload…"
            filters={<RefreshButton onClick={list.reload} disabled={list.loading} qa="collected-pods-refresh" />}
            pagination={{
                page: list.page,
                pageSize: list.pageSize,
                pageSizeOptions: list.pageSizeOptions,
                total: list.total,
                onPageChange: list.setPage,
                onPageSizeChange: list.setPageSize,
            }}
        >
            <DataTable
                data={list.items}
                columns={COLUMNS}
                getRowId={(pod) => `${pod.context}/${pod.namespace}/${pod.pod}`}
                sortState={list.sortState}
                onSortStateChange={list.setSortState}
                disableDataSorting
            />
        </DataTableCard>
    )
}

/** The same card before the source itself is known. */
export function CollectedPodsSkeleton() {
    return (
        <DataTableCard
            loading
            columns={COLUMNS}
            isEmpty={false}
            emptyText=""
            search=""
            onSearch={() => {}}
            filters={<RefreshButton disabled />}
        >
            {null}
        </DataTableCard>
    )
}
