import { useEffect, useMemo, useRef } from 'react'
import { Alert, Button, Flex, Loader, Text, TextInput } from '@gravity-ui/uikit'
import { Database, Magnifier, Persons, Person, ListUl, Xmark } from '@gravity-ui/icons'

import { listSavedViews, type SavedView, type SavedViewKind } from '@/api/savedViews'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import type { Source } from '@/api/sources'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import styles from './SavedViewsList.module.css'

const KIND_HEADINGS: Record<SavedViewKind, { title: string; icon: typeof Person }> = {
    user: { title: 'Your views', icon: Person },
    source: { title: 'Source views', icon: Database },
    shared: { title: 'Shared views', icon: Persons },
}

/** Long names and queries are truncated in the row and shown in full on hover. */
function shorten(value: string): string {
    return value.length > 64 ? `${value.slice(0, 61)}…` : value
}

interface SavedViewsListProps {
    source: Source
    /** The view currently applied, highlighted in the list. */
    currentView: SavedView | null
    onSelect: (view: SavedView) => void
    onClose: () => void
}

export function SavedViewsList({ source, currentView, onSelect, onClose }: SavedViewsListProps) {
    // The server pages, searches and orders the views -- your own first, then
    // the source's, then other people's -- so the list only groups what has
    // arrived, and fetches more as it is scrolled.
    const list = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listSavedViews(source.slug, { q, offset, limit: REMOTE_SEARCH_LIMIT }, signal)
            return r.result && r.data ? r.data : null
        },
        [source.slug],
        (view) => view.slug,
    )
    const views = list.items
    const loading = list.loading && list.filter === '' && views.length === 0
    const filter = list.filter
    const filterRef = useRef<HTMLInputElement>(null)
    const endRef = useRef<HTMLDivElement>(null)

    // The end of the list coming into view is the cue for the next page.
    useEffect(() => {
        const end = endRef.current
        if (!end || !list.hasMore) {
            return
        }
        const observer = new IntersectionObserver((entries) => {
            if (entries.some((entry) => entry.isIntersecting)) {
                list.loadMore()
            }
        })
        observer.observe(end)
        return () => observer.disconnect()
    }, [list.hasMore, list.loadMore])

    /**
     * Focus the filter so the drawer can be typed into straight away.
     *
     * NOT React's `autoFocus`: the drawer slides in on a CSS transform, and the
     * browser's default focus behaviour scrolls the focused element into view,
     * which snaps that transform to its end state — the panel appeared
     * instantly instead of sliding. `preventScroll` keeps the focus without the
     * scroll, so the animation survives.
     */
    useEffect(() => {
        filterRef.current?.focus({ preventScroll: true })
    }, [loading])

    const grouped = useMemo(() => {
        const groups: { kind: SavedViewKind; views: SavedView[] }[] = []
        for (const view of views) {
            const last = groups[groups.length - 1]
            if (last?.kind === view.kind) {
                last.views.push(view)
            } else {
                groups.push({ kind: view.kind, views: [view] })
            }
        }
        return groups
    }, [views])

    return (
        <Flex direction="column" className={styles.root} qa="saved-views-list">
            <Flex gap="spacing-2" alignItems="center" className={styles.header}>
                <Text variant="subheader-3">{source.name}</Text>
                <Text variant="subheader-3" color="secondary">
                    saved views
                </Text>

                {/* Pushed to the far right, matching the row drawer and the
                    settings panel. */}
                <Button
                    view="flat"
                    className={styles.close}
                    onClick={onClose}
                    aria-label="Close saved views"
                    qa="saved-views-close"
                >
                    <Button.Icon>
                        <Xmark />
                    </Button.Icon>
                </Button>
            </Flex>

            {loading ? (
                <Flex justifyContent="center" className={styles.state}>
                    <Loader size="m" />
                </Flex>
            ) : list.failed && views.length === 0 ? (
                <div className={styles.state}>
                    <Alert theme="danger" title="Could not load saved views" message="Try reopening the list." />
                </div>
            ) : views.length === 0 && filter === '' ? (
                <div className={styles.state}>
                    <Alert theme="info" message="You don't have any saved views yet." />
                </div>
            ) : (
                <>
                    <div className={styles.filter}>
                        <TextInput
                            value={filter}
                            onUpdate={list.setFilter}
                            placeholder="Filter saved views"
                            hasClear
                            controlRef={filterRef}
                            startContent={<Magnifier className={styles.filterIcon} />}
                            qa="saved-views-filter"
                        />
                    </div>

                    {grouped.length === 0 && !list.loading ? (
                        <div className={styles.state}>
                            <Alert theme="warning" message="No saved views match your filter." />
                        </div>
                    ) : (
                        <div className={styles.scroll}>
                            {grouped.map(({ kind, views: groupViews }) => {
                                const Icon = KIND_HEADINGS[kind].icon
                                return (
                                    <div key={kind}>
                                        <Flex gap="spacing-2" alignItems="center" className={styles.groupHeader}>
                                            <Icon />
                                            <Text variant="subheader-2">{KIND_HEADINGS[kind].title}</Text>
                                        </Flex>
                                        {groupViews.map((view) => (
                                            <button
                                                key={view.slug}
                                                type="button"
                                                className={styles.row}
                                                onClick={() => onSelect(view)}
                                                data-qa={`saved-view-${view.slug}`}
                                            >
                                                <Flex justifyContent="space-between" gap="spacing-2">
                                                    <Text
                                                        variant={
                                                            currentView?.slug === view.slug ? 'subheader-1' : 'body-1'
                                                        }
                                                        color="link"
                                                        title={view.name}
                                                    >
                                                        {shorten(view.name)}
                                                    </Text>
                                                    {kind === 'shared' && view.user && (
                                                        <Text variant="body-1" color="secondary">
                                                            by {view.user.username}
                                                        </Text>
                                                    )}
                                                </Flex>

                                                <ManagedLabel manager={view.manager} />

                                                {view.description && (
                                                    <Text variant="body-1" color="secondary">
                                                        {view.description}
                                                    </Text>
                                                )}

                                                {/* The columns and query the view restores, so it can
                                                    be recognised without applying it. */}
                                                {view.data.columns && (
                                                    <Flex gap="spacing-2" alignItems="center" className={styles.meta}>
                                                        <ListUl />
                                                        <Text
                                                            variant="body-1"
                                                            color="secondary"
                                                            title={view.data.columns}
                                                        >
                                                            {shorten(view.data.columns)}
                                                        </Text>
                                                    </Flex>
                                                )}
                                                {view.data.query && (
                                                    <Flex gap="spacing-2" alignItems="center" className={styles.meta}>
                                                        <Magnifier />
                                                        <Text
                                                            variant="body-1"
                                                            color="secondary"
                                                            title={view.data.query}
                                                        >
                                                            {shorten(view.data.query)}
                                                        </Text>
                                                    </Flex>
                                                )}
                                            </button>
                                        ))}
                                    </div>
                                )
                            })}
                            <div ref={endRef} data-qa="saved-views-end" />
                            {list.loadingMore && (
                                <Flex justifyContent="center" className={styles.state}>
                                    <Loader size="s" />
                                </Flex>
                            )}
                            {list.failed && (
                                <Flex
                                    justifyContent="center"
                                    alignItems="center"
                                    gap="spacing-2"
                                    className={styles.state}
                                    qa="saved-views-more-failed"
                                >
                                    <Text color="danger">Could not load more views.</Text>
                                    <Button view="flat-action" size="s" onClick={list.retryMore} qa="saved-views-retry">
                                        Retry
                                    </Button>
                                </Flex>
                            )}
                        </div>
                    )}
                </>
            )}
        </Flex>
    )
}
