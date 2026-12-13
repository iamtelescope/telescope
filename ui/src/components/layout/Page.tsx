import { createContext, use, useCallback, useEffect, useId, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useNavigate } from 'react-router-dom'
import { ActionBar } from '@gravity-ui/navigation'
import { Breadcrumbs, Icon, Loader } from '@gravity-ui/uikit'
import type { IconData } from '@gravity-ui/uikit'

import { useDocumentTitle } from '@/app/useDocumentTitle'
import styles from './Page.module.css'

/**
 * Lets any region inside a Page say it is loading, so the ONE loading signal
 * this app has -- the spinner after the breadcrumbs -- covers regions that
 * fetch on their own after the page itself has arrived. The access control tab
 * is the case that needs it: the page is long since loaded, the panel is not.
 *
 * Keyed by id rather than counted, so a double-register or an unmount mid-flight
 * cannot leave the spinner stuck on.
 */
const PageLoadingContext = createContext<((id: string, busy: boolean) => void) | null>(null)

/** Report this region's loading state to the Page above it. */
export function usePageLoading(busy: boolean) {
    const id = useId()
    const register = use(PageLoadingContext)
    useEffect(() => {
        register?.(id, busy)
        return () => register?.(id, false)
    }, [id, busy, register])
}

/**
 * The action bar's right-hand slot, offered to descendants that own the state
 * their controls need.
 *
 * The `actions` prop covers pages that can build their controls at the top; the
 * explorer cannot -- its buttons read query state, saved views and a filters
 * toggle that all live several levels down. A portal puts them in the bar
 * without lifting any of that: the React tree is unchanged, so every handler,
 * context and piece of state keeps working exactly where it is.
 */
const PageActionsContext = createContext<HTMLElement | null>(null)

/**
 * Renders its children into the page's action bar.
 *
 * Falls back to rendering in place when there is no Page above -- a component
 * that uses this should still work when it is not on a page.
 */
export function PageActions({ children }: { children: ReactNode }) {
    const slot = use(PageActionsContext)
    return slot ? createPortal(children, slot) : <>{children}</>
}

export interface Crumb {
    text: string
    /** Omit on the last crumb -- the current page is not a link. */
    href?: string
    icon?: IconData
    /**
     * Rendered in place of `icon` when the mark is not a Gravity icon -- the
     * datasource logos are PNGs, so they cannot go through `Icon`. Sized to
     * match the 14px icons rather than left to its own default.
     */
    iconNode?: ReactNode
    /**
     * Rendered in place of `text`, for a crumb that is also a control -- the
     * explorer's source picker. `text` is still required and still what the
     * document title uses.
     *
     * Safe to make interactive: a crumb without an href renders as a <span>,
     * so nothing here ends up nested inside a link or a button.
     */
    node?: ReactNode
}

interface PageProps {
    /** Trail shown at the left of the action bar. The last entry is the current page. */
    crumbs: Crumb[]
    /**
     * Spins a loader right after the trail while the page's data is in flight.
     *
     * It lives here rather than over the content because the trail is the one
     * part of the page that is on screen from the first frame -- so the signal
     * does not move, and the content below is free to be a skeleton of the
     * shape that is coming rather than a second thing announcing the wait.
     */
    loading?: boolean
    /**
     * Where the loader sits.
     *
     * 'end' (default) puts it after a COMPLETE trail, separated by space only --
     * a list page knows its own name, it is just waiting for rows.
     *
     * 'crumb' renders it as the trailing crumb, separator and all, because on a
     * detail page it stands in for the name that has not arrived yet.
     */
    loadingAs?: 'end' | 'crumb'
    /** Controls pulled to the right of the action bar. */
    actions?: ReactNode
    /** Overrides the browser tab title; defaults to the crumb trail. */
    title?: string
    /**
     * Tab strip rendered flush beneath the action bar, OUTSIDE the padded
     * content, so its underline continues the bar's rule rather than floating
     * 16px below it.
     */
    tabs?: ReactNode
    children?: ReactNode
}

