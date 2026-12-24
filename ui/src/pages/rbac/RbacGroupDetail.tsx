import { useCallback, useMemo, useRef, useState, type MouseEvent } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
    Button,
    DefinitionList,
    Flex,
    Icon,
    Label,
    Link,
    Select,
    Skeleton,
    Tab,
    TabList,
    TabProvider,
    Text,
    TextInput,
} from '@gravity-ui/uikit'
import { CircleInfo, ClockArrowRotateLeft, Magnifier, Pencil, PersonsLock, Plus, TrashBin } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { ListParams } from '@/api/listing'
import { HistoryPanel, HistoryPanelSkeleton } from '@/audit/HistoryPanel'

import {
    addGroupUsers,
    deleteGroup,
    getGroup,
    grantGroupRole,
    listGroupMembers,
    listUsers,
    removeGroupUsers,
    revokeGroupRole,
    type RbacGroup,
    type RbacGroupMember,
    type RbacUser,
    userHref,
} from '@/api/rbac'
import { canDeleteGroup, canEditGroup, canGrantGlobalRole, canManageGroupMembers, canReadUsers } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { listGrantableRoles, type GrantableRole } from '@/api/roles'
import { RoleNameLabel, RoleOptionLabel } from '@/components/rbac/AccessControl'
import { Timestamp } from '@/components/common/Timestamp'
import { ProviderLabel } from '@/components/rbac/ProviderLabel'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { useBatchReport, useResponseToast } from '@/app/useResponseToast'
import { oneByOne } from '@/api/batch'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { TablePagination } from '@/components/common/TablePagination'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { EmptyState, emptyReason } from '@/components/common/EmptyState'
import { Page } from '@/components/layout/Page'
import { OrphanWarning } from '@/components/rbac/OrphanWarning'
import { PermissionLabels } from '@/components/rbac/PermissionLabels'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { Section, SectionSkeleton } from '@/components/layout/Section'
import { optionText } from '@/components/form/optionText'
import { unmanageGlobalRole, unmanageGroup } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import type { Unmanage } from '@/components/common/Unmanage'
import { managedColumn } from '@/components/common/ManagedLabel'
import styles from './RbacGroupDetail.module.css'

/** The member columns marked `sort: true` -- what the members endpoint orders by. */
const MEMBER_SORT_KEYS = ['username', 'first_name', 'last_name', 'is_active', 'last_login'] as const

const DASH = '—'

/** A granted role, with the permissions joined in from the roles list. */
interface RoleRow {
    slug: string
    name: string
    permissions: string[]
    manager?: string
}
const makeRoleColumns = (unmanage?: (role: string) => Unmanage): DataTableColumn<RoleRow>[] => [
    {
        id: 'name',
        name: 'Role',
        template: (role) => <RoleNameLabel name={role.name} slug={role.slug} />,
    },
    managedColumn((role) => role.manager, { what: 'role binding', of: (role) => unmanage?.(role.slug) }),
    {
        id: 'permissions',
        name: 'Permissions',
        template: (role) => <PermissionLabels permissions={role.permissions} />,
    },
]

const makeMemberColumns = (
    navigate: (path: string) => void,
    showProvider: boolean,
): DataTableColumn<RbacGroupMember>[] => [
    {
        id: 'username',
        name: 'Username',
        meta: { sort: true },
        template: (u) => (
            <Link
                qa={`user-link-${u.username}`}
                href={userHref(u.username)}
                onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                        return
                    }
                    event.preventDefault()
                    navigate(userHref(u.username))
                }}
            >
                {u.username}
            </Link>
        ),
    },
    { id: 'first_name', name: 'First name', meta: { sort: true }, template: (u) => u.first_name || DASH },
    { id: 'last_name', name: 'Last name', meta: { sort: true }, template: (u) => u.last_name || DASH },
    {
        id: 'is_active',
        name: 'Status',
        meta: { sort: true },
        template: (u) => (
            <Label theme={u.is_active ? 'success' : 'unknown'}>{u.is_active ? 'Active' : 'Inactive'}</Label>
        ),
    },
    ...(showProvider
        ? [
              {
                  id: 'provider',
                  name: 'Provider',
                  template: (u: RbacGroupMember) => <ProviderLabel provider={u.provider} login={u.provider_login} />,
              },
          ]
        : []),
    {
        id: 'last_login',
        name: 'Last login',
        meta: { sort: true },
        template: (u) => (u.last_login ? <Timestamp value={u.last_login} relative /> : DASH),
    },
]

