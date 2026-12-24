import { useCallback, useMemo, useState, type ReactNode } from 'react'
import { Flex, Icon, Select, Text, TextInput } from '@gravity-ui/uikit'
import { Magnifier, Plus, TrashBin } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { oneByOne } from '@/api/batch'
import type { SubjectKind } from '@/api/connections'
import type { UIResponse } from '@/api/http'
import type { ListParams, Page as ListPage } from '@/api/listing'
import { listSimpleGroups, listSimpleUsers, roleName } from '@/api/rbac'
import { grantableReason } from '@/api/roleForm'
import { listGrantableRoles, type GrantableRole, type RoleKind } from '@/api/roles'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { useBatchReport, useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { EmptyState, emptyReason } from '@/components/common/EmptyState'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { MANAGED_COLUMN, managedColumn } from '@/components/common/ManagedLabel'
import { SubmitButton } from '@/components/common/SubmitButton'
import { TablePagination } from '@/components/common/TablePagination'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { usePageLoading } from '@/components/layout/Page'
import { Section } from '@/components/layout/Section'
import { SubjectLabel } from '@/components/rbac/SubjectLabel'
import { optionText } from '@/components/form/optionText'
import styles from './AccessControl.module.css'

export type { SubjectKind }

export interface Subject {
    kind: SubjectKind
    name: string
}

/** The shape every role-binding endpoint answers with: one (subject, role) pair. */
export interface BindingLike {
    role: string
    user: { username: string } | null
    group: { slug: string; name: string } | null
    manager?: string
}

/** What a picker offers: `name` is what a grant sends, `title` a group's display name. */
interface SubjectOption {
    name: string
    title?: string
}

/**
 * One row per BINDING, not per subject.
 *
 * The API grants and revokes a (subject, role) pair, so a row that IS one pair
 * makes a selected row mean exactly one call -- the same shape the group page's
 * roles table has. Grouping by subject reads tidier, but then a selected row
 * stands for an unknown number of revocations.
 */
interface BindingRow {
    id: string
    name: string
    title?: string
    role: string
    manager?: string
}

const rowId = (name: string, role: string) => `${name} :: ${role}`

interface SubjectConfig {
    title: string
    label: string
    emptyText: string
    /** The page-size memory key -- see useServerList's `table`. */
    table: string
    /** Said under the heading, when the kind needs explaining. */
    note?: string
    search: (q: string, offset: number, signal: AbortSignal) => Promise<ListPage<SubjectOption> | null>
}

async function searchUsers(kind: 'user' | 'service_account', q: string, offset: number, signal: AbortSignal) {
    const r = await listSimpleUsers({ q, offset, limit: REMOTE_SEARCH_LIMIT, kind }, signal)
    return r.result && r.data ? { items: r.data.items.map((u) => ({ name: u.username })), total: r.data.total } : null
}

const SUBJECTS: Record<SubjectKind, SubjectConfig> = {
    user: {
        title: 'User role bindings',
        label: 'User',
        emptyText: 'No user role bindings',
        table: 'role-bindings-user',
        search: (q, offset, signal) => searchUsers('user', q, offset, signal),
    },
    service_account: {
        title: 'Service account role bindings',
        label: 'Service account',
        emptyText: 'No service account role bindings',
        table: 'role-bindings-service-account',
        note: 'A role granted to a service account reaches everyone who owns it.',
        search: (q, offset, signal) => searchUsers('service_account', q, offset, signal),
    },
    group: {
        title: 'Group role bindings',
        label: 'Group',
        emptyText: 'No group role bindings',
        table: 'role-bindings-group',
        search: async (q, offset, signal) => {
            const r = await listSimpleGroups({ q, offset, limit: REMOTE_SEARCH_LIMIT }, signal)
            return r.result && r.data
                ? { items: r.data.items.map((g) => ({ name: g.slug, title: g.name })), total: r.data.total }
                : null
        },
    },
}

export const ALL_SUBJECTS: SubjectKind[] = ['user', 'service_account', 'group']

/** The server orders the rows; this only reshapes them. */
function bindingRows(bindings: BindingLike[]): BindingRow[] {
    return bindings.flatMap((binding) => {
        const name = binding.user?.username ?? binding.group?.slug
        const title = binding.group?.name
        return name
            ? [{ id: rowId(name, binding.role), name, title, role: binding.role, manager: binding.manager }]
            : []
    })
}

/** The role-binding endpoints' query: one subject kind per request. */
export type RoleBindingListParams = ListParams & { subject: SubjectKind }

/** What the bindings tables order by -- their two columns. */
const BINDING_SORT_KEYS = ['name', 'role'] as const

type Mutation = (subject: Subject, role: string) => Promise<UIResponse<unknown>>

/** A binding about to be revoked, as the revoke confirmation lists it. */
export interface Revocation {
    kind: SubjectKind
    name: string
    role: string
}

interface AccessControlProps {
    /** False renders the bindings read-only, with no grant form or revoke. */
    editable: boolean
    /** The kind of object, which decides its roles. */
    roleKind: RoleKind
    /** The object's slug: the server says which roles the caller may grant on it. */
    object: string
    /** Which subject kinds get a card; every kind by default. */
    subjects?: SubjectKind[]
    /** One page of one subject kind's bindings. */
    list: (params: RoleBindingListParams, signal?: AbortSignal) => Promise<UIResponse<ListPage<BindingLike>>>
    grant: Mutation
    revoke: Mutation
    /** Takes the label of a managing tool off one binding. */
    unmanage: Mutation
    /** Extra content for the revoke confirmation, given what is about to go and whether it is open. */
    revokeWarning?: (revocations: Revocation[], open: boolean) => ReactNode
}

/**
 * Role bindings for one object. Identical for sources, connections and service
 * accounts -- only the endpoints, the role vocabulary and the subject kinds
 * differ, so those are injected.
 *
 * Each subject kind gets a card rather than sharing one grant form behind a
 * kind toggle: the lists are read independently, and a shared form made you
 * flip a control just to see which list you were about to add to.
 */
export function AccessControl({
    editable,
    roleKind,
    object,
    subjects = ALL_SUBJECTS,
    list,
    grant,
    revoke,
    unmanage,
    revokeWarning,
}: AccessControlProps) {
    /*
     * Which mutation is in flight, not just that one is: `busy` disables every
     * control in every card, but only the button that was pressed should show a
     * spinner. Ids are `${kind}:grant` / `${kind}:revoke`.
     */
    const [busyAction, setBusyAction] = useState<string | null>(null)
    const [roles, setRoles] = useState<GrantableRole[]>([])
    useAbortableEffect(
        (signal) => {
            if (!editable) {
                return
            }
            void listGrantableRoles(roleKind, object, signal).then((r) => {
                if (!r.aborted) {
                    setRoles(r.result && r.data ? r.data : [])
                }
            })
        },
        [roleKind, object, editable],
    )

    return (
        <div className={styles.grid}>
            {subjects.map((kind) => (
                <BindingsCard
                    key={kind}
                    kind={kind}
                    config={SUBJECTS[kind]}
                    list={list}
                    roles={roles}
                    editable={editable}
                    busyAction={busyAction}
                    setBusyAction={setBusyAction}
                    grant={grant}
                    revoke={revoke}
                    unmanage={unmanage}
                    revokeWarning={revokeWarning}
                />
            ))}
        </div>
    )
}

/**
 * The cards this panel becomes, with real headings and real column labels.
 *
 * Exported because the detail pages need it too: with `?tab=access` in the URL
 * the chosen tab is known before any fetch returns, so the page can skeleton
 * the panel the reader actually asked for instead of showing an overview
 * skeleton and then swapping.
 */
export function AccessControlSkeleton({ subjects = ALL_SUBJECTS }: { subjects?: SubjectKind[] }) {
    return (
        <div className={styles.grid}>
            {subjects.map((kind) => (
                <Section key={kind} title={SUBJECTS[kind].title} note={SUBJECTS[kind].note} flush>
                    <TableSkeleton columns={skeletonColumns(kind)} rows={4} />
                </Section>
            ))}
        </div>
    )
}

const skeletonColumns = (kind: SubjectKind) => [
    { id: 'name', name: SUBJECTS[kind].label },
    { id: 'role', name: 'Role' },
    MANAGED_COLUMN,
]

interface BindingsCardProps {
    kind: SubjectKind
    config: SubjectConfig
    list: AccessControlProps['list']
    roles: GrantableRole[]
    editable: boolean
    busyAction: string | null
    setBusyAction: (id: string | null) => void
    grant: Mutation
    revoke: Mutation
    unmanage: Mutation
    revokeWarning?: AccessControlProps['revokeWarning']
}

/** One subject kind's bindings: grant on the left of the row, revoke on the right. */
function BindingsCard({
    kind,
    config,
    list,
    roles,
    editable,
    busyAction,
    setBusyAction,
    grant,
    revoke,
    unmanage,
    revokeWarning,
}: BindingsCardProps) {
    const toast = useResponseToast()
    const report = useBatchReport()
    // Each card pages its own list. In the component, not the URL: several
    // lists share this tab, and the page around them owns `?page=`.
    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => list({ ...params, subject: kind }, signal),
        [list, kind],
    )
    const bindings = useServerList({
        table: config.table,
        fetch,
        defaultSort: 'name',
        sortKeys: BINDING_SORT_KEYS,
        inUrl: false,
    })
    // Subjects are picked by searching, not from a full list: there can be
    // more of them than a dropdown should hold.
    const search = useRemoteSearch(config.search, [kind], (option) => option.name)

    const [subject, setSubject] = useState<string[]>([])
    const [role, setRole] = useState<string[]>([])
    const [selected, setSelected] = useState<string[]>([])
    const [confirmRevoke, setConfirmRevoke] = useState(false)
    const busy = busyAction !== null
    const granting = busyAction === `${kind}:grant`
    const revoking = busyAction === `${kind}:revoke`

    // The panel fetches after the page has arrived, so the breadcrumb spinner
    // has to hear about it -- see usePageLoading.
    usePageLoading(bindings.loading || granting || revoking)

    const run = async (id: string, action: () => Promise<UIResponse<unknown>>, after?: () => void) => {
        setBusyAction(id)
        const response = await action()
        setBusyAction(null)
        // A refused grant or revoke comes back as result:true with a failed
        // validation; with no field here to put it on, it is said as an error.
        if (response.result && !response.validation.result) {
            toast(response)
            return
        }
        toast(response)
        if (response.result) {
            after?.()
            bindings.reload()
        }
    }

    // The API revokes one pair at a time; what was revoked before a stop stays
    // revoked, so the list is read again after any of them.
    const revokeSelected = async () => {
        setBusyAction(`${kind}:revoke`)
        const batch = await oneByOne(toRevoke, (row) => revoke({ kind, name: row.name }, row.role))
        setBusyAction(null)
        report(batch, 'Revoked', 'bindings')
        if (batch.done > 0) {
            setSelected([])
            setConfirmRevoke(false)
            bindings.reload()
        }
    }

    const columns: DataTableColumn<BindingRow>[] = [
        {
            id: 'name',
            name: config.label,
            meta: { sort: true },
            template: (row) => <SubjectLabel name={row.name} title={row.title} />,
        },
        {
            id: 'role',
            name: 'Role',
            meta: { sort: true },
            template: (row) => <RoleNameLabel name={roleName(roles, row.role)} slug={row.role} />,
        },
        managedColumn((row) => row.manager, {
            what: 'role binding',
            of: (row) =>
                editable
                    ? { call: () => unmanage({ kind, name: row.name }, row.role), done: bindings.reload }
                    : undefined,
        }),
    ]

    const rows = useMemo(() => bindingRows(bindings.items), [bindings.items])
    // Only what is on screen: a selection made on another page must not be
    // revoked from under a page that no longer shows it.
    const toRevoke = useMemo(() => rows.filter((r) => selected.includes(r.id)), [rows, selected])
    const sorting = {
        sortState: bindings.sortState,
        onSortStateChange: bindings.setSortState,
        disableDataSorting: true,
    }
    const noun = config.label.toLowerCase()

    if (bindings.loading) {
        return (
            <Section title={config.title} note={config.note} flush>
                <TableSkeleton columns={skeletonColumns(kind)} rows={4} />
            </Section>
        )
    }

    return (
        <>
            <Section
                qa={`${kind}-bindings`}
                title={config.title}
                note={config.note}
                flush
                controls={
                    editable ? (
                        <Flex gap="spacing-2" alignItems="center" justifyContent="space-between" wrap>
                            <Flex gap="spacing-2" alignItems="center" wrap>
                                <Select
                                    qa={`${kind}-subject`}
                                    value={subject}
                                    onUpdate={setSubject}
                                    getOptionText={optionText}
                                    options={search.withMore(
                                        search.items.map((option) => ({
                                            value: option.name,
                                            text: option.title ? `${option.title} ${option.name}` : option.name,
                                            content: <SubjectLabel {...option} />,
                                        })),
                                    )}
                                    placeholder={`Select a ${noun}…`}
                                    {...search.selectProps}
                                    renderOption={renderWithLoadMore(search)}
                                    disabled={busy}
                                    width={200}
                                />
                                <Select
                                    qa={`${kind}-role`}
                                    value={role}
                                    onUpdate={setRole}
                                    getOptionText={optionText}
                                    options={roles.map((r) => ({
                                        value: r.slug,
                                        text: r.name,
                                        disabled: !r.allowed,
                                        content: <RoleOptionLabel role={r} />,
                                    }))}
                                    placeholder="Select a role…"
                                    disabled={busy}
                                    width={220}
                                />
                                <SubmitButton
                                    qa={`${kind}-grant`}
                                    view="action"
                                    loading={granting}
                                    icon={<Plus />}
                                    disabled={busy || subject.length === 0 || role.length === 0}
                                    onClick={() =>
                                        void run(
                                            `${kind}:grant`,
                                            () => grant({ kind, name: subject[0] }, role[0]),
                                            () => {
                                                setSubject([])
                                                setRole([])
                                            },
                                        )
                                    }
                                >
                                    Grant
                                </SubmitButton>
                            </Flex>
                            <SubmitButton
                                view="outlined"
                                loading={revoking}
                                icon={<TrashBin />}
                                disabled={busy || toRevoke.length === 0}
                                onClick={() => setConfirmRevoke(true)}
                            >
                                Revoke
                            </SubmitButton>
                        </Flex>
                    ) : undefined
                }
            >
                {(bindings.total > 0 || bindings.search) && (
                    <div className={styles.filter}>
                        <TextInput
                            qa={`${kind}-bindings-filter`}
                            value={bindings.search}
                            onUpdate={bindings.setSearch}
                            placeholder={`Filter by ${noun} or role…`}
                            size="s"
                            hasClear
                            startContent={<Icon data={Magnifier} size={14} className={styles.filterIcon} />}
                        />
                    </div>
                )}
                {rows.length === 0 ? (
                    <EmptyState
                        reason={emptyReason({ failed: bindings.failed, filtered: Boolean(bindings.search) })}
                        title={
                            bindings.failed
                                ? 'Could not load bindings'
                                : bindings.search
                                  ? 'No bindings match the filter'
                                  : config.emptyText
                        }
                    />
                ) : editable ? (
                    <DataTable
                        data={rows}
                        columns={columns}
                        getRowId={(row) => row.id}
                        selectedIds={selected}
                        onSelectionChange={setSelected}
                        {...sorting}
                    />
                ) : (
                    // No selection column when nothing can be revoked: a checkbox
                    // that only ever feeds a disabled button is noise.
                    <DataTable data={rows} columns={columns} getRowId={(row) => row.id} {...sorting} />
                )}
                <TablePagination
                    qa={`${kind}-bindings`}
                    page={bindings.page}
                    pageSize={bindings.pageSize}
                    pageSizeOptions={bindings.pageSizeOptions}
                    total={bindings.total}
                    onPageChange={bindings.setPage}
                    onPageSizeChange={bindings.setPageSize}
                />
            </Section>

            <ConfirmDialog
                open={confirmRevoke}
                caption={toRevoke.length === 1 ? 'Revoke 1 binding?' : `Revoke ${toRevoke.length} bindings?`}
                confirmText="Revoke"
                loading={revoking}
                onConfirm={() => void revokeSelected()}
                onClose={() => setConfirmRevoke(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        They lose any permissions these roles granted them here. Bindings from elsewhere are unaffected.
                    </Text>
                    <Flex direction="column" gap="spacing-1">
                        {toRevoke.map((row) => (
                            <Text key={row.id} variant="body-1" color="secondary">
                                {row.title && row.title !== row.name ? `${row.title} (${row.name})` : row.name} —{' '}
                                {roleName(roles, row.role)}
                            </Text>
                        ))}
                    </Flex>
                    {revokeWarning?.(
                        toRevoke.map((row) => ({ kind, name: row.name, role: row.role })),
                        confirmRevoke,
                    )}
                </Flex>
            </ConfirmDialog>
        </>
    )
}

/** A role in a grant picker: its name, and why it cannot be granted when it cannot. */
export function RoleOptionLabel({ role }: { role: GrantableRole }) {
    const reason = grantableReason(role)
    return (
        <Flex direction="column">
            <RoleNameLabel name={role.name} slug={role.slug} />
            {reason && (
                <Text variant="caption-2" color="secondary">
                    {reason}
                </Text>
            )}
        </Flex>
    )
}

/**
 * A role as people read it: its name, then its slug in grey. The slug is how
 * the API and the audit log name the role, and its `tlsc-` prefix is what tells
 * a built-in role from a custom one.
 */
export function RoleNameLabel({ name, slug }: { name: string; slug: string }) {
    return (
        <Flex gap="spacing-2" alignItems="baseline">
            <span>{name}</span>
            <Text variant="code-1" color="secondary">
                {slug}
            </Text>
        </Flex>
    )
}
