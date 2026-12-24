import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import { useCallback, useMemo, useRef, useState, type MouseEvent } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
    Alert,
    Button,
    ClipboardButton,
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
import {
    ArrowRotateRight,
    CircleInfo,
    ClockArrowRotateLeft,
    Lock,
    LockOpen,
    Persons,
    Plus,
    Speedometer,
    TrashBin,
} from '@gravity-ui/icons'

import {
    addGroupUsers,
    getUser,
    grantUserRole,
    listGroups,
    regenerateUserInvite,
    removeGroupUsers,
    revokeUserRole,
    setUserActive,
    type RbacGroupRef,
    type RbacUser,
} from '@/api/rbac'
import { canEditUser, canGrantGlobalRole, canManageGroupMembers, canResetUser } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { listGrantableRoles, type GrantableRole } from '@/api/roles'
import { effectiveRoles, type EffectiveRole } from '@/api/roleForm'
import { RoleNameLabel, RoleOptionLabel } from '@/components/rbac/AccessControl'
import { SubjectOverrides, SubjectOverridesSkeleton } from '@/guardrails/SubjectOverrides'
import { HistoryPanel, HistoryPanelSkeleton } from '@/audit/HistoryPanel'
import { Timestamp } from '@/components/common/Timestamp'
import { ProviderLabel } from '@/components/rbac/ProviderLabel'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { useBatchReport, useResponseToast } from '@/app/useResponseToast'
import { oneByOne } from '@/api/batch'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { EmptyState } from '@/components/common/EmptyState'
import { Page } from '@/components/layout/Page'
import { OrphanWarning } from '@/components/rbac/OrphanWarning'
import { PermissionLabels } from '@/components/rbac/PermissionLabels'
import { SubjectLabel } from '@/components/rbac/SubjectLabel'
import { Section, SectionSkeleton } from '@/components/layout/Section'
import { optionText } from '@/components/form/optionText'
import { unmanageGlobalRole, unmanageUser } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import type { Unmanage } from '@/components/common/Unmanage'
import { managedColumn } from '@/components/common/ManagedLabel'
import { InviteExpiry, InviteLabel } from './inviteStatus'
import styles from './RbacUserDetail.module.css'

const DASH = '—'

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

function roleLabels(roles: string[]) {
    return roles.length > 0 ? (
        <Flex gap="spacing-1" wrap>
            {roles.map((role) => (
                <Label key={role} theme="normal">
                    {role}
                </Label>
            ))}
        </Flex>
    ) : (
        DASH
    )
}

function makeEffectiveColumns(navigate: (path: string) => void): DataTableColumn<EffectiveRole>[] {
    return [
        { id: 'name', name: 'Role', template: (row) => <RoleNameLabel name={row.name} slug={row.slug} /> },
        {
            id: 'from',
            name: 'Held',
            template: (row) =>
                row.group ? (
                    <Link
                        href={`/rbac/groups/${row.group.slug}`}
                        onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                return
                            }
                            event.preventDefault()
                            navigate(`/rbac/groups/${row.group?.slug}`)
                        }}
                    >
                        through {row.group.name}
                    </Link>
                ) : (
                    'directly'
                ),
        },
    ]
}

function makeGroupColumns(navigate: (path: string) => void): DataTableColumn<RbacGroupRef>[] {
    return [
        {
            id: 'name',
            name: 'Group',
            template: (group) => (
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
                    <SubjectLabel name={group.slug} title={group.name} />
                </Link>
            ),
        },
        { id: 'roles', name: 'Global roles', template: (group) => roleLabels(group.roles) },
    ]
}

type UserTab = 'overview' | 'guardrails' | 'history'

