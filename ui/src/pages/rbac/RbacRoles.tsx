import { useMemo, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Flex, Label, Link, Text } from '@gravity-ui/uikit'
import { Key, Plus } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { listRoles, roleHref, type Role } from '@/api/roles'
import { canCreateRole } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import { RoleKindLabel } from '@/components/rbac/RoleKindLabel'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what /ui/v1/rbac/roles orders by. */
const SORT_KEYS = ['name', 'slug', 'type', 'binding_count'] as const

export function PermissionLabels({ permissions, unknown = [] }: { permissions: string[]; unknown?: string[] }) {
    if (permissions.length === 0) {
        return <>—</>
    }
    return (
        <Flex gap="spacing-1" wrap>
            {permissions.map((permission) => (
                <Label key={permission} theme={unknown.includes(permission) ? 'warning' : 'normal'}>
                    {permission}
                </Label>
            ))}
        </Flex>
    )
}

export function RbacRoles() {
    const navigate = useNavigate()
    const user = useCurrentUser()
    const list = useServerList({ table: 'roles', fetch: listRoles, defaultSort: 'type', sortKeys: SORT_KEYS })

    const columns = useMemo<DataTableColumn<Role>[]>(
        () => [
            {
                id: 'name',
                name: 'Name',
                width: 220,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (role) => (
                    <Flex gap="spacing-2" alignItems="center">
                        <Link
                            qa={`role-link-${role.type}-${role.slug}`}
                            href={roleHref(role.type, role.slug)}
                            onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                                if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                    return
                                }
                                event.preventDefault()
                                navigate(roleHref(role.type, role.slug))
                            }}
                        >
                            {role.name}
                        </Link>
                        <ManagedLabel manager={role.manager} />
                    </Flex>
                ),
            },
            {
                id: 'slug',
                name: 'Slug',
                width: 240,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (role) => <Text color="secondary">{role.slug}</Text>,
            },
            {
                id: 'type',
                name: 'Type',
                width: 140,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (role) => <RoleKindLabel kind={role.type} />,
            },
            {
                id: 'origin',
                name: 'Origin',
                width: 110,
                className: styles.shrink,
                meta: { shrink: true },
                template: (role) =>
                    role.builtin ? <Label theme="info">Built-in</Label> : <Label theme="normal">Custom</Label>,
            },
            {
                id: 'permissions',
                name: 'Permissions',
                template: (role) => <PermissionLabels permissions={role.permissions} />,
            },
            {
                id: 'binding_count',
                name: 'Bindings',
                width: 100,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
            },
        ],
        [navigate],
    )

    return (
        <Page
            crumbs={[{ text: 'Roles', icon: Key }]}
            loading={list.loading}
            actions={
                canCreateRole(user) ? (
                    <Button view="action" qa="roles-new" onClick={() => navigate('/rbac/roles/-/new')}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        New role
                    </Button>
                ) : null
            }
        >
            <DataTableCard
                qa="roles-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed ? 'Could not load roles' : list.search ? 'No roles match the filter' : 'No roles found'
                }
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by name or slug…"
                pagination={{
                    page: list.page,
                    pageSize: list.pageSize,
                    pageSizeOptions: list.pageSizeOptions,
                    total: list.total,
                    onPageChange: list.setPage,
                    onPageSizeChange: list.setPageSize,
                }}
            >
                {/* A role is identified by kind AND slug: 'tlsc-owner' exists for
                    sources, connections and service accounts alike. */}
                <DataTable
                    data={list.items}
                    columns={columns}
                    getRowId={(role) => `${role.type}:${role.slug}`}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
        </Page>
    )
}