// Every page is framed the same way: a full-bleed ActionBar carrying the
// breadcrumb trail and the page's primary actions, then padded content.
export function Page({ crumbs, loading, loadingAs = 'end', actions, title, tabs, children }: PageProps) {
    const navigate = useNavigate()

    // A callback ref rather than useRef: the portal needs a render to run once
    // the node exists, and only state gives it one.
    const [actionsSlot, setActionsSlot] = useState<HTMLElement | null>(null)

    const [busyRegions, setBusyRegions] = useState<ReadonlySet<string>>(() => new Set())
    const register = useCallback((id: string, busy: boolean) => {
        setBusyRegions((prev) => {
            if (busy === prev.has(id)) {
                return prev
            }
            const next = new Set(prev)
            if (busy) {
                next.add(id)
            } else {
                next.delete(id)
            }
            return next
        })
    }, [])

    const anyLoading = Boolean(loading) || busyRegions.size > 0
    // 'crumb' only stands in for a name the page does not have yet. A region
    // loading under a page that already knows its name goes after the trail.
    const placement = loading && loadingAs === 'crumb' ? 'crumb' : 'end'

    // The deepest crumb is the current page, so it doubles as the tab title
    // unless a page overrides it (e.g. to include a record name).
    useDocumentTitle(title ?? crumbs.map((crumb) => crumb.text).join(' · '))

    return (
        <div className={styles.page}>
            {/* The qa is for the documentation shots, which photograph the bar
                together with the controls beneath it -- its own class is
                CSS-modules hashed and cannot be selected on. */}
            <ActionBar aria-label={crumbs[crumbs.length - 1]?.text} qa="page-action-bar">
                <ActionBar.Section type="primary">
                    {/* left-grow: Breadcrumbs measures its container and collapses
                        items into a "..." popup when it thinks there is no room.
                        A non-growing group gives it almost no width, so the trail
                        collapses even when the bar is nearly empty. */}
                    <ActionBar.Group pull="left-grow">
                        <ActionBar.Item className={styles.crumbsItem}>
                            <Breadcrumbs
                                className={styles.crumbs}
                                // Inside the trail, so it lands immediately after
                                // the last crumb. As a sibling of Breadcrumbs it
                                // was pushed to the far right instead: .crumbs is
                                // width:100% (it has to be, or the trail measures
                                // itself as narrow and permanently collapses).
                                endContent={
                                    anyLoading && placement === 'end' ? (
                                        <Loader size="s" className={styles.crumbsLoader} />
                                    ) : undefined
                                }
                            >
                                {crumbs.map((crumb) => (
                                    <Breadcrumbs.Item
                                        key={crumb.text}
                                        href={crumb.href}
                                        onClick={
                                            crumb.href
                                                ? (event) => {
                                                      event.preventDefault()
                                                      navigate(crumb.href as string)
                                                  }
                                                : undefined
                                        }
                                    >
                                        <span className={styles.crumb}>
                                            {crumb.node ?? (
                                                <>
                                                    {crumb.iconNode ??
                                                        (crumb.icon && <Icon data={crumb.icon} size={14} />)}
                                                    {crumb.text}
                                                </>
                                            )}
                                        </span>
                                    </Breadcrumbs.Item>
                                ))}
                                {anyLoading && placement === 'crumb' && (
                                    <Breadcrumbs.Item key="loading">
                                        <Loader size="s" />
                                    </Breadcrumbs.Item>
                                )}
                            </Breadcrumbs>
                        </ActionBar.Item>
                    </ActionBar.Group>
                    <ActionBar.Group pull="right">
                        {/* One item, not one each: ActionBar puts 8px before every
                            item after the first, so an empty slot of its own left
                            that much dead space at the right edge of every page. */}
                        <ActionBar.Item>
                            <div className={styles.actions}>
                                {actions}
                                <div ref={setActionsSlot} className={styles.actionsSlot} />
                            </div>
                        </ActionBar.Item>
                    </ActionBar.Group>
                </ActionBar.Section>
            </ActionBar>
            {tabs && <div className={styles.tabs}>{tabs}</div>}
            <div className={styles.content}>
                <PageLoadingContext value={register}>
                    <PageActionsContext value={actionsSlot}>{children}</PageActionsContext>
                </PageLoadingContext>
            </div>
        </div>
    )
}
