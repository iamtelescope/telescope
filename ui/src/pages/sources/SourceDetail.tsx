import { useCallback, useRef, useState, type MouseEvent } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { Button, Flex, Icon, Link, Tab, TabList, TabProvider, Text } from '@gravity-ui/uikit'
import {
    CircleInfo,
    ClockArrowRotateLeft,
    Cubes3,
    Database,
    HeartPulse,
    Magnifier,
    Pencil,
    Pulse,
    ShieldKeyhole,
    Speedometer,
    TrashBin,
} from '@gravity-ui/icons'

import {
    canDeleteSource,
    canEditSource,
    canManageSourceGuardrails,
    canGrantSource,
    canUseSource,
    deleteSource,
    getSource,
    getSourceMetadataStatus,
    listSources,
    type Source,
} from '@/api/sources'
import { canViewHistory } from '@/api/audit'
import { canViewGuardrailUsage } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useResponseToast } from '@/app/useResponseToast'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import type { Page as ListPage } from '@/api/listing'
import { CRUMB_SWITCHER_LIMIT, CrumbSwitcher, type CrumbItem } from '@/components/common/CrumbSwitcher'
import { EmptyState } from '@/components/common/EmptyState'
import { Page } from '@/components/layout/Page'
import { Section, SectionSkeleton } from '@/components/layout/Section'
import { KindIcon } from '@/pages/connections/KindIcon'
import { GuardrailsPanel, GuardrailsPanelSkeleton } from '@/guardrails/GuardrailsPanel'
import { HistoryPanel, HistoryPanelSkeleton } from '@/audit/HistoryPanel'
import { AccessControlSkeleton } from '@/components/rbac/AccessControl'
import type { MetadataStatus } from '@/api/explorer'
import { CollectedPods, CollectedPodsSkeleton } from './CollectedPods'
import { CollectionContexts, CollectorCounters } from './CollectionTables'
import { MetadataCollection } from './MetadataCollection'
import { useSourceCollection } from './useSourceCollection'
import { StatusPanel, StatusPanelSkeleton } from '@/status/StatusPanel'
import { unmanageSource } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { SourceAccessControl } from './SourceAccessControl'
import { SourceSummary } from './SourceSummary'
import summaryStyles from './SourceSummary.module.css'
import { draftFromSource } from './sourceDraft'
import styles from './SourceDetail.module.css'

const TABS = ['access', 'status', 'collected', 'collector', 'guardrails', 'history'] as const

/** What only a source with background collection has: Kubernetes. */
function CollectionTabs() {
    return (
        <>
            <Tab value="collected" icon={<Icon data={Cubes3} size={14} />}>
                Collected
            </Tab>
            <Tab value="collector" icon={<Icon data={Pulse} size={14} />}>
                Collector
            </Tab>
        </>
    )
}

async function loadSources(search: string, offset: number, signal: AbortSignal): Promise<ListPage<CrumbItem> | null> {
    const response = await listSources({ q: search, offset, limit: CRUMB_SWITCHER_LIMIT }, signal)
    if (!response.result || !response.data) {
        return null
    }
    return {
        items: response.data.items.map((row) => ({ slug: row.slug, name: row.name, kind: row.kind })),
        total: response.data.total,
    }
}