type GroupTab = 'overview' | 'history'

function GroupTabs({ tab, onUpdate }: { tab: GroupTab; onUpdate?: (next: string) => void }) {
    return (
        <TabProvider value={tab} onUpdate={onUpdate}>
            <TabList>
                <Tab value="overview" icon={<Icon data={CircleInfo} size={14} />}>
                    Overview
                </Tab>
                <Tab value="history" icon={<Icon data={ClockArrowRotateLeft} size={14} />}>
                    History
                </Tab>
            </TabList>
        </TabProvider>
    )
}

/** A picker and its button, before either can do anything. */
function ControlsSkeleton() {
    return (
        <Flex gap="spacing-2" alignItems="center">
            <Skeleton className={styles.skeletonSelect} />
            <Skeleton className={styles.skeletonButton} />
        </Flex>
    )
}

function displayUser(user: Pick<RbacUser, 'username' | 'first_name' | 'last_name'>): string {
    const name = [user.first_name, user.last_name].filter(Boolean).join(' ')
    return name ? `${user.username} (${name})` : user.username
}

export function RbacGroupDetail() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const report = useBatchReport()
    const caller = useCurrentUser()
    const mayEdit = canEditGroup(caller)
    const mayDelete = canDeleteGroup(caller)
    const mayGrant = canGrantGlobalRole(caller)
    const mayManageMembers = canManageGroupMembers(caller)
    const mayReadUsers = canReadUsers(caller)
    const { groupSlug: slug = '' } = useParams()
    const [searchParams, setSearchParams] = useSearchParams()
    const tab: GroupTab = searchParams.get('tab') === 'history' ? 'history' : 'overview'
    const historyOpened = useRef(tab === 'history')
    if (tab === 'history') {
        historyOpened.current = true
    }
    const onTab = (next: string) => setSearchParams(next === 'history' ? { tab: next } : {})

    const [group, setGroup] = useState<RbacGroup | null>(null)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)

    // Candidates are found by searching, not picked from every user there is,
    // and the server leaves out who is already a member.
    const userSearch = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listUsers({ q, offset, limit: REMOTE_SEARCH_LIMIT, exclude_group: slug }, signal)
            return r.result && r.data ? r.data : null
        },
        [slug],
        (user) => user.username,
    )

    // Paged on its own endpoint: a group can hold more people than a page.
    // In the component, not the URL -- the page's `?tab=` is the detail's own.
    const fetchMembers = useCallback(
        (params: ListParams, signal: AbortSignal) => listGroupMembers(slug, params, signal),
        [slug],
    )
    const members = useServerList({
        table: 'group-members',
        fetch: fetchMembers,
        defaultSort: 'username',
        sortKeys: MEMBER_SORT_KEYS,
        inUrl: false,
    })
    const [allRoles, setAllRoles] = useState<GrantableRole[]>([])

    const [selectedUser, setSelectedUser] = useState<string[]>([])
    const [selectedRole, setSelectedRole] = useState<string[]>([])
    const [selectedMembers, setSelectedMembers] = useState<string[]>([])
    const [selectedRoles, setSelectedRoles] = useState<string[]>([])

    const [busy, setBusy] = useState(false)
    const [confirmDelete, setConfirmDelete] = useState(false)
    const [confirmRemove, setConfirmRemove] = useState(false)
    const [confirmRevokeRoles, setConfirmRevokeRoles] = useState(false)

    const memberColumns = useMemo(() => makeMemberColumns(navigate, mayReadUsers), [navigate, mayReadUsers])

    const loadGroup = useCallback(
        async (signal?: AbortSignal) => {
            const response = await getGroup(slug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setNotFound(true)
                return
            }
            setGroup(response.data)
        },
        [slug],
    )

    useAbortableEffect(
        (signal) => {
            void loadGroup(signal)
            if (!mayGrant) {
                return
            }
            void listGrantableRoles('global', '', signal).then((r) => {
                if (r.result && r.data) {
                    setAllRoles(r.data)
                }
            })
        },
        [loadGroup, mayGrant],
    )

    // Run a mutation, surface its messages, then refetch rather than patching
    // local state -- the server is the source of truth for membership.
    const run = async (action: () => Promise<Awaited<ReturnType<typeof addGroupUsers>>>, after?: () => void) => {
        setBusy(true)
        const response = await action()
        setBusy(false)
        toast(response)
        if (response.result) {
            after?.()
            await loadGroup()
            members.reload()
            userSearch.reload()
        }
        return response.result
    }

    // The API revokes one role at a time; what was revoked before a stop stays
    // revoked, so the group is read again after any of them.
    const revokeRoles = async () => {
        setBusy(true)
        const batch = await oneByOne(rolesToRevoke, (role) => revokeGroupRole(slug, role))
        setBusy(false)
        report(batch, 'Revoked', 'roles')
        if (batch.done > 0) {
            setSelectedRoles([])
            setConfirmRevokeRoles(false)
            await loadGroup()
        }
    }

    // Pickers exclude what is already applied so neither can fire a no-op.
    const addableUsers = useMemo(() => {
        const rows = userSearch.items
        // The pick stays listed when a new search leaves it out, so it keeps
        // its name rather than turning into a bare id under an armed Add.
        const picked = selectedUser[0] ? userSearch.find(selectedUser[0]) : undefined
        return picked && !rows.some((user) => user.username === picked.username) ? [picked, ...rows] : rows
    }, [userSearch.items, userSearch.find, selectedUser])
    const addableRoles = useMemo(
        () => allRoles.filter((role) => !(group?.roles ?? []).includes(role.slug)),
        [allRoles, group],
    )

    // The group only stores role NAMES, so the permissions are joined in from
    // the roles list the page already loads. A role missing from that list (a
    // failed fetch) still renders, just without its permissions.
    const roleRows = useMemo<RoleRow[]>(
        () =>
            (group?.roles ?? []).map((slug) => {
                const role = allRoles.find((r) => r.slug === slug)
                return {
                    slug,
                    name: role?.name ?? slug,
                    permissions: role?.permissions ?? [],
                    manager: group?.role_managers?.[slug],
                }
            }),
        [group, allRoles],
    )
    const roleColumns = useMemo(
        () =>
            makeRoleColumns((role) => ({
                call: () => unmanageGlobalRole('groups', slug, role),
                done: () => void loadGroup(),
            })),
        [slug, loadGroup],
    )
    const rolesToRevoke = useMemo(
        () => (group?.roles ?? []).filter((role) => selectedRoles.includes(role)),
        [group, selectedRoles],
    )

    const memberRows = members.items

    // Only what is on screen: a selection made on another page must not be
    // removed from under a page that no longer shows it.
    const membersToRemove = useMemo(
        () => memberRows.filter((u) => selectedMembers.includes(u.username)),
        [memberRows, selectedMembers],
    )

    if (loading) {
        // The page it becomes, not an impression of it: the same two columns, the
        // same three cards with their real headings, the real column headers on
        // both tables, and the actions rendered for real but disabled. Only the
        // values are unknown, so only the values are grey.
        return (
            <Page
                crumbs={[{ text: 'Groups', href: '/rbac/groups', icon: PersonsLock }]}
                loading
                loadingAs="crumb"
                tabs={<GroupTabs tab={tab} />}
                actions={
                    <Flex gap="spacing-2">
                        {mayEdit && (
                            <Button view="outlined" disabled>
                                <Button.Icon>
                                    <Pencil />
                                </Button.Icon>
                                Edit
                            </Button>
                        )}
                        {mayDelete && (
                            <Button view="outlined" disabled>
                                <Button.Icon>
                                    <TrashBin />
                                </Button.Icon>
                                Delete
                            </Button>
                        )}
                    </Flex>
                }
            >
                {tab === 'history' ? (
                    <HistoryPanelSkeleton />
                ) : (
                    <div className={styles.grid}>
                        <Flex direction="column" gap="spacing-2">
                            <SectionSkeleton title="Common" rows={3} />
                            {mayGrant && (
                                <Section title="Granted global roles" controls={<ControlsSkeleton />} flush>
                                    <TableSkeleton columns={roleColumns} rows={3} />
                                </Section>
                            )}
                        </Flex>
                        <Flex direction="column" gap="spacing-2">
                            <Section
                                title="Members"
                                controls={mayManageMembers ? <ControlsSkeleton /> : undefined}
                                flush
                            >
                                <TableSkeleton columns={memberColumns} rows={5} />
                            </Section>
                        </Flex>
                    </div>
                )}
            </Page>
        )
    }

    if (notFound || !group) {
        return (
            <Page crumbs={[{ text: 'Groups', href: '/rbac/groups', icon: PersonsLock }, { text: 'Not found' }]}>
                <EmptyState
                    reason="not-found"
                    size="m"
                    title="Group not found"
                    description="It may have been deleted, or the link may be wrong."
                    actions={[{ text: 'Back to groups', onClick: () => navigate('/rbac/groups') }]}
                />
            </Page>
        )
    }

    return (
        <Page
            crumbs={[{ text: 'Groups', href: '/rbac/groups', icon: PersonsLock }, { text: group.name }]}
            tabs={<GroupTabs tab={tab} onUpdate={onTab} />}
            actions={
                <Flex gap="spacing-2">
                    {mayEdit && (
                        <Button view="outlined" onClick={() => navigate(`/rbac/groups/${slug}/edit`)}>
                            <Button.Icon>
                                <Pencil />
                            </Button.Icon>
                            Edit
                        </Button>
                    )}
                    {mayDelete && (
                        <Button view="outlined" onClick={() => setConfirmDelete(true)}>
                            <Button.Icon>
                                <TrashBin />
                            </Button.Icon>
                            Delete
                        </Button>
                    )}
                </Flex>
            }
        >
            <ManagedAlert
                manager={group.manager}
                what="group"
                unmanage={
                    mayEdit
                        ? { call: () => unmanageGroup(slug), done: () => setGroup({ ...group, manager: undefined }) }
                        : undefined
                }
            />
            <div className={tab === 'overview' ? styles.grid : styles.hidden}>
                <Flex direction="column" gap="spacing-2">
                    <Section title="Common">
                        <DefinitionList responsive>
                            <DefinitionList.Item name="Name">{group.name}</DefinitionList.Item>
                            <DefinitionList.Item name="Slug">{group.slug}</DefinitionList.Item>
                            <DefinitionList.Item name="Members">{group.user_count}</DefinitionList.Item>
                        </DefinitionList>
                    </Section>

                    {mayGrant && (
                        <Section
                            qa="group-global-roles"
                            title="Granted global roles"
                            controls={
                                <Flex gap="spacing-2" alignItems="center" justifyContent="space-between" wrap>
                                    <Flex gap="spacing-2" alignItems="center">
                                        <Select
                                            value={selectedRole}
                                            onUpdate={setSelectedRole}
                                            getOptionText={optionText}
                                            options={addableRoles.map((role) => ({
                                                value: role.slug,
                                                text: role.name,
                                                disabled: !role.allowed,
                                                content: <RoleOptionLabel role={role} />,
                                            }))}
                                            placeholder={addableRoles.length ? 'Select a role…' : 'All roles granted'}
                                            disabled={addableRoles.length === 0 || busy}
                                            filterable
                                            width={280}
                                        />
                                        <Button
                                            view="action"
                                            disabled={selectedRole.length === 0 || busy}
                                            onClick={() =>
                                                void run(
                                                    () => grantGroupRole(slug, selectedRole[0]),
                                                    () => setSelectedRole([]),
                                                )
                                            }
                                        >
                                            <Button.Icon>
                                                <Plus />
                                            </Button.Icon>
                                            Grant
                                        </Button>
                                    </Flex>
                                    <Button
                                        view="outlined"
                                        disabled={selectedRoles.length === 0 || busy}
                                        onClick={() => setConfirmRevokeRoles(true)}
                                    >
                                        <Button.Icon>
                                            <TrashBin />
                                        </Button.Icon>
                                        {selectedRoles.length === 1
                                            ? 'Revoke 1 role'
                                            : `Revoke ${selectedRoles.length || ''} roles`.replace('  ', ' ')}
                                    </Button>
                                </Flex>
                            }
                            flush={roleRows.length > 0}
                        >
                            <>
                                {roleRows.length === 0 ? (
                                    <EmptyState title="No global roles granted to this group" />
                                ) : (
                                    <DataTable
                                        data={roleRows}
                                        columns={roleColumns}
                                        getRowId={(row) => row.slug}
                                        selectedIds={selectedRoles}
                                        onSelectionChange={setSelectedRoles}
                                    />
                                )}
                            </>
                        </Section>
                    )}
                </Flex>

                <Flex direction="column" gap="spacing-2">
                    <Section
                        title="Members"
                        qa="group-members-section"
                        note={
                            group.oidc_managed
                                ? 'An OIDC provider sets who of its users is in this group, at every sign-in: change them at the provider. Other users are added and removed here.'
                                : undefined
                        }
                        controls={
                            mayManageMembers ? (
                                <Flex gap="spacing-2" alignItems="center" justifyContent="space-between" wrap>
                                    <Flex gap="spacing-2" alignItems="center">
                                        <Select
                                            value={selectedUser}
                                            onUpdate={setSelectedUser}
                                            options={userSearch.withMore(
                                                addableUsers.map((user) => ({
                                                    value: user.username,
                                                    content: displayUser(user),
                                                })),
                                            )}
                                            placeholder="Search for a user…"
                                            disabled={busy}
                                            {...userSearch.selectProps}
                                            renderOption={renderWithLoadMore(userSearch)}
                                            width={360}
                                        />
                                        <Button
                                            view="action"
                                            disabled={selectedUser.length === 0 || busy}
                                            onClick={() =>
                                                void run(
                                                    () => addGroupUsers(slug, [selectedUser[0]]),
                                                    () => setSelectedUser([]),
                                                )
                                            }
                                        >
                                            <Button.Icon>
                                                <Plus />
                                            </Button.Icon>
                                            Add
                                        </Button>
                                    </Flex>
                                    <Button
                                        view="outlined"
                                        disabled={membersToRemove.length === 0 || busy}
                                        onClick={() => setConfirmRemove(true)}
                                    >
                                        <Button.Icon>
                                            <TrashBin />
                                        </Button.Icon>
                                        {membersToRemove.length === 1
                                            ? 'Remove 1 member'
                                            : `Remove ${membersToRemove.length || ''} members`.replace('  ', ' ')}
                                    </Button>
                                </Flex>
                            ) : undefined
                        }
                        flush
                    >
                        <>
                            {(members.total > 0 || members.search) && (
                                <div className={styles.filter}>
                                    <TextInput
                                        qa="group-members-filter"
                                        value={members.search}
                                        onUpdate={members.setSearch}
                                        placeholder="Filter by username or name…"
                                        size="s"
                                        hasClear
                                        startContent={<Icon data={Magnifier} size={14} className={styles.filterIcon} />}
                                    />
                                </div>
                            )}
                            {memberRows.length === 0 ? (
                                <EmptyState
                                    reason={emptyReason({ failed: members.failed, filtered: Boolean(members.search) })}
                                    title={
                                        members.failed
                                            ? 'Could not load members'
                                            : members.search
                                              ? 'No members match the filter'
                                              : 'No users in this group'
                                    }
                                />
                            ) : !mayManageMembers ? (
                                <DataTable
                                    data={memberRows}
                                    columns={memberColumns}
                                    getRowId={(user) => user.username}
                                    sortState={members.sortState}
                                    onSortStateChange={members.setSortState}
                                    disableDataSorting
                                />
                            ) : (
                                <DataTable
                                    data={memberRows}
                                    columns={memberColumns}
                                    getRowId={(user) => user.username}
                                    selectedIds={selectedMembers}
                                    onSelectionChange={setSelectedMembers}
                                    sortState={members.sortState}
                                    onSortStateChange={members.setSortState}
                                    disableDataSorting
                                />
                            )}
                            <TablePagination
                                qa="group-members"
                                loading={members.loading}
                                page={members.page}
                                pageSize={members.pageSize}
                                pageSizeOptions={members.pageSizeOptions}
                                total={members.total}
                                onPageChange={members.setPage}
                                onPageSizeChange={members.setPageSize}
                            />
                        </>
                    </Section>
                </Flex>
            </div>
            {historyOpened.current && (
                <div className={tab === 'history' ? undefined : styles.hidden}>
                    <HistoryPanel kind="group" name={group.slug} />
                </div>
            )}

            <ConfirmDialog
                open={confirmDelete}
                caption={`Delete group ${group.name}?`}
                loading={busy}
                onConfirm={() =>
                    void run(() => deleteGroup(slug)).then((ok) => {
                        if (ok) {
                            navigate('/rbac/groups')
                        }
                    })
                }
                onClose={() => setConfirmDelete(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        Members lose any permissions this group granted them. Roles bound to this group are removed.
                        This cannot be undone.
                    </Text>
                    <OrphanWarning open={confirmDelete} change={{ group: slug }} action="delete this group" />
                </Flex>
            </ConfirmDialog>

            <ConfirmDialog
                open={confirmRevokeRoles}
                caption={rolesToRevoke.length === 1 ? 'Revoke 1 role?' : `Revoke ${rolesToRevoke.length} roles?`}
                confirmText="Revoke"
                loading={busy}
                onConfirm={() => void revokeRoles()}
                onClose={() => setConfirmRevokeRoles(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        Members lose any permissions these roles granted them through this group.
                    </Text>
                    <Flex gap="spacing-1" wrap>
                        {rolesToRevoke.map((role) => (
                            <Label key={role} theme="danger">
                                {role}
                            </Label>
                        ))}
                    </Flex>
                </Flex>
            </ConfirmDialog>

            <ConfirmDialog
                open={confirmRemove}
                caption={
                    membersToRemove.length === 1 ? 'Remove 1 member?' : `Remove ${membersToRemove.length} members?`
                }
                confirmText="Remove"
                loading={busy}
                onConfirm={() =>
                    void run(
                        () =>
                            removeGroupUsers(
                                slug,
                                membersToRemove.map((u) => u.username),
                            ),
                        () => {
                            setSelectedMembers([])
                            setConfirmRemove(false)
                        },
                    )
                }
                onClose={() => setConfirmRemove(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        They lose any permissions this group granted them. They are not deleted as users.
                    </Text>
                    <Flex gap="spacing-1" wrap>
                        {membersToRemove.map((user) => (
                            <Label key={user.username} theme="danger">
                                {user.username}
                            </Label>
                        ))}
                    </Flex>
                </Flex>
            </ConfirmDialog>
        </Page>
    )
}
