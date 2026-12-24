import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import { useCallback, useMemo, useRef, useState, type MouseEvent } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
    Alert,
    Button,
    DefinitionList,
    Dialog,
    Flex,
    Icon,
    Link,
    Select,
    Tab,
    TabList,
    TabProvider,
    Text,
    TextArea,
} from '@gravity-ui/uikit'
import {
    CircleInfo,
    ClockArrowRotateLeft,
    FaceRobot,
    Key,
    Pencil,
    PersonsLock,
    Plus,
    ShieldKeyhole,
    Speedometer,
    TrashBin,
} from '@gravity-ui/icons'

import type { ListParams } from '@/api/listing'
import type { CreateTokenInput } from '@/api/apitokens'
import {
    canDeleteAccount,
    canEditAccount,
    canGrantAccount,
    canManageTokens,
    createServiceAccountToken,
    deleteServiceAccount,
    deleteServiceAccountTokens,
    getServiceAccount,
    grantServiceAccountRole,
    listServiceAccountGrants,
    listServiceAccountRoleBindings,
    listServiceAccountTokens,
    revokeServiceAccountRole,
    updateServiceAccount,
    type ServiceAccount,
    type ServiceAccountGrant,
} from '@/api/serviceAccounts'
import { canViewHistory } from '@/api/audit'
import { grantServiceAccountGlobalRole, revokeServiceAccountGlobalRole } from '@/api/rbac'
import { listGrantableRoles, type GrantableRole } from '@/api/roles'
import { canGrantGlobalRole } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { Timestamp } from '@/components/common/Timestamp'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { optionText } from '@/components/form/optionText'
import { DataTableCard } from '@/components/common/DataTableCard'
import { EmptyState } from '@/components/common/EmptyState'
import { Page } from '@/components/layout/Page'
import { Section, SectionSkeleton } from '@/components/layout/Section'
import {
    AccessControl,
    AccessControlSkeleton,
    RoleOptionLabel,
    type RoleBindingListParams,
    type Revocation,
    type Subject,
} from '@/components/rbac/AccessControl'
import { OrphanWarning } from '@/components/rbac/OrphanWarning'
import { SubjectLabel } from '@/components/rbac/SubjectLabel'
import { TokensPanel } from '@/components/tokens/TokensPanel'
import { SubjectOverrides, SubjectOverridesSkeleton } from '@/guardrails/SubjectOverrides'
import { HistoryPanel, HistoryPanelSkeleton } from '@/audit/HistoryPanel'
import { unmanageGlobalRole, unmanageRoleBinding, unmanageServiceAccount } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { managedColumn } from '@/components/common/ManagedLabel'
import { AccountStatus, describeOwners } from './ServiceAccounts'
import styles from './ServiceAccountDetail.module.css'

const TABS = ['overview', 'access', 'roles', 'tokens', 'guardrails', 'history'] as const
type TabName = (typeof TABS)[number]

const DASH = '—'

/**
 * The access tab only for those who can grant, as on sources and connections:
 * who holds roles on the account is theirs to see. While the account loads
 * the strip shows every tab, so the one in the URL can be skeletoned.
 */
function TabStrip({
    tab,
    onUpdate,
    showAccess = true,
    showHistory = true,
}: {
    tab: TabName
    onUpdate?: (next: string) => void
    showAccess?: boolean
    showHistory?: boolean
}) {
    return (
        <TabProvider value={tab} onUpdate={onUpdate}>
            <TabList>
                <Tab value="overview" icon={<Icon data={CircleInfo} size={14} />}>
                    Overview
                </Tab>
                {showAccess && (
                    <Tab value="access" icon={<Icon data={ShieldKeyhole} size={14} />}>
                        Access control
                    </Tab>
                )}
                <Tab value="roles" icon={<Icon data={PersonsLock} size={14} />}>
                    Granted roles
                </Tab>
                <Tab value="tokens" icon={<Icon data={Key} size={14} />}>
                    Tokens
                </Tab>
                <Tab value="guardrails" icon={<Icon data={Speedometer} size={14} />}>
                    Guardrails
                </Tab>
                {showHistory && (
                    <Tab value="history" icon={<Icon data={ClockArrowRotateLeft} size={14} />}>
                        History
                    </Tab>
                )}
            </TabList>
        </TabProvider>
    )
}