function UserTabs({ tab, onUpdate }: { tab: UserTab; onUpdate?: (next: string) => void }) {
    return (
        <TabProvider value={tab} onUpdate={onUpdate}>
            <TabList>
                <Tab value="overview" icon={<Icon data={CircleInfo} size={14} />}>
                    Overview
                </Tab>
                <Tab value="guardrails" icon={<Icon data={Speedometer} size={14} />}>
                    Guardrails
                </Tab>
                <Tab value="history" icon={<Icon data={ClockArrowRotateLeft} size={14} />}>
                    History
                </Tab>
            </TabList>
        </TabProvider>
    )
}

function ControlsSkeleton() {
    return (
        <Flex gap="spacing-2" alignItems="center">
            <Skeleton className={styles.skeletonSelect} />
            <Skeleton className={styles.skeletonButton} />
        </Flex>
    )
}

function displayName(user: RbacUser): string {
    return [user.first_name, user.last_name].filter(Boolean).join(' ') || DASH
}

export function RbacUserDetail() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const report = useBatchReport()
    const caller = useCurrentUser()
    const mayReset = canResetUser(caller)
    const mayEdit = canEditUser(caller)
    const mayGrant = canGrantGlobalRole(caller)
    const mayManageMembers = canManageGroupMembers(caller)
    const { userId } = useParams()
    const username = userId ?? ''
    const [searchParams, setSearchParams] = useSearchParams()
    const urlTab = searchParams.get('tab')
    const tab: UserTab = urlTab === 'guardrails' || urlTab === 'history' ? urlTab : 'overview'
    // The limits tab fetches on first visit and then stays mounted, hidden.
    const guardrailsOpened = useRef(tab === 'guardrails')
    if (tab === 'guardrails') {
        guardrailsOpened.current = true
    }
    const historyOpened = useRef(tab === 'history')
    if (tab === 'history') {
        historyOpened.current = true
    }

    const [user, setUser] = useState<RbacUser | null>(null)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)
    const [busy, setBusy] = useState(false)

    const [confirmSetActive, setConfirmSetActive] = useState(false)
    const [confirmRegenerate, setConfirmRegenerate] = useState(false)
    const [newInviteCode, setNewInviteCode] = useState('')

    const [allRoles, setAllRoles] = useState<GrantableRole[]>([])
    const [selectedRole, setSelectedRole] = useState<string[]>([])
    const [selectedRoles, setSelectedRoles] = useState<string[]>([])
    const [confirmRevokeRoles, setConfirmRevokeRoles] = useState(false)

    // Groups are found by searching, not picked from every group there is.
    const groupSearch = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listGroups({ q, offset, limit: REMOTE_SEARCH_LIMIT }, signal)
            return r.result && r.data ? r.data : null
        },
        [],
        (group) => group.slug,
    )
    const [selectedGroup, setSelectedGroup] = useState<string[]>([])
    const [selectedGroups, setSelectedGroups] = useState<string[]>([])
    const [confirmRemoveGroups, setConfirmRemoveGroups] = useState(false)

    const groupColumns = useMemo(() => makeGroupColumns(navigate), [navigate])

    const loadUser = useCallback(
        async (signal?: AbortSignal) => {
            const response = await getUser(username, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setNotFound(true)
                return
            }
            setUser(response.data)
        },
        [username],
    )

    useAbortableEffect(
        (signal) => {
            void loadUser(signal)
            if (!mayGrant) {
                return
            }
            void listGrantableRoles('global', '', signal).then((r) => {
                if (r.result && r.data) {
                    setAllRoles(r.data)
                }
            })
        },
        [loadUser, mayGrant],
    )

    const isSelf = caller.username === username

    const addableRoles = useMemo(
        () => allRoles.filter((role) => !(user?.roles ?? []).includes(role.slug)),
        [allRoles, user],
    )
    const roleRows = useMemo<RoleRow[]>(
        () =>
            (user?.roles ?? []).map((slug) => {
                const role = allRoles.find((r) => r.slug === slug)
                return {
                    slug,
                    name: role?.name ?? slug,
                    permissions: role?.permissions ?? [],
                    manager: user?.role_managers?.[slug],
                }
            }),
        [user, allRoles],
    )
    const effectiveRows = useMemo(
        () => effectiveRoles(user, (slug) => allRoles.find((r) => r.slug === slug)?.name ?? slug),
        [user, allRoles],
    )
    const effectiveColumns = useMemo(() => makeEffectiveColumns(navigate), [navigate])
    const roleColumns = useMemo(
        () =>
            makeRoleColumns((role) => ({
                call: () => unmanageGlobalRole('users', username, role),
                done: () => void loadUser(),
            })),
        [username, loadUser],
    )
    const rolesToRevoke = useMemo(
        () => (user?.roles ?? []).filter((role) => selectedRoles.includes(role)),
        [user, selectedRoles],
    )

    const memberGroupSlugs = useMemo(() => new Set((user?.groups ?? []).map((group) => group.slug)), [user])
    const addableGroups = useMemo(() => {
        const rows = groupSearch.items.filter((group) => !memberGroupSlugs.has(group.slug))
        // The pick stays listed when a new search leaves it out, so it keeps
        // its name rather than turning into a bare slug under an armed Add.
        const picked = selectedGroup[0] ? groupSearch.find(selectedGroup[0]) : undefined
        return picked && !rows.some((group) => group.slug === picked.slug) ? [picked, ...rows] : rows
    }, [groupSearch.items, groupSearch.find, memberGroupSlugs, selectedGroup])
    const groupsToLeave = useMemo(
        () => (user?.groups ?? []).filter((group) => selectedGroups.includes(group.slug)),
        [user, selectedGroups],
    )

    const run = async (action: () => ReturnType<typeof grantUserRole>, after?: () => void) => {
        setBusy(true)
        const response = await action()
        setBusy(false)
        toast(response)
        if (response.result) {
            after?.()
            await loadUser()
        }
    }

    // The API changes one at a time; what was changed before a stop stays
    // changed, so the user is read again after any of them.
    const runBatch = async <T,>(
        items: readonly T[],
        call: (item: T) => ReturnType<typeof grantUserRole>,
        verb: string,
        noun: string,
        after: () => void,
    ) => {
        setBusy(true)
        const batch = await oneByOne(items, call)
        setBusy(false)
        report(batch, verb, noun)
        if (batch.done > 0) {
            after()
            await loadUser()
        }
    }

    const leaveGroups = () =>
        runBatch(
            groupsToLeave,
            (group) => removeGroupUsers(group.slug, [username]),
            'Removed from',
            'groups',
            () => {
                setSelectedGroups([])
                setConfirmRemoveGroups(false)
            },
        )

    const revokeRoles = () =>
        runBatch(
            rolesToRevoke,
            (role) => revokeUserRole(username, role),
            'Revoked',
            'roles',
            () => {
                setSelectedRoles([])
                setConfirmRevokeRoles(false)
            },
        )

    const handleToggleActive = async () => {
        if (!user) {
            return
        }
        setBusy(true)
        const response = await setUserActive(username, !user.is_active)
        setBusy(false)
        setConfirmSetActive(false)
        toast(response)
        if (response.result) {
            await loadUser()
        }
    }

    const handleRegenerateInvite = async () => {
        setBusy(true)
        const response = await regenerateUserInvite(username)
        setBusy(false)
        setConfirmRegenerate(false)
        toast(response)
        if (response.result && response.data) {
            setNewInviteCode(response.data.invite_code)
            await loadUser()
        }
    }

    if (loading) {
        return (
            <Page
                crumbs={[{ text: 'Users', href: '/rbac/users', icon: Persons }]}
                loading
                loadingAs="crumb"
                tabs={<UserTabs tab={tab} />}
                actions={
                    <Flex gap="spacing-2">
                        {mayReset && (
                            <Button view="outlined" disabled>
                                <Button.Icon>
                                    <ArrowRotateRight />
                                </Button.Icon>
                                Regenerate invite
                            </Button>
                        )}
                        {mayEdit && (
                            <Button view="outlined" disabled>
                                <Button.Icon>
                                    <Lock />
                                </Button.Icon>
                                Deactivate
                            </Button>
                        )}
                    </Flex>
                }
            >
                {tab === 'guardrails' ? (
                    <SubjectOverridesSkeleton name={username} />
                ) : tab === 'history' ? (
                    <HistoryPanelSkeleton />
                ) : (
                    <div className={styles.grid}>
                        <Flex direction="column" gap="spacing-2">
                            <SectionSkeleton title="Common" rows={6} />
                            {mayGrant && (
                                <Section
                                    title="Granted global roles"
                                    note="Bound to this user directly. Roles they get through groups are shown under Groups."
                                    controls={<ControlsSkeleton />}
                                    flush
                                >
                                    <TableSkeleton columns={roleColumns} rows={2} />
                                </Section>
                            )}
                            {mayGrant && (
                                <Section title="Effective global roles" flush>
                                    <TableSkeleton columns={effectiveColumns} rows={2} />
                                </Section>
                            )}
                        </Flex>
                        <Flex direction="column" gap="spacing-2">
                            <Section
                                title="Groups"
                                controls={mayManageMembers ? <ControlsSkeleton /> : undefined}
                                flush
                            >
                                <TableSkeleton columns={groupColumns} rows={2} />
                            </Section>
                        </Flex>
                    </div>
                )}
            </Page>
        )
    }

    if (notFound || !user) {
        return (
            <Page crumbs={[{ text: 'Users', href: '/rbac/users', icon: Persons }, { text: 'Not found' }]}>
                <EmptyState
                    reason="not-found"
                    size="m"
                    title="User not found"
                    description="It may have been deleted, or the link may be wrong."
                    actions={[{ text: 'Back to users', onClick: () => navigate('/rbac/users') }]}
                />
            </Page>
        )
    }

    const canRegenerateInvite = mayReset && user.provider === 'local'

    return (
        <Page
            crumbs={[{ text: 'Users', href: '/rbac/users', icon: Persons }, { text: user.username }]}
            tabs={<UserTabs tab={tab} onUpdate={(next) => setSearchParams(next === 'overview' ? {} : { tab: next })} />}
            actions={
                <Flex gap="spacing-2">
                    {canRegenerateInvite && (
                        <Button view="outlined" disabled={isSelf || busy} onClick={() => setConfirmRegenerate(true)}>
                            <Button.Icon>
                                <ArrowRotateRight />
                            </Button.Icon>
                            Regenerate invite
                        </Button>
                    )}
                    {mayEdit && (
                        <Button view="outlined" disabled={isSelf || busy} onClick={() => setConfirmSetActive(true)}>
                            <Button.Icon>{user.is_active ? <Lock /> : <LockOpen />}</Button.Icon>
                            {user.is_active ? 'Deactivate' : 'Activate'}
                        </Button>
                    )}
                </Flex>
            }
        >
            <ManagedAlert
                manager={user.manager}
                what="user"
                unmanage={
                    mayEdit
                        ? { call: () => unmanageUser(username), done: () => setUser({ ...user, manager: undefined }) }
                        : undefined
                }
            />
            <div className={tab === 'overview' ? styles.grid : styles.hidden}>
                <Flex direction="column" gap="spacing-2">
                    {newInviteCode && (
                        <Section title="New invite code">
                            <Flex direction="column" gap="spacing-3">
                                <Text variant="body-1">
                                    Give this to <b>{user.username}</b> out of band (chat, in person) — not by email,
                                    and never as a link.
                                </Text>
                                <Alert
                                    theme="warning"
                                    message="Copy this code now — it is stored hashed and cannot be shown again. It's entered in the password field on the login page and walks them to setting their own password, which nobody else ever sees."
                                />
                                <Flex gap="spacing-2" alignItems="center">
                                    <TextInput value={newInviteCode} readOnly />
                                    <ClipboardButton text={newInviteCode} size="l" />
                                </Flex>
                                <Flex justifyContent="flex-end">
                                    <Button view="outlined" onClick={() => setNewInviteCode('')}>
                                        Dismiss
                                    </Button>
                                </Flex>
                            </Flex>
                        </Section>
                    )}

                    <Section title="Common">
                        <DefinitionList responsive>
                            <DefinitionList.Item name="Username">{user.username}</DefinitionList.Item>
                            <DefinitionList.Item name="Name">{displayName(user)}</DefinitionList.Item>
                            <DefinitionList.Item name="Provider">
                                <ProviderLabel provider={user.provider} login={user.provider_login} />
                            </DefinitionList.Item>
                            <DefinitionList.Item name="Status">
                                <Flex gap="spacing-2" alignItems="center">
                                    <Label theme={user.is_active ? 'success' : 'unknown'}>
                                        {user.is_active ? 'Active' : 'Inactive'}
                                    </Label>
                                    <InviteLabel user={user} />
                                </Flex>
                            </DefinitionList.Item>
                            {user.pending && !!user.invite_expires_at && (
                                <DefinitionList.Item name="Invite">
                                    <InviteExpiry at={user.invite_expires_at} expired={user.invite_expired} />
                                </DefinitionList.Item>
                            )}
                            <DefinitionList.Item name="Last login">
                                {user.last_login ? <Timestamp value={user.last_login} relative /> : DASH}
                            </DefinitionList.Item>
                        </DefinitionList>
                    </Section>

                    {mayGrant && (
                        <Section
                            qa="user-global-roles"
                            title="Granted global roles"
                            note="Bound to this user directly. Roles they get through groups are shown under Groups."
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
                                                    () => grantUserRole(username, selectedRole[0]),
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
                            {roleRows.length === 0 ? (
                                <EmptyState title="No global roles granted to this user" />
                            ) : (
                                <DataTable
                                    data={roleRows}
                                    columns={roleColumns}
                                    getRowId={(row) => row.slug}
                                    selectedIds={selectedRoles}
                                    onSelectionChange={setSelectedRoles}
                                />
                            )}
                        </Section>
                    )}
                    {mayGrant && (
                        <Section
                            title="Effective global roles"
                            note="Every global role the user holds, directly or through a group."
                            flush={effectiveRows.length > 0}
                            qa="user-effective-roles"
                        >
                            {effectiveRows.length === 0 ? (
                                <EmptyState title="The user holds no global role" />
                            ) : (
                                <DataTable data={effectiveRows} columns={effectiveColumns} getRowId={(row) => row.id} />
                            )}
                        </Section>
                    )}
                </Flex>

                <Flex direction="column" gap="spacing-2">
                    <Section
                        qa="user-groups"
                        title="Groups"
                        controls={
                            mayManageMembers ? (
                                <Flex gap="spacing-2" alignItems="center" justifyContent="space-between" wrap>
                                    <Flex gap="spacing-2" alignItems="center">
                                        <Select
                                            value={selectedGroup}
                                            onUpdate={setSelectedGroup}
                                            getOptionText={optionText}
                                            options={groupSearch.withMore(
                                                addableGroups.map((group) => ({
                                                    value: group.slug,
                                                    text: `${group.name} ${group.slug}`,
                                                    content: <SubjectLabel name={group.slug} title={group.name} />,
                                                })),
                                            )}
                                            placeholder="Search for a group…"
                                            disabled={busy}
                                            {...groupSearch.selectProps}
                                            renderOption={renderWithLoadMore(groupSearch)}
                                            width={280}
                                        />
                                        <Button
                                            view="action"
                                            disabled={selectedGroup.length === 0 || busy}
                                            onClick={() =>
                                                void run(
                                                    () => addGroupUsers(selectedGroup[0], [username]),
                                                    () => setSelectedGroup([]),
                                                )
                                            }
                                        >
                                            <Button.Icon>
                                                <Plus />
                                            </Button.Icon>
                                            Add to group
                                        </Button>
                                    </Flex>
                                    <Button
                                        view="outlined"
                                        disabled={selectedGroups.length === 0 || busy}
                                        onClick={() => setConfirmRemoveGroups(true)}
                                    >
                                        <Button.Icon>
                                            <TrashBin />
                                        </Button.Icon>
                                        {selectedGroups.length === 1
                                            ? 'Remove from 1 group'
                                            : `Remove from ${selectedGroups.length || ''} groups`.replace('  ', ' ')}
                                    </Button>
                                </Flex>
                            ) : undefined
                        }
                        flush={user.groups.length > 0}
                    >
                        {user.groups.length === 0 ? (
                            <EmptyState title="Not a member of any group" />
                        ) : !mayManageMembers ? (
                            <DataTable data={user.groups} columns={groupColumns} getRowId={(group) => group.slug} />
                        ) : (
                            <DataTable
                                data={user.groups}
                                columns={groupColumns}
                                getRowId={(group) => group.slug}
                                selectedIds={selectedGroups}
                                onSelectionChange={setSelectedGroups}
                            />
                        )}
                    </Section>
                </Flex>
            </div>
            {historyOpened.current && (
                <div className={tab === 'history' ? undefined : styles.hidden}>
                    <HistoryPanel kind="user" name={user.username} />
                </div>
            )}
            {guardrailsOpened.current && (
                <div className={tab === 'guardrails' ? undefined : styles.hidden}>
                    <SubjectOverrides kind="user" name={user.username} />
                </div>
            )}

            <ConfirmDialog
                open={confirmRemoveGroups}
                caption={
                    groupsToLeave.length === 1
                        ? `Remove ${user.username} from 1 group?`
                        : `Remove ${user.username} from ${groupsToLeave.length} groups?`
                }
                confirmText="Remove"
                loading={busy}
                onConfirm={() => void leaveGroups()}
                onClose={() => setConfirmRemoveGroups(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        {user.username} loses any permissions these groups granted them. The groups themselves are not
                        changed otherwise.
                    </Text>
                    <Flex gap="spacing-1" wrap>
                        {groupsToLeave.map((group) => (
                            <Label key={group.slug} theme="danger">
                                {group.name}
                            </Label>
                        ))}
                    </Flex>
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
                        {user.username} loses the permissions these roles granted directly. Roles they hold through a
                        group are not affected.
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
                open={confirmSetActive}
                caption={user.is_active ? `Deactivate ${user.username}?` : `Activate ${user.username}?`}
                confirmText={user.is_active ? 'Deactivate' : 'Activate'}
                loading={busy}
                onConfirm={() => void handleToggleActive()}
                onClose={() => setConfirmSetActive(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        {user.is_active
                            ? 'Their current session, if any, stops working immediately, and they can no longer log in.'
                            : 'They can log in again.'}
                    </Text>
                    {user.is_active && (
                        <OrphanWarning
                            open={confirmSetActive}
                            change={{ user: user.username }}
                            action="deactivate this user"
                        />
                    )}
                </Flex>
            </ConfirmDialog>

            <ConfirmDialog
                open={confirmRegenerate}
                caption={`Regenerate invite code for ${user.username}?`}
                confirmText="Regenerate"
                loading={busy}
                onConfirm={() => void handleRegenerateInvite()}
                onClose={() => setConfirmRegenerate(false)}
            >
                <Text variant="body-1">
                    Their current password (if any) stops working immediately, they are signed out everywhere, and their
                    API tokens are revoked. A fresh one-time code is issued for them to set a new password.
                </Text>
            </ConfirmDialog>
        </Page>
    )
}
