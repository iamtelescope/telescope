import { useMemo, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Flex, Link } from '@gravity-ui/uikit'
import { Database, Plus } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { listSources, type SourceListEntry } from '@/api/sources'
import { canCreateSource } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from '@/components/common/tableColumns.module.css'
import { KindBadge } from '@/pages/connections/KindIcon'
import { SourceTypeBadge } from './SourceTypeBadge'

/** The columns marked `sort: true` below -- what /ui/v1/sources orders by. */
const SORT_KEYS = ['name', 'slug', 'kind', 'type', 'connection', 'description'] as const

export function Sources() {
    const navigate = useNavigate()
    const user = useCurrentUser()

    const list = useServerList({ table: 'sources', fetch: listSources, defaultSort: 'name', sortKeys: SORT_KEYS })

    const columns = useMemo<DataTableColumn<SourceListEntry>[]>(
        () => [
            // Everything but Description takes only the width it needs -- the
            // description is the one free-text column, so the slack goes there.
            {
                id: 'name',
                name: 'Name',
                width: 200,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (source) => (
                    <Flex gap="spacing-2" alignItems="center">
                        <Link
                            qa={`source-link-${source.slug}`}
                            href={`/sources/${source.slug}`}
                            onClick={(event: MouseEvent) => {
                                event.preventDefault()
                                navigate(`/sources/${source.slug}`)
                            }}
                        >
                            {source.name}
                        </Link>
                        <ManagedLabel manager={source.manager} />
                    </Flex>
                ),
            },
            { id: 'slug', name: 'Slug', width: 200, className: styles.shrink, meta: { sort: true, shrink: true } },
            {
                id: 'kind',
                name: 'Kind',
                width: 150,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (source) => <KindBadge kind={source.kind} />,
            },
            {
                id: 'type',
                name: 'Type',
                width: 120,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (source) => <SourceTypeBadge type={source.type} />,
            },
            {
                id: 'connection',
                name: 'Connection',
                width: 180,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (source) => {
                    // Without read access the server leaves the connection
                    // out, so there is nothing to name or link.
                    const connection = source.connection
                    if (!connection) {
                        return '—'
                    }
                    return (
                        <Link
                            href={`/connections/${connection.slug}`}
                            onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                                if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                    return
                                }
                                event.preventDefault()
                                navigate(`/connections/${connection.slug}`)
                            }}
                        >
                            {connection.name}
                        </Link>
                    )
                },
            },
            {
                id: 'description',
                name: 'Description',
                meta: { sort: true },
                template: (source) => source.description || '—',
            },
        ],
        [navigate],
    )

    return (
        <Page
            crumbs={[{ text: 'Sources', icon: Database }]}
            loading={list.loading}
            actions={
                canCreateSource(user) ? (
                    <Button view="action" onClick={() => navigate('/sources/-/new')}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        New source
                    </Button>
                ) : null
            }
        >
            <DataTableCard
                qa="sources-table"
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
                searchPlaceholder="Filter by name, slug, kind or description…"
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
