import { useCallback, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { Button, Flex, Icon, Tab, TabList, TabProvider, Text } from '@gravity-ui/uikit'
import {
    CircleInfo,
    ClockArrowRotateLeft,
    HeartPulse,
    Pencil,
    PlugConnection,
    ShieldKeyhole,
    Speedometer,
    TrashBin,
} from '@gravity-ui/icons'

import {
    canDelete,
    canEdit,
    canManageGuardrails,
    canGrant,
    deleteConnection,
    getConnection,
    listConnections,
    type Connection,
} from '@/api/connections'
import { canViewHistory } from '@/api/audit'
import { canViewGuardrailUsage } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { Timestamp } from '@/components/common/Timestamp'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useResponseToast } from '@/app/useResponseToast'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import type { Page as ListPage } from '@/api/listing'
import { CRUMB_SWITCHER_LIMIT, CrumbSwitcher, type CrumbItem } from '@/components/common/CrumbSwitcher'
import { EmptyState } from '@/components/common/EmptyState'
import { Page } from '@/components/layout/Page'
import { SectionSkeleton } from '@/components/layout/Section'
import { ConnectionAccessControl } from './ConnectionAccessControl'
import { AccessControlSkeleton } from '@/components/rbac/AccessControl'
import { GuardrailsPanel, GuardrailsPanelSkeleton } from '@/guardrails/GuardrailsPanel'
import { HistoryPanel, HistoryPanelSkeleton } from '@/audit/HistoryPanel'
import { StatusPanel, StatusPanelSkeleton } from '@/status/StatusPanel'
import { unmanageConnection } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { ConnectionSummary, type SecretState } from './ConnectionSummary'
import { secretsForKind } from './fieldSpecs'
import styles from './ConnectionDetail.module.css'

/** Secrets are write-only: presence is all the detail page can ever know. */
function detailSecretStates(connection: Connection): Record<string, SecretState> {
    const out: Record<string, SecretState> = {}
    for (const { key } of secretsForKind(connection.kind, connection.data)) {
        const entry = connection.secrets?.[key]
        if (entry?.unreadable) {
            out[key] = { theme: 'warning', text: 'unreadable' }
        } else if (entry?.set) {
            out[key] = {
                theme: 'success',
                text: 'configured',
                changedAt: entry.changed_at ? <Timestamp value={entry.changed_at} /> : undefined,
            }
        } else {
            out[key] = { theme: 'unknown', text: 'not set' }
        }
    }
    return out
}

async function loadConnections(
    search: string,
    offset: number,
    signal: AbortSignal,
): Promise<ListPage<CrumbItem> | null> {
    const response = await listConnections({ q: search, offset, limit: CRUMB_SWITCHER_LIMIT }, signal)
    if (!response.result || !response.data) {
        return null
    }
    return {
        items: response.data.items.map((row) => ({ slug: row.slug, name: row.name, kind: row.kind })),
        total: response.data.total,
    }
}

