import { useCallback, useMemo, type MouseEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { Button, Flex, Label, Link, Select } from '@gravity-ui/uikit'
import { FaceRobot, Plus } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { ListParams } from '@/api/listing'
import { listServiceAccounts, type ServiceAccount } from '@/api/serviceAccounts'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { formatDateTime } from '@/app/datetime'
import { useServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import { Page } from '@/components/layout/Page'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what /ui/v1/service-accounts orders by. */
const SORT_KEYS = ['name', 'created', 'last_used'] as const

const DASH = '—'

const SHOW_OPTIONS = [
    { value: 'all', content: 'All accounts' },
    { value: 'mine', content: 'Mine' },
] as const

type Show = (typeof SHOW_OPTIONS)[number]['value']

export const canCreateServiceAccount = (permissions: string[]) => permissions.includes('global_create_service_account')

/** "3 people, 1 group, 1 service account" -- how many own the account, without naming them. */
export function describeOwners(
    account: Pick<ServiceAccount, 'owner_users' | 'owner_groups' | 'owner_accounts'>,
): string {
    const parts = []
    if (account.owner_users > 0) {
        parts.push(account.owner_users === 1 ? '1 person' : `${account.owner_users} people`)
    }
    if (account.owner_groups > 0) {
        parts.push(account.owner_groups === 1 ? '1 group' : `${account.owner_groups} groups`)
    }
    if (account.owner_accounts > 0) {
        parts.push(account.owner_accounts === 1 ? '1 service account' : `${account.owner_accounts} service accounts`)
    }
    return parts.length > 0 ? parts.join(', ') : 'None'
}

export function AccountStatus({ account }: { account: ServiceAccount }) {
    return (
        <Flex gap="spacing-1" wrap>
            <Label theme={account.is_active ? 'success' : 'unknown'}>{account.is_active ? 'Active' : 'Disabled'}</Label>
            {account.has_active_owner === false && <Label theme="warning">No active owner</Label>}
        </Flex>
    )
}

function makeColumns(navigate: (path: string) => void): DataTableColumn<ServiceAccount>[] {
    return [
        {
            id: 'name',
            name: 'Slug',
            width: 200,
            className: styles.shrink,
            meta: { sort: true, shrink: true },
            template: (account) => (
                <Flex gap="spacing-2" alignItems="center">
                    <Link
                        qa={`service-account-link-${account.slug}`}
                        href={`/service-accounts/${account.slug}`}
                        onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                return
                            }
                            event.preventDefault()
                            navigate(`/service-accounts/${account.slug}`)
                        }}
                    >
                        {account.slug}
                    </Link>
                    <ManagedLabel manager={account.manager} />
                </Flex>
            ),
        },
        {
            id: 'status',
            name: 'Status',
            width: 220,
            className: styles.shrink,
            meta: { shrink: true },
            template: (account) => <AccountStatus account={account} />,
        },
        {
            id: 'tokens',
            name: 'Tokens',
            width: 90,
            className: styles.shrink,
            meta: { shrink: true },
            template: (account) => account.token_count,
        },
        {
            id: 'last_used',
            name: 'Last used',
            width: 175,
            className: styles.shrink,
            meta: { sort: true, shrink: true },
            template: (account) => (account.token_last_used_at ? formatDateTime(account.token_last_used_at) : DASH),
        },
        {
            id: 'created',
            name: 'Created',
            width: 175,
            className: styles.shrink,
            meta: { sort: true, shrink: true },
            template: (account) => formatDateTime(account.created_at),
        },
    ]
}

export function ServiceAccounts() {
    const navigate = useNavigate()
    const user = useCurrentUser()
    const [searchParams, setSearchParams] = useSearchParams()
    // Its own URL parameter next to the list's, so the filter survives a reload.
    const show = SHOW_OPTIONS.some((o) => o.value === searchParams.get('show'))
        ? (searchParams.get('show') as Show)
        : 'all'
    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) =>
            listServiceAccounts(
                {
                    ...params,
                    ...(show === 'mine' ? { mine: 'true' as const } : {}),
                },
                signal,
            ),
        [show],
    )
    const setShow = (next: Show) =>
        setSearchParams((current) => {
            const out = new URLSearchParams(current)
            out.delete('page')
            if (next === 'all') {
                out.delete('show')
            } else {
                out.set('show', next)
            }
            return out
        })
    const list = useServerList({
        table: 'service-accounts',
        fetch,
        defaultSort: 'name',
        sortKeys: SORT_KEYS,
    })
    const columns = useMemo(() => makeColumns(navigate), [navigate])

    return (
        <Page
            crumbs={[{ text: 'Service accounts', icon: FaceRobot }]}
            loading={list.loading}
            actions={
                canCreateServiceAccount(user.permissions) ? (
                    <Button view="action" qa="service-accounts-new" onClick={() => navigate('/service-accounts/-/new')}>
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        New service account
                    </Button>
                ) : undefined
            }
        >
            <DataTableCard
                qa="service-accounts-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                filtered={show !== 'all'}
                emptyText={
                    list.failed
                        ? 'Could not load service accounts'
                        : list.search || show !== 'all'
                          ? 'No service accounts match the filter'
                          : 'No service accounts found'
                }
                emptyDescription={
                    list.failed || list.search || show !== 'all' ? undefined : 'Or you may not have access to any.'
                }
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by name or description…"
                filters={
                    <Select
                        qa="service-accounts-show"
                        value={[show]}
                        onUpdate={(value) => setShow(value[0] as Show)}
                        options={SHOW_OPTIONS.map((o) => ({ ...o }))}
                        disabled={list.loading}
                        width={180}
                    />
                }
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
                    getRowId={(account) => account.slug}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
        </Page>
    )
}
