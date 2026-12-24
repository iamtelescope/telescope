import { useCallback, useState } from 'react'
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { Button, Flex, Text } from '@gravity-ui/uikit'
import { FileText } from '@gravity-ui/icons'

import { getSavedView, type SavedView } from '@/api/savedViews'
import { canUseSource, getSource, listSources, type Source } from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { AccessDenied } from '@/components/common/AccessDenied'
import { Page } from '@/components/layout/Page'
import { Explorer } from '@/explorer/Explorer'
import type { Page as ListPage } from '@/api/listing'
import { CRUMB_SWITCHER_LIMIT, CrumbSwitcher, type CrumbItem } from '@/components/common/CrumbSwitcher'
import { ExplorerLoader } from '@/explorer/ExplorerLoader'
import type { ViewChangeHandler } from '@/explorer/SavedViews'
import { SourceCrumb } from '@/explorer/SourceMenu'

async function loadUsableSources(
    search: string,
    offset: number,
    signal: AbortSignal,
): Promise<ListPage<CrumbItem> | null> {
    const response = await listSources(
        { q: search, offset, limit: CRUMB_SWITCHER_LIMIT, access: 'use', type: 'logs' },
        signal,
    )
    if (!response.result || !response.data) {
        return null
    }
    return {
        items: response.data.items.map((row) => ({ slug: row.slug, name: row.name, kind: row.kind })),
        total: response.data.total,
    }
}

export function SourceExplore() {
    const navigate = useNavigate()
    const { sourceSlug } = useParams()
    const [searchParams] = useSearchParams()
    const viewSlug = searchParams.get('view')

    const [source, setSource] = useState<Source | null>(null)
    /*
     * The source picked in the switcher, held until its own fetch lands.
     *
     * `source` still holds the PREVIOUS one for the length of that fetch -- the
     * route param changes but the component stays mounted -- so without this the
     * crumb went on naming the source you just navigated away from, and picking
     * one looked like it had done nothing at all.
     */
    const [pending, setPending] = useState<CrumbItem | null>(null)
    const [savedView, setSavedView] = useState<SavedView | null>(null)
    const [loading, setLoading] = useState(true)

    // Set by onViewChange below, so the explorer can tell a view the reader just
    // applied from one it is simply opening at.
    const { state: locationState } = useLocation()
    const viewApplied = (locationState as { viewApplied?: boolean } | null)?.viewApplied === true

    /**
     * Source and view are fetched together and the explorer waits for both:
     * the view seeds the initial controls, so mounting before it lands would
     * show the source defaults and then yank them out from under the reader.
     *
     * A view that fails to load is not fatal — the explorer opens on defaults
     * rather than refusing to open at all.
     */
    useAbortableEffect(
        (signal) => {
            if (!sourceSlug) {
                return
            }
            setLoading(true)

            void Promise.all([
                getSource(sourceSlug, signal),
                viewSlug ? getSavedView(sourceSlug, viewSlug, signal) : Promise.resolve(null),
            ]).then(([sourceResponse, viewResponse]) => {
                if (sourceResponse.aborted) {
                    return
                }
                setLoading(false)
                setSource(sourceResponse.result ? (sourceResponse.data ?? null) : null)
                setSavedView(
                    viewResponse && !viewResponse.aborted && viewResponse.result ? (viewResponse.data ?? null) : null,
                )
            })
        },
        [sourceSlug, viewSlug],
    )

    /**
     * Applying a view replaces the whole explorer state, so it goes through the
     * URL and remounts rather than being patched in: the controls hold their
     * own seeded copy, and reconciling a half-edited one against an incoming
     * view has no sensible answer.
     */
    const onViewChange = useCallback<ViewChangeHandler>(
        (view, options) => {
            if (options?.inPlace) {
                setSavedView(view)
                return
            }
            navigate(
                view
                    ? `/explore/logs/${sourceSlug}?view=${encodeURIComponent(view.slug)}`
                    : `/explore/logs/${sourceSlug}`,
                // Rides on the history entry rather than the URL: it describes
                // how the reader got here, not what they are looking at, and a
                // shared link should open the view normally.
                { state: { viewApplied: options?.applied === true } },
            )
        },
        [navigate, sourceSlug],
    )

    // Exploring is its own activity, not a detail view of the source config —
    // so the trail is Explore / <source>, and the parent is the Logs list this
    // page is actually reached from rather than the Sources admin list.
    // Whichever of the two actually describes the source the URL names: the
    // loaded one once it has caught up, the pending pick until then.
    const crumbSource: CrumbItem | null =
        source && source.slug === sourceSlug ? source : pending && pending.slug === sourceSlug ? pending : null

    const crumbs = [
        { text: 'Logs', href: '/explore/logs', icon: FileText },
        {
            text: crumbSource?.name ?? sourceSlug ?? '…',
            node: crumbSource ? (
                <SourceCrumb source={source && source.slug === sourceSlug ? source : null}>
                    <CrumbSwitcher
                        current={crumbSource}
                        // Only sources this reader can query: `use` is what the
                        // explorer needs, and the Logs list filters the same way.
                        // A source they can merely read would 403 on arrival.
                        load={loadUsableSources}
                        disabled={loading}
                        filterPlaceholder="Search sources…"
                        onSelect={(next) => {
                            setPending(next)
                            navigate(`/explore/logs/${next.slug}`)
                        }}
                    />
                </SourceCrumb>
            ) : undefined,
        },
    ]

    if (loading) {
        return (
            <Page crumbs={crumbs} loading>
                <ExplorerLoader />
            </Page>
        )
    }

    if (!source) {
        return (
            <Page crumbs={crumbs}>
                <Flex direction="column" gap="spacing-3" alignItems="flex-start">
                    <Text variant="body-2">Source not found.</Text>
                    <Button view="outlined" onClick={() => navigate('/sources')}>
                        Back to sources
                    </Button>
                </Flex>
            </Page>
        )
    }

    // The entry points to this page are gated, but the URL is shareable and the
    // route is reachable directly. Without `use` every request the explorer
    // makes would 403, so it says so once instead of failing on each execute.
    if (!canUseSource(source)) {
        return (
            <Page crumbs={crumbs}>
                <AccessDenied message="You don't have permission to query this source." />
            </Page>
        )
    }

    if (source.type === 'generic') {
        return (
            <Page crumbs={crumbs}>
                <Flex direction="column" gap="spacing-3" alignItems="flex-start" qa="explore-not-logs">
                    <Text variant="body-2">
                        This is a generic source: it gives values to the scope of other sources and has no logs to
                        explore.
                    </Text>
                    <Button view="outlined" onClick={() => navigate(`/sources/${source.slug}`)}>
                        Open the source
                    </Button>
                </Flex>
            </Page>
        )
    }

    return (
        <Page crumbs={crumbs}>
            {/* Keyed on the view so switching one re-seeds the controls. */}
            <Explorer
                key={savedView?.slug ?? 'default'}
                source={source}
                savedView={savedView}
                onViewChange={onViewChange}
                viewApplied={viewApplied}
            />
        </Page>
    )
}