export function ConnectionDetail() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const { connectionSlug } = useParams()
    const [searchParams, setSearchParams] = useSearchParams()
    const slug = connectionSlug ?? ''

    const urlTab = searchParams.get('tab')
    const tab =
        urlTab === 'access' || urlTab === 'guardrails' || urlTab === 'status' || urlTab === 'history'
            ? urlTab
            : 'overview'
    const user = useCurrentUser()

    const [connection, setConnection] = useState<Connection | null>(null)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)
    const [confirmOpen, setConfirmOpen] = useState(false)
    // Latches on first visit to the tab and never clears, which is what keeps
    // the panel mounted across switches.
    const accessOpened = useRef(tab === 'access')
    if (tab === 'access') {
        accessOpened.current = true
    }
    const guardrailsOpened = useRef(tab === 'guardrails')
    if (tab === 'guardrails') {
        guardrailsOpened.current = true
    }
    const historyOpened = useRef(tab === 'history')
    if (tab === 'history') {
        historyOpened.current = true
    }
    const statusOpened = useRef(tab === 'status')
    if (tab === 'status') {
        statusOpened.current = true
    }
    const [deleting, setDeleting] = useState(false)
    // The connection picked in the crumb, held until its own fetch lands so the
    // trail can name it right away.
    const [pending, setPending] = useState<CrumbItem | null>(null)

    const load = useCallback(
        async (signal?: AbortSignal) => {
            // Switching connections re-runs this with the component still
            // mounted, so the previous connection is still in state. Without
            // resetting, the page went on showing it -- no skeleton, nothing to
            // say a different connection was on its way.
            setLoading(true)
            setNotFound(false)
            setConnection(null)
            const response = await getConnection(slug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setNotFound(true)
                return
            }
            setConnection(response.data)
        },
        [slug],
    )

    useAbortableEffect((signal) => void load(signal), [load])

    const handleDelete = async () => {
        setDeleting(true)
        const response = await deleteConnection(slug)
        setDeleting(false)
        setConfirmOpen(false)
        toast(response)
        if (response.result) {
            navigate('/connections')
        }
    }

    if (loading) {
        // The whole page, minus what the fetch has to supply: the chrome is all
        // known up front, so it is rendered for real and disabled rather than
        // replaced by a spinner and then popped in. Only the values are unknown.
        return (
            <Page
                crumbs={
                    pending && pending.slug === slug
                        ? [
                              { text: 'Connections', href: '/connections', icon: PlugConnection },
                              {
                                  text: pending.name,
                                  node: (
                                      <CrumbSwitcher
                                          current={pending}
                                          load={loadConnections}
                                          disabled
                                          onSelect={() => {}}
                                      />
                                  ),
                              },
                          ]
                        : [{ text: 'Connections', href: '/connections', icon: PlugConnection }]
                }
                loading
                // With a pending name the trail is complete, so the loader goes
                // after it; without one it stands in for the name itself.
                loadingAs={pending && pending.slug === slug ? 'end' : 'crumb'}
                tabs={
                    // Both tabs, and the URL's tab is the active one: `?tab=access`
                    // is known before either fetch returns, so skeletoning
                    // Overview and then swapping would be a wait for the wrong
                    // thing. Access control may still vanish for a reader without
                    // the grant permission, which the fetch has not reported yet.
                    <TabProvider value={tab}>
                        <TabList>
                            <Tab value="overview" icon={<Icon data={CircleInfo} size={14} />}>
                                Overview
                            </Tab>
                            <Tab value="access" icon={<Icon data={ShieldKeyhole} size={14} />}>
                                Access control
                            </Tab>
                            <Tab value="guardrails" icon={<Icon data={Speedometer} size={14} />}>
                                Guardrails
                            </Tab>
                            <Tab value="status" icon={<Icon data={HeartPulse} size={14} />}>
                                Status
                            </Tab>
                            <Tab value="history" icon={<Icon data={ClockArrowRotateLeft} size={14} />}>
                                History
                            </Tab>
                        </TabList>
                    </TabProvider>
                }
                actions={
                    <Flex gap="spacing-2">
                        <Button view="outlined" disabled>
                            <Button.Icon>
                                <Pencil />
                            </Button.Icon>
                            Edit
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
                <div className={tab === 'overview' ? styles.body : styles.bodyWide}>
                    {tab === 'access' ? (
                        <AccessControlSkeleton />
                    ) : tab === 'guardrails' ? (
                        <GuardrailsPanelSkeleton />
                    ) : tab === 'status' ? (
                        <StatusPanelSkeleton />
                    ) : tab === 'history' ? (
                        <HistoryPanelSkeleton />
                    ) : (
                        <Flex direction="column" gap="spacing-2">
                            <SectionSkeleton title="Common" rows={4} />
                            <SectionSkeleton title="Target" rows={4} />
                        </Flex>
                    )}
                </div>
            </Page>
        )
    }

    if (notFound || !connection) {
        return (
            <Page crumbs={[{ text: 'Connections', href: '/connections', icon: PlugConnection }, { text: 'Not found' }]}>
                <EmptyState
                    reason="not-found"
                    size="m"
                    title="Connection not found"
                    description="It may have been deleted, or the link may be wrong."
                    actions={[{ text: 'Back to connections', onClick: () => navigate('/connections') }]}
                />
            </Page>
        )
    }

    return (
        <Page
            crumbs={[
                { text: 'Connections', href: '/connections', icon: PlugConnection },
                // The kind's own logo, so the trail says what this connection IS
                // without spending a row of the summary on it -- and a picker
                // for the others, so moving between them costs one click.
                {
                    text: connection.name,
                    node: (
                        <CrumbSwitcher
                            current={{ slug: connection.slug, name: connection.name, kind: connection.kind }}
                            load={loadConnections}
                            filterPlaceholder="Search connections…"
                            onSelect={(next) => {
                                setPending(next)
                                navigate(`/connections/${next.slug}`)
                            }}
                        />
                    ),
                },
            ]}
            tabs={
                <TabProvider value={tab} onUpdate={(next) => setSearchParams(next === 'overview' ? {} : { tab: next })}>
                    <TabList>
                        <Tab value="overview" icon={<Icon data={CircleInfo} size={14} />}>
                            Overview
                        </Tab>
                        {/* Matches SourceDetail: granting is its own permission,
                            and without it the panel can only list bindings it
                            cannot change. */}
                        {canGrant(connection) && (
                            <Tab value="access" icon={<Icon data={ShieldKeyhole} size={14} />}>
                                Access control
                            </Tab>
                        )}
                        <Tab value="guardrails" icon={<Icon data={Speedometer} size={14} />}>
                            Guardrails
                        </Tab>
                        {/* What the server holds for this connection and what the
                            database says about itself: for whoever keeps the
                            connection working, which is what `edit` means. */}
                        {canEdit(connection) && (
                            <Tab value="status" icon={<Icon data={HeartPulse} size={14} />}>
                                Status
                            </Tab>
                        )}
                        {canViewHistory(user, connection) && (
                            <Tab value="history" icon={<Icon data={ClockArrowRotateLeft} size={14} />}>
                                History
                            </Tab>
                        )}
                    </TabList>
                </TabProvider>
            }
            actions={
                <Flex gap="spacing-2">
                    {canEdit(connection) && (
                        <Button
                            view="outlined"
                            qa="connection-edit"
                            onClick={() => navigate(`/connections/${slug}/edit`)}
                        >
                            <Button.Icon>
                                <Pencil />
                            </Button.Icon>
                            Edit
                        </Button>
                    )}
                    {canDelete(connection) && (
                        <Button view="outlined" qa="connection-delete" onClick={() => setConfirmOpen(true)}>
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
                manager={connection.manager}
                what="connection"
                unmanage={
                    canEdit(connection)
                        ? {
                              call: () => unmanageConnection(connection.slug),
                              done: () => setConnection({ ...connection, manager: undefined }),
                          }
                        : undefined
                }
            />
            <div className={tab === 'overview' ? styles.body : styles.bodyWide}>
                {/*
                 * Both panels stay MOUNTED once opened, and the inactive one is
                 * hidden rather than unmounted: access control fetches its own
                 * bindings, and unmounting made every tab switch refetch them.
                 *
                 * Mounted lazily, though -- a reader who never opens the tab
                 * should not pay for the request. `?tab=access` is in the URL, so
                 * the permission decides what renders: hiding the tab alone would
                 * not stop a shared link opening a panel its reader cannot use.
                 */}
                {accessOpened.current && canGrant(connection) && (
                    <div className={tab === 'access' ? undefined : styles.hidden}>
                        <ConnectionAccessControl connection={connection} />
                    </div>
                )}
                {historyOpened.current && canViewHistory(user, connection) && (
                    <div className={tab === 'history' ? undefined : styles.hidden}>
                        <HistoryPanel kind="connection" name={connection.slug} />
                    </div>
                )}
                {statusOpened.current && canEdit(connection) && (
                    <div className={tab === 'status' ? undefined : styles.hidden}>
                        <StatusPanel kind="connection" slug={connection.slug} />
                    </div>
                )}
                {guardrailsOpened.current && (
                    <div className={tab === 'guardrails' ? undefined : styles.hidden}>
                        <GuardrailsPanel
                            kind="connection"
                            slug={connection.slug}
                            canEdit={canManageGuardrails(connection)}
                            canSeeUsage={canViewGuardrailUsage(user)}
                        />
                    </div>
                )}
                <div className={tab === 'overview' ? undefined : styles.hidden}>
                    {/* Same component the wizard's review step renders, so the two
                        presentations cannot drift apart. */}
                    <ConnectionSummary
                        kind={connection.kind}
                        name={connection.name}
                        description={connection.description}
                        data={connection.data}
                        secretStates={detailSecretStates(connection)}
                        secretsNote="Stored write-only — only whether one is set, and when it last changed, can be shown."
                        commonExtras={[
                            { name: 'Slug', value: connection.slug },
                            { name: 'Created', value: <Timestamp value={connection.created_at} /> },
                            { name: 'Updated', value: <Timestamp value={connection.updated_at} /> },
                        ]}
                    />
                </div>
            </div>

            <ConfirmDialog
                open={confirmOpen}
                caption={`Delete connection ${connection.name}?`}
                loading={deleting}
                onConfirm={handleDelete}
                onClose={() => setConfirmOpen(false)}
            >
                {/* The server REFUSES this while any source uses the connection
                    (ErrInUse), so the old copy -- "sources will stop working" --
                    described a cascade that cannot happen. */}
                <Text variant="body-1">
                    Only possible while no source uses this connection; otherwise the delete is refused and nothing
                    changes. Its stored credentials are destroyed and cannot be recovered.
                </Text>
            </ConfirmDialog>
        </Page>
    )
}
