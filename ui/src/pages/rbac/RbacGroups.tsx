import { useMemo, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Flex, Link, Text } from '@gravity-ui/uikit'
import { PersonsLock, Plus } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { listGroups, type RbacGroupListEntry } from '@/api/rbac'
import { canCreateGroup } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what /ui/v1/rbac/groups orders by. */
const SORT_KEYS = ['name', 'slug', 'user_count'] as const

export function RbacGroups() {
    const navigate = useNavigate()
    const user = useCurrentUser()
    const list = useServerList({ table: 'groups', fetch: listGroups, defaultSort: 'name', sortKeys: SORT_KEYS })

    const columns = useMemo<DataTableColumn<RbacGroupListEntry>[]>(
        () => [
            // ID and Name take only what they need; Members has no width, so
            // the slack collects there rather than padding out the two columns
            // people actually read.
            {
                id: 'name',
                name: 'Name',
                width: 220,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (group) => (
                    <Flex gap="spacing-2" alignItems="center">
                        <Link
                            qa={`group-link-${group.slug}`}
                            href={`/rbac/groups/${group.slug}`}
                            onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                                if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                    return
                                }
                                event.preventDefault()
                                navigate(`/rbac/groups/${group.slug}`)
                            }}
                        >
                            {group.name}
                        </Link>
                        <ManagedLabel manager={group.manager} />
                    </Flex>
                ),
            },
            {
                id: 'slug',
                name: 'Slug',
                width: 220,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (group) => <Text color="secondary">{group.slug}</Text>,
            },
            { id: 'user_count', name: 'Members', meta: { sort: true } },
        ],
        [navigate],
    )

    return (
        <Page
            crumbs={[{ text: 'Groups', icon: PersonsLock }]}
            loading={list.loading}
            actions={
                canCreateGroup(user) ? (
                    <Button view="action" onClick={() => navigate('/rbac/groups/-/new')}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        New group
                    </Button>
                ) : null
            }
        >
            <DataTableCard
                qa="groups-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed
                        ? 'Could not load groups'
                        : list.search
                          ? 'No groups match the filter'
                          : 'No groups found'
                }
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by name…"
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
                    getRowId={(group) => group.slug}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
        </Page>
    )
}