export function ServiceAccountDetail() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const { accountSlug = '' } = useParams()
    const [searchParams, setSearchParams] = useSearchParams()
    const urlTab = searchParams.get('tab')
    const tab: TabName = TABS.includes(urlTab as TabName) ? (urlTab as TabName) : 'overview'
    const user = useCurrentUser()

    const [account, setAccount] = useState<ServiceAccount | null>(null)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)
    const [busy, setBusy] = useState(false)
    const [confirmDelete, setConfirmDelete] = useState(false)
    const [confirmToggle, setConfirmToggle] = useState(false)
    const [editing, setEditing] = useState(false)
    const [description, setDescription] = useState('')
    const [descriptionError, setDescriptionError] = useState('')

    // Panels that fetch on their own mount on first visit and then stay, so a
    // tab switch never refetches -- see SourceDetail.
    const opened = useRef(new Set<TabName>([tab]))
    opened.current.add(tab)

    useAbortableEffect(
        (signal) => {
            setLoading(true)
            setNotFound(false)
            void getServiceAccount(accountSlug, signal).then((r) => {
                if (r.aborted) {
                    return
                }
                setLoading(false)
                if (!r.result || !r.data) {
                    setNotFound(true)
                    return
                }
                setAccount(r.data)
            })
        },
        [accountSlug],
    )

    const listBindings = useCallback(
        (params: RoleBindingListParams, signal?: AbortSignal) =>
            listServiceAccountRoleBindings(accountSlug, params, signal),
        [accountSlug],
    )
    const grant = useCallback(
        (subject: Subject, role: string) => grantServiceAccountRole(accountSlug, subject, role),
        [accountSlug],
    )
    const revoke = useCallback(
        (subject: Subject, role: string) => revokeServiceAccountRole(accountSlug, subject, role),
        [accountSlug],
    )
    const unmanage = useCallback(
        (subject: Subject, role: string) => unmanageRoleBinding('service-accounts', accountSlug, subject, role),
        [accountSlug],
    )
    const listTokens = useCallback(
        (params: ListParams, signal: AbortSignal) => listServiceAccountTokens(accountSlug, params, signal),
        [accountSlug],
    )
    const createToken = useCallback(
        (input: CreateTokenInput) => createServiceAccountToken(accountSlug, input),
        [accountSlug],
    )
    const removeTokens = useCallback(
        (tokenSlugs: string[]) => deleteServiceAccountTokens(accountSlug, tokenSlugs),
        [accountSlug],
    )
    // Only owners stand behind an account, so only their revocation can strand it.
    const revokeWarning = useCallback(
        (revocations: Revocation[], open: boolean) => {
            const owners = revocations.filter((r) => r.role === 'tlsc-owner').map(({ kind, name }) => ({ kind, name }))
            return owners.length > 0 ? (
                <OrphanWarning open={open} change={{ account: accountSlug, owners }} action="revoke these" />
            ) : null
        },
        [accountSlug],
    )

    const crumbs = [{ text: 'Service accounts', href: '/service-accounts', icon: FaceRobot }]

    if (loading) {
        return (
            <Page
                crumbs={crumbs}
                loading
                loadingAs="crumb"
                tabs={<TabStrip tab={tab} />}
                actions={
                    <Flex gap="spacing-2">
                        <Button view="outlined" disabled>
                            <Button.Icon>
                                <Pencil />
                            </Button.Icon>
                            Edit
                        </Button>
                        <Button view="outlined" disabled>
                            Disable
                        </Button>
                        <Button view="outlined" disabled>
                            <Button.Icon>
                                <TrashBin />
                            </Button.Icon>
                            Delete
                        </Button>
                    </Flex>
                }
            >
                {tab === 'access' ? (
                    <AccessControlSkeleton />
                ) : tab === 'overview' ? (
                    <div className={styles.overview}>
                        <SectionSkeleton title="Common" rows={6} />
                    </div>
                ) : tab === 'guardrails' ? (
                    <SubjectOverridesSkeleton name={accountSlug} />
                ) : tab === 'history' ? (
                    <HistoryPanelSkeleton />
                ) : (
                    <SectionSkeleton title={tab === 'roles' ? 'Granted roles' : 'Tokens'} rows={4} />
                )}
            </Page>
        )
    }

    if (notFound || !account) {
        return (
            <Page crumbs={[...crumbs, { text: 'Not found' }]}>
                <EmptyState
                    reason="not-found"
                    size="m"
                    title="Service account not found"
                    description="It may have been deleted, or the link may be wrong."
                    actions={[{ text: 'Back to service accounts', onClick: () => navigate('/service-accounts') }]}
                />
            </Page>
        )
    }

    // A link to ?tab=access from someone who cannot grant lands on the overview.
    const current: TabName =
        (tab === 'access' && !canGrantAccount(account)) || (tab === 'history' && !canViewHistory(user, account))
            ? 'overview'
            : tab

    const update = async (patch: { description?: string; is_active?: boolean }) => {
        setBusy(true)
        const response = await updateServiceAccount(account.slug, patch)
        setBusy(false)
        if (response.result && !response.validation.result) {
            setDescriptionError(response.validation.fields.description ?? '')
            toast(response, patch.description === undefined ? [] : ['description'])
            return false
        }
        toast(response)
        if (response.result && response.data) {
            setAccount(response.data)
            return true
        }
        return false
    }

    const handleDelete = async () => {
        setBusy(true)
        const response = await deleteServiceAccount(account.slug)
        setBusy(false)
        setConfirmDelete(false)
        toast(response)
        if (response.result) {
            navigate('/service-accounts')
        }
    }

    return (
        <Page
            crumbs={[...crumbs, { text: account.slug }]}
            tabs={
                <TabStrip
                    tab={current}
                    showAccess={canGrantAccount(account)}
                    showHistory={canViewHistory(user, account)}
                    onUpdate={(next) => setSearchParams(next === 'overview' ? {} : { tab: next })}
                />
            }
            actions={
                <Flex gap="spacing-2">
                    {canEditAccount(account) && (
                        <>
                            <Button
                                view="outlined"
                                qa="service-account-edit"
                                onClick={() => {
                                    setDescription(account.description)
                                    setDescriptionError('')
                                    setEditing(true)
                                }}
                            >
                                <Button.Icon>
                                    <Pencil />
                                </Button.Icon>
                                Edit
                            </Button>
                            <Button view="outlined" qa="service-account-toggle" onClick={() => setConfirmToggle(true)}>
                                {account.is_active ? 'Disable' : 'Enable'}
                            </Button>
                        </>
                    )}
                    {canDeleteAccount(account) && (
                        <Button view="outlined" qa="service-account-delete" onClick={() => setConfirmDelete(true)}>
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
                manager={account.manager}
                what="service account"
                unmanage={
                    canEditAccount(account)
                        ? {
                              call: () => unmanageServiceAccount(account.slug),
                              done: () => setAccount({ ...account, manager: undefined }),
                          }
                        : undefined
                }
            />
            <div className={current === 'overview' ? styles.overview : styles.hidden}>
                {account.has_active_owner === false && (
                    <Alert
                        theme="warning"
                        title="No active owner"
                        message="No active person stands behind this account: no owner is an active person, a group with one, or an account that has one. Its tokens keep working; someone should take it over on the Access control tab."
                    />
                )}
                {!account.is_active && (
                    <Alert theme="info" message="This account is disabled: none of its tokens authenticate." />
                )}
                <Section title="Common" qa="service-account-common">
                    <DefinitionList responsive>
                        <DefinitionList.Item name="Slug">{account.slug}</DefinitionList.Item>
                        <DefinitionList.Item name="Description">{account.description || DASH}</DefinitionList.Item>
                        <DefinitionList.Item name="Status">
                            <AccountStatus account={account} />
                        </DefinitionList.Item>
                        <DefinitionList.Item name="Owners">
                            <Flex gap="spacing-2" alignItems="center">
                                {describeOwners(account)}
                                {canGrantAccount(account) && (
                                    <Link
                                        href={`?tab=access`}
                                        qa="service-account-owners-link"
                                        onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                                            event.preventDefault()
                                            setSearchParams({ tab: 'access' })
                                        }}
                                    >
                                        See who
                                    </Link>
                                )}
                            </Flex>
                        </DefinitionList.Item>
                        <DefinitionList.Item name="Tokens">{account.token_count}</DefinitionList.Item>
                        <DefinitionList.Item name="Last used">
                            {account.token_last_used_at ? <Timestamp value={account.token_last_used_at} /> : DASH}
                        </DefinitionList.Item>
                        <DefinitionList.Item name="Created">
                            <Timestamp value={account.created_at} />
                            {account.created_by ? ` by ${account.created_by}` : ''}
                        </DefinitionList.Item>
                    </DefinitionList>
                </Section>
            </div>
            {opened.current.has('access') && canGrantAccount(account) && (
                <div className={current === 'access' ? undefined : styles.hidden}>
                    <AccessControl
                        editable={canGrantAccount(account)}
                        roleKind="service_account"
                        object={account.slug}
                        list={listBindings}
                        grant={grant}
                        revoke={revoke}
                        unmanage={unmanage}
                        revokeWarning={revokeWarning}
                    />
                </div>
            )}
            {opened.current.has('roles') && (
                <div className={current === 'roles' ? undefined : styles.hidden}>
                    <GrantedRoles name={account.slug} navigate={navigate} mayGrantGlobal={canGrantGlobalRole(user)} />
                </div>
            )}
            {opened.current.has('tokens') && (
                <div className={current === 'tokens' ? styles.tokens : styles.hidden}>
                    <TokensPanel
                        table="service-account-tokens"
                        qa="service-account-tokens-table"
                        owner="this service account"
                        editable={canManageTokens(account)}
                        createBlocked={account.is_active ? undefined : 'Enable the account to issue tokens.'}
                        list={listTokens}
                        create={createToken}
                        remove={removeTokens}
                    />
                </div>
            )}

            {opened.current.has('history') && canViewHistory(user, account) && (
                <div className={current === 'history' ? undefined : styles.hidden}>
                    <HistoryPanel kind="service_account" name={account.slug} />
                </div>
            )}

            {opened.current.has('guardrails') && (
                <div className={current === 'guardrails' ? undefined : styles.hidden}>
                    <SubjectOverrides kind="service_account" name={account.slug} />
                </div>
            )}

            <Dialog
                open={editing}
                onOpenChange={(next) => !next && setEditing(false)}
                maxWidth="m"
                fullWidth
                qa="service-account-edit-dialog"
            >
                <Dialog.Header caption={`Edit ${account.slug}`} />
                <Dialog.Body>
                    <Flex direction="column" gap="spacing-2">
                        <Text variant="body-1">Description</Text>
                        <TextArea
                            value={description}
                            onUpdate={setDescription}
                            minRows={3}
                            validationState={descriptionError ? 'invalid' : undefined}
                            errorMessage={descriptionError}
                            autoFocus
                        />
                    </Flex>
                </Dialog.Body>
                <Dialog.Footer
                    loading={busy}
                    textButtonApply="Save"
                    textButtonCancel="Cancel"
                    onClickButtonApply={() =>
                        void update({ description }).then((ok) => {
                            if (ok) {
                                setEditing(false)
                            }
                        })
                    }
                    onClickButtonCancel={() => setEditing(false)}
                />
            </Dialog>

            <ConfirmDialog
                open={confirmToggle}
                caption={account.is_active ? `Disable ${account.slug}?` : `Enable ${account.slug}?`}
                confirmText={account.is_active ? 'Disable' : 'Enable'}
                loading={busy}
                onConfirm={() =>
                    void update({ is_active: !account.is_active }).then((ok) => {
                        if (ok) {
                            setConfirmToggle(false)
                        }
                    })
                }
                onClose={() => setConfirmToggle(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        {account.is_active
                            ? 'Every token of this account stops authenticating immediately, and no new ones can be issued until it is enabled again. Its roles and tokens are kept.'
                            : 'Its tokens that have not expired start authenticating again.'}
                    </Text>
                    {account.is_active && (
                        <OrphanWarning
                            open={confirmToggle}
                            change={{ account: account.slug, disable: true }}
                            action="disable this account"
                        />
                    )}
                </Flex>
            </ConfirmDialog>

            <ConfirmDialog
                open={confirmDelete}
                caption={`Delete service account ${account.slug}?`}
                loading={busy}
                onConfirm={handleDelete}
                onClose={() => setConfirmDelete(false)}
            >
                <Text variant="body-1">
                    Its tokens stop working immediately, and every role it holds goes with it. This cannot be undone.
                </Text>
            </ConfirmDialog>
        </Page>
    )
}

const GRANT_SORT_KEYS = ['kind', 'object', 'role'] as const

const KIND_LABEL: Record<ServiceAccountGrant['kind'], string> = {
    global: 'Global',
    source: 'Source',
    connection: 'Connection',
    group: 'Group',
}

function grantHref(grant: ServiceAccountGrant): string | null {
    switch (grant.kind) {
        case 'source':
            return `/sources/${grant.slug}`
        case 'connection':
            return `/connections/${grant.slug}`
        default:
            return null
    }
}

/**
 * What the account itself holds -- its global roles, roles on sources and
 * connections, and groups. A role on a source or a connection is granted on
 * that object, and a group on the group; a global role has no object of its
 * own, so it is granted and revoked here, by whoever holds grant_global_role.
 */
function GrantedRoles({
    name,
    navigate,
    mayGrantGlobal,
}: {
    name: string
    navigate: (path: string) => void
    mayGrantGlobal: boolean
}) {
    const toast = useResponseToast()
    const [globalRoles, setGlobalRoles] = useState<GrantableRole[]>([])
    const [selectedRole, setSelectedRole] = useState<string[]>([])
    const [revoking, setRevoking] = useState<ServiceAccountGrant | null>(null)
    const [busy, setBusy] = useState(false)

    useAbortableEffect(
        (signal) => {
            if (!mayGrantGlobal) {
                return
            }
            void listGrantableRoles('global', '', signal).then((r) => {
                if (r.result && r.data) {
                    setGlobalRoles(r.data)
                }
            })
        },
        [mayGrantGlobal],
    )

    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listServiceAccountGrants(name, params, signal),
        [name],
    )
    const list = useServerList({
        table: 'service-account-grants',
        fetch,
        defaultSort: 'kind',
        sortKeys: GRANT_SORT_KEYS,
        inUrl: false,
    })

    const columns: DataTableColumn<ServiceAccountGrant>[] = [
        { id: 'kind', name: 'Kind', width: 140, meta: { sort: true }, template: (g) => KIND_LABEL[g.kind] },
        {
            id: 'object',
            name: 'Object',
            meta: { sort: true },
            template: (g) => {
                const href = grantHref(g)
                if (!g.name) {
                    return DASH
                }
                const label = g.kind === 'group' ? <SubjectLabel name={g.slug} title={g.name} /> : g.name
                return href ? (
                    <Link
                        href={href}
                        onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                return
                            }
                            event.preventDefault()
                            navigate(href)
                        }}
                    >
                        {label}
                    </Link>
                ) : (
                    label
                )
            },
        },
        {
            id: 'role',
            name: 'Role',
            meta: { sort: true },
            template: (g) => <span>{g.role || 'member'}</span>,
        },
        managedColumn((g) => g.manager, {
            what: 'role binding',
            of: (g) =>
                mayGrantGlobal && g.kind === 'global'
                    ? { call: () => unmanageGlobalRole('service-accounts', name, g.role), done: list.reload }
                    : undefined,
        }),
        ...(mayGrantGlobal
            ? [
                  {
                      id: 'actions',
                      name: '',
                      width: 110,
                      template: (g: ServiceAccountGrant) =>
                          g.kind === 'global' ? (
                              <Button
                                  view="outlined"
                                  size="s"
                                  disabled={busy}
                                  onClick={() => setRevoking(g)}
                                  qa="service-account-global-role-revoke"
                              >
                                  <Button.Icon>
                                      <TrashBin />
                                  </Button.Icon>
                                  Revoke
                              </Button>
                          ) : null,
                  },
              ]
            : []),
    ]

    const run = async (action: () => ReturnType<typeof grantServiceAccountGlobalRole>) => {
        setBusy(true)
        const response = await action()
        setBusy(false)
        toast(response)
        setSelectedRole([])
        setRevoking(null)
        list.reload()
    }

    const roleOptions = useMemo(
        () =>
            globalRoles.map((role) => ({
                value: role.slug,
                text: role.name,
                disabled: !role.allowed,
                content: <RoleOptionLabel role={role} />,
            })),
        [globalRoles],
    )

    return (
        <>
            <DataTableCard
                qa="service-account-grants-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed
                        ? 'Could not load granted roles'
                        : list.search
                          ? 'No granted roles match the filter'
                          : 'Nothing has been granted to this service account yet'
                }
                emptyDescription={
                    list.failed || list.search
                        ? undefined
                        : mayGrantGlobal
                          ? "Grant a global role here, or a role on a source's or connection's Access control tab."
                          : "Grant it a role on a source's or connection's Access control tab."
                }
                filters={
                    mayGrantGlobal ? (
                        <Flex gap="spacing-2" alignItems="center">
                            <Select
                                qa="service-account-global-role"
                                value={selectedRole}
                                onUpdate={setSelectedRole}
                                getOptionText={optionText}
                                options={roleOptions}
                                placeholder="Global role…"
                                disabled={roleOptions.length === 0 || busy}
                                filterable
                                width={280}
                            />
                            <Button
                                view="action"
                                qa="service-account-global-role-grant"
                                disabled={selectedRole.length === 0 || busy}
                                onClick={() => void run(() => grantServiceAccountGlobalRole(name, selectedRole[0]))}
                            >
                                <Button.Icon>
                                    <Plus />
                                </Button.Icon>
                                Grant global role
                            </Button>
                        </Flex>
                    ) : undefined
                }
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by object or role…"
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
                    getRowId={(g) => `${g.kind}:${g.slug}:${g.name}:${g.role}`}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>
            <ConfirmDialog
                open={revoking !== null}
                caption="Revoke this global role?"
                confirmText="Revoke"
                loading={busy}
                onConfirm={() => {
                    if (revoking) {
                        void run(() => revokeServiceAccountGlobalRole(name, revoking.role))
                    }
                }}
                onClose={() => setRevoking(null)}
            >
                <Text variant="body-1">
                    The service account and its tokens lose what the role {revoking?.role} gives, at once.
                </Text>
            </ConfirmDialog>
        </>
    )
}
