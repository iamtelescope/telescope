import { useMemo, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Flex, Label, Link } from '@gravity-ui/uikit'
import { Persons, Plus } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { listUsers, userHref, type RbacUser } from '@/api/rbac'
import { canCreateUser } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { formatDateTime } from '@/app/datetime'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import { InviteLabel } from './inviteStatus'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what /ui/v1/rbac/users orders by. */
const SORT_KEYS = ['username', 'first_name', 'last_name', 'is_active', 'last_login'] as const

const DASH = '—'

// Both halves are their own column, so each falls back on its own rather than
// the pair collapsing to a single dash.
function displayFirstName(user: RbacUser): string {
    return user.first_name || DASH
}

function displayLastName(user: RbacUser): string {
    return user.last_name || DASH
}

// last_login is nullable on the wire; formatting it blindly renders
// "Invalid Date" for anyone who has never signed in.
function displayLastLogin(user: RbacUser): string {
    return user.last_login ? formatDateTime(user.last_login) : DASH
}

function makeColumns(navigate: (path: string) => void): DataTableColumn<RbacUser>[] {
    return [
        // Everything except Groups takes only the width it needs. Groups goes last
        // and carries no width, so it collects all the slack -- it is the one column
        // whose contents are a variable-length list of labels, and the one that
        // benefits from room to wrap them.
        {
            id: 'username',
            name: 'Username',
            width: 180,
            className: styles.shrink,
            meta: { sort: true, shrink: true },
            template: (user) => (
                <Flex gap="spacing-2" alignItems="center">
                    <Link
                        qa={`user-link-${user.username}`}
                        href={userHref(user.username)}
                        onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                return
                            }
                            event.preventDefault()
                            navigate(userHref(user.username))
                        }}
                    >
                        {user.username}
                    </Link>
                    <ManagedLabel manager={user.manager} />
                </Flex>
            ),
        },
        {
            id: 'first_name',
            name: 'First name',
            width: 160,
            className: styles.shrink,
            template: displayFirstName,
            meta: { sort: true, shrink: true },
        },
        {
            id: 'last_name',
            name: 'Last name',
            width: 160,
            className: styles.shrink,
            template: displayLastName,
            meta: { sort: true, shrink: true },
        },
        {
            id: 'is_active',
            name: 'Status',
            width: 170,
            className: styles.shrink,
            meta: { sort: true, shrink: true },
            template: (user) => (
                <Flex gap="spacing-1" wrap>
                    <Label theme={user.is_active ? 'success' : 'unknown'}>
                        {user.is_active ? 'Active' : 'Inactive'}
                    </Label>
                    <InviteLabel user={user} />
                </Flex>
            ),
        },
        {
            id: 'last_login',
            name: 'Last login',
            width: 175,
            className: styles.shrink,
            template: displayLastLogin,
            meta: { sort: true, shrink: true },
        },
        {
            id: 'groups',
            name: 'Groups',
            template: (user) =>
                user.groups.length > 0 ? (
                    <Flex gap="spacing-1" wrap>
                        {user.groups.map((group) => (
                            <Label key={group.slug} theme="normal" title={group.slug}>
                                {group.name}
                            </Label>
                        ))}
                    </Flex>
                ) : (
                    DASH
                ),
        },
    ]
}

export function RbacUsers() {
    const navigate = useNavigate()
    const user = useCurrentUser()
    const list = useServerList({ table: 'users', fetch: listUsers, defaultSort: 'username', sortKeys: SORT_KEYS })

    const columns = useMemo(() => makeColumns(navigate), [navigate])

    return (
        <Page
            crumbs={[{ text: 'Users', icon: Persons }]}
            loading={list.loading}
            actions={
                canCreateUser(user) ? (
                    <Button view="action" qa="users-new" onClick={() => navigate('/rbac/users/-/new')}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        New user
                    </Button>
                ) : null
            }
        >
            <DataTableCard
                qa="users-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed ? 'Could not load users' : list.search ? 'No users match the filter' : 'No users found'
                }
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by username, name or group…"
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
                    getRowId={(user) => user.username}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
        </Page>
    )
}
