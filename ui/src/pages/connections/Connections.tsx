import { useMemo, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Flex, Link } from '@gravity-ui/uikit'
import { PlugConnection, Plus } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { listConnections, type ConnectionListEntry } from '@/api/connections'
import { canCreateConnection } from '@/api/types'
import { KindBadge } from './KindIcon'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { formatDateTime } from '@/app/datetime'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what /ui/v1/connections orders by. */
const SORT_KEYS = ['name', 'slug', 'kind', 'description', 'created_at', 'updated_at'] as const

export function Connections() {
    const navigate = useNavigate()
    const user = useCurrentUser()

    const list = useServerList({
        table: 'connections',
        fetch: listConnections,
        defaultSort: 'name',
        sortKeys: SORT_KEYS,
    })

    const columns = useMemo<DataTableColumn<ConnectionListEntry>[]>(
        () => [
            // Everything but Description takes only the width it needs -- the
            // description is the one free-text column, so the slack goes there.
            {
                id: 'name',
                name: 'Name',
                width: 200,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (c) => (
                    <Flex gap="spacing-2" alignItems="center">
                        <Link
                            qa={`connection-link-${c.slug}`}
                            href={`/connections/${c.slug}`}
                            onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                                if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                    return
                                }
                                event.preventDefault()
                                navigate(`/connections/${c.slug}`)
                            }}
                        >
                            {c.name}
                        </Link>
                        <ManagedLabel manager={c.manager} />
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
                template: (c) => <KindBadge kind={c.kind} />,
            },
            { id: 'description', name: 'Description', meta: { sort: true }, template: (c) => c.description || '—' },
            {
                id: 'created_at',
                name: 'Created',
                width: 175,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (c) => formatDateTime(c.created_at),
            },
            {
                id: 'updated_at',
                name: 'Updated',
                width: 175,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (c) => formatDateTime(c.updated_at),
            },
        ],
        [navigate],
    )

    return (
        <Page
            crumbs={[{ text: 'Connections', icon: PlugConnection }]}
            loading={list.loading}
            actions={
                canCreateConnection(user) ? (
                    <Button view="action" qa="connection-create" onClick={() => navigate('/connections/-/new')}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        New connection
                    </Button>
                ) : undefined
            }
        >
            <DataTableCard
                qa="connections-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed
                        ? 'Could not load connections'
                        : list.search
                          ? 'No connections match the filter'
                          : 'No connections found'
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
                    getRowId={(c) => c.slug}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
        </Page>
    )
}
