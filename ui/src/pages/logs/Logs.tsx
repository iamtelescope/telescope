import { useCallback, useMemo, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Link } from '@gravity-ui/uikit'
import { FileText } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { ListParams } from '@/api/listing'
import { listSources, type SourceListEntry } from '@/api/sources'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import styles from '@/components/common/tableColumns.module.css'
import { KindBadge } from '@/pages/connections/KindIcon'

/** The columns marked `sort: true` below -- what /ui/v1/sources orders by. */
const SORT_KEYS = ['slug', 'kind', 'name', 'description'] as const

/**
 * The landing page and the way into the log viewer: every row goes straight to
 * that source's explorer, rather than to its configuration.
 */
export function Logs() {
    const navigate = useNavigate()

    // Every row here is a door into the explorer, so a source the caller
    // cannot query does not belong on the page -- `read` without `use` (the
    // viewer and editor roles) would send them somewhere every request 403s.
    // Those sources are still listed under Sources.
    const fetchUsable = useCallback(
        (params: ListParams, signal: AbortSignal) => listSources({ ...params, access: 'use', type: 'logs' }, signal),
        [],
    )
    const list = useServerList({ table: 'logs', fetch: fetchUsable, defaultSort: 'slug', sortKeys: SORT_KEYS })

    const explore = (slug: string) => navigate(`/explore/logs/${slug}`)

    const columns = useMemo<DataTableColumn<SourceListEntry>[]>(
        () => [
            // Everything but Description takes only the width it needs -- the
            // description is the one free-text column, so the slack goes there.
            {
                id: 'slug',
                name: 'Slug',
                width: 200,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (source) => (
                    <Link
                        qa={`explore-link-${source.slug}`}
                        href={`/explore/logs/${source.slug}`}
                        onClick={(event: MouseEvent) => {
                            event.preventDefault()
                            explore(source.slug)
                        }}
                    >
                        {source.slug}
                    </Link>
                ),
            },
            {
                id: 'kind',
                name: 'Kind',
                width: 150,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (source) => <KindBadge kind={source.kind} />,
            },
            { id: 'name', name: 'Name', width: 200, className: styles.shrink, meta: { sort: true, shrink: true } },
            {
                id: 'description',
                name: 'Description',
                meta: { sort: true },
                template: (source) => source.description || '—',
            },
        ],
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [navigate],
    )

    return (
        <Page crumbs={[{ text: 'Logs', icon: FileText }]} loading={list.loading}>
            <DataTableCard
                qa="logs-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed
                        ? 'Could not load sources'
                        : list.search
                          ? 'No sources match the filter'
                          : 'No sources found'
                }
                emptyDescription={list.failed || list.search ? undefined : 'Or you may not have access to any.'}
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by slug, name, kind or description…"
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
                    columns={columns}
                    getRowId={(source) => source.slug}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
        </Page>
    )
}