export function SourceDetail() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const { sourceSlug } = useParams()
    const [searchParams, setSearchParams] = useSearchParams()

    // Tab lives in the URL so a link can point straight at one panel -- which
    // for status is the point: "the collector for this source is down" is a
    // thing people send each other.
    const urlTab = searchParams.get('tab')
    const namedTab = TABS.find((name) => name === urlTab) ?? 'overview'
    const user = useCurrentUser()

    const [source, setSource] = useState<Source | null>(null)
    // Null for the kinds with no background collection, and until it lands --
    // `metadataLoaded` is what tells those two apart.
    const [metadata, setMetadata] = useState<MetadataStatus | null>(null)
    const [metadataLoaded, setMetadataLoaded] = useState(false)
    const [metadataGeneration, setMetadataGeneration] = useState(0)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)
    const [confirmOpen, setConfirmOpen] = useState(false)
    // Which kinds are served from metadata gathered in the background. The
    // server is the authority -- it answers null for the others -- but the tabs
    // have to be decided before that answer arrives.
    const hasCollection = source?.kind === 'kubernetes'
    const ofCollection = namedTab === 'collected' || namedTab === 'collector'
    const tab = ofCollection && source && !hasCollection ? 'overview' : namedTab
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
    const collectedOpened = useRef(tab === 'collected')
    if (tab === 'collected') {
        collectedOpened.current = true
    }
    const collectorOpened = useRef(tab === 'collector')
    if (tab === 'collector') {
        collectorOpened.current = true
    }
    const contexts = useSourceCollection(
        sourceSlug ?? '',
        hasCollection && (statusOpened.current || collectorOpened.current),
    )
    // The counts above the table of contexts come from another request: both are
    // asked again, or they would contradict each other.
    const collection = {
        ...contexts,
        reload: () => {
            contexts.reload()
            setMetadataGeneration((n) => n + 1)
        },
    }
    const [deleting, setDeleting] = useState(false)
    // The source picked in the crumb, held until its own fetch lands so the
    // trail can name it right away.
    const [pending, setPending] = useState<CrumbItem | null>(null)

    const load = useCallback(
        async (signal?: AbortSignal) => {
            if (!sourceSlug) {
                return
            }
            // Switching sources re-runs this with the component still mounted,
            // so the previous source is still in state. Without resetting, the
            // page went on showing it -- no skeleton, nothing to say a different
            // source was on its way.
            setLoading(true)
            setNotFound(false)
            setSource(null)
            const response = await getSource(sourceSlug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setNotFound(true)
                return
            }
            setSource(response.data)
        },
        [sourceSlug],
    )

    useAbortableEffect(
        (signal) => {
            void load(signal)
            // Switching sources in the crumb must not show the previous
            // source's collector next to this source's name.
            setMetadata(null)
            setMetadataLoaded(false)
        },
        [load],
    )

    // Its own request rather than part of the source: it describes a background
    // process, so it moves on its own schedule and a failure to read it must
    // not stop the page from rendering.
    useAbortableEffect(
        (signal) => {
            void getSourceMetadataStatus(sourceSlug ?? '', signal).then((r) => {
                if (r.aborted) {
                    return
                }
                setMetadataLoaded(true)
                if (r.result) {
                    setMetadata(r.data ?? null)
                }
            })
        },
        [sourceSlug, metadataGeneration],
    )

    const handleDelete = async () => {
        if (!source) {
            return
        }
        setDeleting(true)
        const response = await deleteSource(source.slug)
        setDeleting(false)
        setConfirmOpen(false)
        toast(response)
        if (response.result) {
            navigate('/sources')
        }
    }

    if (loading) {
        // The whole page minus what the fetch supplies -- see ConnectionDetail.
        return (
            <Page
                crumbs={
                    pending && pending.slug === sourceSlug
                        ? [
                              { text: 'Sources', href: '/sources', icon: Database },
                              {
                                  text: pending.name,
                                  node: (
                                      <CrumbSwitcher
                                          current={pending}
                                          load={loadSources}
                                          disabled
                                          onSelect={() => {}}
                                      />
                                  ),
                              },
                          ]
                        : [{ text: 'Sources', href: '/sources', icon: Database }]
                }
                loading
                // With a pending name the trail is complete, so the loader goes
                // after it; without one it stands in for the name itself.
                loadingAs={pending && pending.slug === sourceSlug ? 'end' : 'crumb'}
                tabs={
                    // Both tabs, with the URL's tab active -- see ConnectionDetail.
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
                            {/* The kind is not known yet, so these two are drawn
                                only when something already says Kubernetes. */}
                            {(ofCollection || pending?.kind === 'kubernetes') && <CollectionTabs />}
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
                                <Magnifier />
                            </Button.Icon>
                            Explore
                        </Button>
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
                <div className={styles.bodyWide}>
                    {tab === 'access' ? (
                        <AccessControlSkeleton />
                    ) : tab === 'status' ? (
                        <StatusPanelSkeleton />
                    ) : tab === 'collected' ? (
                        <CollectedPodsSkeleton />
                    ) : tab === 'collector' ? (
                        <CollectorCounters source={collection} />
                    ) : tab === 'guardrails' ? (
                        <GuardrailsPanelSkeleton />
                    ) : tab === 'history' ? (
                        <HistoryPanelSkeleton />
                    ) : (
                        // Same two columns the loaded summary draws, so the
                        // blocks do not jump sides when it arrives.
                        <div className={`${summaryStyles.layout} ${summaryStyles.split}`}>
                            <div className={summaryStyles.blocks}>
                                <div className={summaryStyles.column}>
                                    <SectionSkeleton title="Common" rows={3} />
                                    <SectionSkeleton title="Settings" rows={3} />
                                </div>
                                <div className={summaryStyles.column}>
                                    <SectionSkeleton title="Target" rows={4} />
                                </div>
                            </div>
                            <SectionSkeleton title="Columns" rows={6} />
                        </div>
                    )}
                </div>
            </Page>
        )
    }

    if (notFound || !source) {
        return (
            <Page crumbs={[{ text: 'Sources', href: '/sources', icon: Database }, { text: 'Not found' }]}>
                <EmptyState
                    reason="not-found"
                    size="m"
                    title="Source not found"
                    description="It may have been deleted, or the link may be wrong."
                    actions={[{ text: 'Back to sources', onClick: () => navigate('/sources') }]}
                />
            </Page>
        )
    }

    const connection = source.connection
    // Without read access to the connection the server leaves it out, so the
    // page says so rather than pretending there is none.
    // gap 1, the same as KindBadge: the logo and the name it belongs to are one
    // label, not two things standing next to each other.
    const connectionNode = connection ? (
        <Flex gap="spacing-1" alignItems="center">
            <KindIcon kind={source.kind} />
            {/* Gravity's Link, not react-router's: the latter is a bare <a>
                with no styling, so it came out browser-default underlined blue.
                Same click handling as the connections list -- let the browser
                have modified clicks, intercept the rest for client routing. */}
            <Link
                href={`/connections/${connection.slug}`}
                onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                        return
                    }
                    event.preventDefault()
                    navigate(`/connections/${connection.slug}`)
                }}
            >
                {connection.name}
            </Link>
        </Flex>
    ) : (
        <Flex gap="spacing-1" alignItems="center">
            <KindIcon kind={source.kind} />
            <Text variant="body-1" color="secondary">
                Not visible to you
            </Text>
        </Flex>
    )

    return (
        <Page
            crumbs={[
                { text: 'Sources', href: '/sources', icon: Database },
                {
                    text: source.name,
                    node: (
                        <CrumbSwitcher
                            current={{ slug: source.slug, name: source.name, kind: source.kind }}
                            // Everything the reader can see: this is the admin
                            // view, so `read` is the bar, not `use`.
                            load={loadSources}
                            filterPlaceholder="Search sources…"
                            onSelect={(next) => {
                                setPending(next)
                                navigate(`/sources/${next.slug}`)
                            }}
                        />
                    ),
                },
            ]}
            tabs={
                <TabProvider
                    value={tab}
                    // Overview is the default, so it clears the param rather
                    // than naming itself; every other tab has to appear in the
                    // URL or clicking it would put the page back on Overview.
                    onUpdate={(next) => setSearchParams(next === 'overview' ? {} : { tab: next })}
                >
                    <TabList>
                        <Tab value="overview" icon={<Icon data={CircleInfo} size={14} />}>
                            Overview
                        </Tab>
                        {canGrantSource(source) && (
                            <Tab value="access" icon={<Icon data={ShieldKeyhole} size={14} />}>
                                Access control
                            </Tab>
                        )}
                        <Tab value="guardrails" icon={<Icon data={Speedometer} size={14} />}>
                            Guardrails
                        </Tab>
                        {/* Only for kinds served from collected metadata; the
                            others have no background process to have a state.
                            Keyed on the kind rather than on the fetched status,
                            so the strip does not gain a tab a moment after the
                            page has drawn. */}
                        {(hasCollection || canEditSource(source)) && (
                            <Tab value="status" icon={<Icon data={HeartPulse} size={14} />}>
                                Status
                            </Tab>
                        )}
                        {hasCollection && <CollectionTabs />}
                        {canViewHistory(user, source) && (
                            <Tab value="history" icon={<Icon data={ClockArrowRotateLeft} size={14} />}>
                                History
                            </Tab>
                        )}
                    </TabList>
                </TabProvider>
            }
            actions={
                <Flex gap="spacing-2">
                    {/* Disabled rather than hidden: this is the primary action
                        on the page, and its absence would read as a bug. The
                        tooltip names the missing grant so the reader knows to
                        ask for it. `read` without `use` is what the viewer and
                        editor roles carry. */}
                    <Button
                        view="outlined"
                        disabled={!canUseSource(source) || source.type === 'generic'}
                        title={
                            !canUseSource(source)
                                ? 'You do not have permission to query this source.'
                                : source.type === 'generic'
                                  ? 'A generic source gives values to the scope of other sources and has no logs to explore.'
                                  : undefined
                        }
                        onClick={() => navigate(`/explore/logs/${source.slug}`)}
                        qa="source-explore"
                    >
                        <Button.Icon>
                            <Magnifier />
                        </Button.Icon>
                        Explore
                    </Button>
                    {canEditSource(source) && (
                        <Button
                            view="outlined"
                            qa="source-edit"
                            onClick={() => navigate(`/sources/${source.slug}/edit`)}
                        >
                            <Button.Icon>
                                <Pencil />
                            </Button.Icon>
                            Edit
                        </Button>
                    )}
                    {canDeleteSource(source) && (
                        <Button view="outlined" qa="source-delete" onClick={() => setConfirmOpen(true)}>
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
                manager={source.manager}
                what="source"
                unmanage={
                    canEditSource(source)
                        ? {
                              call: () => unmanageSource(source.slug),
                              done: () => setSource({ ...source, manager: undefined }),
                          }
                        : undefined
                }
            />
            <div className={styles.bodyWide}>
                {/* Both panels stay mounted once opened, so a tab switch does not
                    refetch the bindings -- see ConnectionDetail. */}
                {accessOpened.current && canGrantSource(source) && (
                    <div className={tab === 'access' ? undefined : styles.hidden}>
                        <SourceAccessControl source={source} />
                    </div>
                )}
                {historyOpened.current && canViewHistory(user, source) && (
                    <div className={tab === 'history' ? undefined : styles.hidden}>
                        <HistoryPanel kind="source" name={source.slug} />
                    </div>
                )}
                {guardrailsOpened.current && (
                    <div className={tab === 'guardrails' ? undefined : styles.hidden}>
                        <GuardrailsPanel
                            kind="source"
                            slug={source.slug}
                            canEdit={canManageSourceGuardrails(source)}
                            canSeeUsage={canViewGuardrailUsage(user)}
                        />
                    </div>
                )}
                {/* The collector of a Kubernetes source is for every reader; what
                    the server holds for the source is for whoever may edit it. */}
                {hasCollection && (
                    <div className={tab === 'status' ? styles.statusFirst : styles.hidden}>
                        {metadata ? (
                            <MetadataCollection status={metadata} lease={collection.status?.lease} />
                        ) : metadataLoaded ? (
                            <Section title="Metadata collection">
                                <Text variant="body-1" color="secondary">
                                    This source is not served from collected metadata.
                                </Text>
                            </Section>
                        ) : (
                            <SectionSkeleton title="Metadata collection" rows={3} />
                        )}
                        <CollectionContexts source={collection} />
                    </div>
                )}
                {hasCollection && collectedOpened.current && (
                    <div className={tab === 'collected' ? undefined : styles.hidden}>
                        <CollectedPods slug={source.slug} />
                    </div>
                )}
                {hasCollection && collectorOpened.current && (
                    <div className={tab === 'collector' ? undefined : styles.hidden}>
                        <CollectorCounters source={collection} />
                    </div>
                )}
                {statusOpened.current && canEditSource(source) && (
                    <div className={tab === 'status' ? undefined : styles.hidden}>
                        <StatusPanel kind="source" slug={source.slug} />
                    </div>
                )}
                <div className={tab === 'overview' ? undefined : styles.hidden}>
                    {/* The same component the wizard's review step renders, so
                        the two presentations cannot drift apart. */}
                    <SourceSummary draft={draftFromSource(source)} connectionNode={connectionNode} split />
                </div>
            </div>

            <ConfirmDialog
                open={confirmOpen}
                caption={`Delete source ${source.name}?`}
                loading={deleting}
                onConfirm={handleDelete}
                onClose={() => setConfirmOpen(false)}
            >
                <Text variant="body-1">This cannot be undone.</Text>
            </ConfirmDialog>
        </Page>
    )
}
