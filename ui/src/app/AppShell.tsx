import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react'
import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { AsideHeader, FooterItem, type AsideHeaderItem } from '@gravity-ui/navigation'
import { Avatar } from '@gravity-ui/uikit'
import {
    Book,
    ClockArrowRotateLeft,
    Database,
    FaceRobot,
    FileText,
    Gear,
    Key,
    LogoGithub,
    Person,
    Persons,
    PersonsLock,
    PlugConnection,
    Speedometer,
} from '@gravity-ui/icons'

import markDark from '@/assets/site-mark-dark.svg'
import markLight from '@/assets/site-mark-light.svg'
import { canViewAuditLog } from '@/api/audit'
import { canOpenGuardrailsPage, canReadGroups, canReadRoles, canReadUsers } from '@/api/types'
import { useAppConfig, useCurrentUser } from './BootstrapProvider'
import { useThemeControl } from './theme'
import { useCompact } from './useCompact'
import { SettingsPanel } from './settings/SettingsPanel'
import { UserPopover } from './UserPopover'
import styles from './AppShell.module.css'

// Prefix match on a segment boundary. A bare startsWith would light up
// Connections for an unroutable /connectionsfoo.
const under = (pathname: string, base: string) => pathname === base || pathname.startsWith(`${base}/`)

// Cmd/Ctrl/Shift/Alt-click and non-primary buttons belong to the browser.
const isModifiedClick = (event: MouseEvent<HTMLElement>) =>
    event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey

const caption = (id: string, text: string): AsideHeaderItem => ({
    id,
    title: text,
    itemWrapper: (_params, _makeItem, opts) => (opts.compact ? <div /> : <div className={styles.caption}>{text}</div>),
})

export function AppShell() {
    const navigate = useNavigate()
    const { pathname } = useLocation()
    const user = useCurrentUser()
    const config = useAppConfig()
    const { compact, setCompact } = useCompact()
    const { theme } = useThemeControl()
    const [settingsOpen, setSettingsOpen] = useState(false)
    const [userOpen, setUserOpen] = useState(false)
    const userItemRef = useRef<HTMLDivElement>(null)

    // The settings panel is portalled to <body> with a JS-computed inline
    // `left`, so it cannot be reached from the aside's own class or variables.
    // Publishing the state on the root element lets one global rule re-anchor
    // it to the narrowed aside — and only while the aside is expanded.
    useEffect(() => {
        document.documentElement.dataset.asideCompact = String(compact)
    }, [compact])

    // Menu entries render as anchors so middle-click and "copy link" behave,
    // but a plain click must stay a client-side transition. Modified clicks are
    // left to the browser so open-in-new-tab keeps working.
    const go = useCallback(
        (path: string) => (_item: AsideHeaderItem, _collapsed: boolean, event: MouseEvent<HTMLElement>) => {
            if (isModifiedClick(event)) {
                return
            }
            event.preventDefault()
            navigate(path)
        },
        [navigate],
    )

    const menuItems = useMemo<AsideHeaderItem[]>(() => {
        const items: AsideHeaderItem[] = [
            caption('caption-explore', 'Explore'),
            {
                id: 'logs',
                qa: 'nav-logs',
                title: 'Logs',
                icon: FileText,
                href: '/explore/logs',
                // Its own signal prefix, so a future /explore/data does not
                // light this one up too.
                current: under(pathname, '/explore/logs'),
                onItemClick: go('/explore/logs'),
            },
            caption('caption-data', 'Data'),
            {
                id: 'connections',
                qa: 'nav-connections',
                title: 'Connections',
                icon: PlugConnection,
                href: '/connections',
                current: under(pathname, '/connections'),
                onItemClick: go('/connections'),
            },
            {
                id: 'sources',
                qa: 'nav-sources',
                title: 'Sources',
                icon: Database,
                href: '/sources',
                current: under(pathname, '/sources'),
                onItemClick: go('/sources'),
            },
            caption('caption-identity', 'Identity & access'),
        ]

        // Service accounts work like sources: everyone gets the item, and the
        // list holds what RBAC lets them read. Users, groups and roles each
        // open with their own read permission.
        if (canReadUsers(user)) {
            items.push({
                id: 'rbac-users',
                title: 'Users',
                icon: Persons,
                href: '/rbac/users',
                current: under(pathname, '/rbac/users'),
                onItemClick: go('/rbac/users'),
                qa: 'nav-users',
            })
        }
        items.push({
            id: 'service-accounts',
            qa: 'nav-service-accounts',
            title: 'Service accounts',
            icon: FaceRobot,
            href: '/service-accounts',
            current: under(pathname, '/service-accounts'),
            onItemClick: go('/service-accounts'),
        })
        if (canReadGroups(user)) {
            items.push({
                id: 'rbac-groups',
                title: 'Groups',
                icon: PersonsLock,
                href: '/rbac/groups',
                current: under(pathname, '/rbac/groups'),
                onItemClick: go('/rbac/groups'),
                qa: 'nav-groups',
            })
        }
        if (canReadRoles(user)) {
            items.push({
                id: 'rbac-roles',
                title: 'Roles',
                icon: Key,
                href: '/rbac/roles',
                current: under(pathname, '/rbac/roles'),
                onItemClick: go('/rbac/roles'),
                qa: 'nav-roles',
            })
        }

        // Watching the installation itself rather than its data or its people.
        if (canOpenGuardrailsPage(user) || canViewAuditLog(user)) {
            items.push(caption('caption-admin', 'Administration'))
        }
        if (canOpenGuardrailsPage(user)) {
            items.push({
                id: 'guardrails',
                qa: 'nav-guardrails',
                title: 'Guardrails',
                icon: Speedometer,
                href: '/guardrails',
                current: under(pathname, '/guardrails'),
                onItemClick: go('/guardrails'),
            })
        }
        if (canViewAuditLog(user)) {
            items.push({
                id: 'audit',
                qa: 'nav-audit',
                title: 'Audit log',
                icon: ClockArrowRotateLeft,
                href: '/audit',
                current: under(pathname, '/audit'),
                onItemClick: go('/audit'),
            })
        }

        return items
    }, [go, pathname, user])

    // MenuItem has no target/rel, so external links are opened explicitly.
    //
    // These items deliberately carry NO href: FooterItem renders one as a real
    // anchor whose default navigation still runs alongside onItemClick, which
    // opened the URL in this tab AND in a new one. Without href the click
    // handler is the only navigation path.
    //
    // The URL is scheme-checked in api/config.ts before it reaches here.
    const openExternal = (url: string) => () => {
        window.open(url, '_blank', 'noopener,noreferrer')
    }

    // With no photo, render the same kind of line icon as every other footer
    // row. An Avatar disc is geometrically the same 18px box but optically much
    // heavier -- it fills its box where the line icons do not -- which reads as
    // uneven spacing even though the rows measure identical. A real photo still
    // gets the circular avatar, sized to match the icons.
    const avatar: ReactNode = user.avatarUrl ? (
        <Avatar imgUrl={user.avatarUrl} size="xs" aria-label={user.username} />
    ) : undefined

    // A footer item does not learn by itself that the rail is collapsed: it
    // draws the row of the expanded state unless `compact` says otherwise.
    const renderFooter = () => (
        <>
            {config.show_github_url && (
                <FooterItem
                    id="github"
                    compact={compact}
                    title="GitHub"
                    icon={LogoGithub}
                    onItemClick={openExternal(config.github_url)}
                />
            )}
            {config.show_docs_url && (
                <FooterItem
                    id="docs"
                    compact={compact}
                    title="Docs"
                    icon={Book}
                    onItemClick={openExternal(config.docs_url)}
                />
            )}
            {/* Not a route -- opens the slide-out panel holding API tokens and
                appearance. Sits directly above the user item. */}
            <FooterItem
                id="settings"
                compact={compact}
                title="Settings"
                icon={Gear}
                current={settingsOpen}
                qa="open-settings"
                onItemClick={() => setSettingsOpen((open) => !open)}
            />
            {/* Read-only identity details in a popover to the right. Anything
                configurable lives in the Settings panel instead. */}
            <FooterItem
                id="user"
                compact={compact}
                title={user.username}
                icon={Person}
                current={userOpen}
                tooltipText={user.username}
                qa="open-user"
                onItemClick={() => setUserOpen((open) => !open)}
                itemWrapper={(params, makeItem) => (
                    // Only override the icon when there is a photo; otherwise keep
                    // the default Person icon so the row matches its neighbours.
                    <div ref={userItemRef}>{makeItem(avatar ? { ...params, icon: avatar } : params)}</div>
                )}
            />
            <UserPopover user={user} open={userOpen} anchor={userItemRef} onOpenChange={setUserOpen} />
        </>
    )

    return (
        <AsideHeader
            className={compact ? styles.aside : `${styles.aside} ${styles.asideExpanded}`}
            customBackground={<div className={styles.asideBackground} />}
            logo={{
                text: 'Telescope',
                // The two files differ only in the lit cell, so the mark follows the theme.
                iconSrc: theme === 'dark' ? markDark : markLight,
                // The cells fill about 72% of the file's box: 40px here shows a 29px mark.
                iconSize: 40,
                textSize: 19,
                href: '/',
                onClick: (event) => {
                    if (isModifiedClick(event)) {
                        return
                    }
                    event.preventDefault()
                    navigate('/')
                },
            }}
            menuItems={menuItems}
            menuOverflow="scroll"
            compact={compact}
            onChangeCompact={setCompact}
            panelItems={[
                {
                    id: 'settings',
                    open: settingsOpen,
                    children: <SettingsPanel onClose={() => setSettingsOpen(false)} />,
                    // Settings spends ~215px on its own page menu. The widest
                    // page is MCP connections: six columns, three of them
                    // dates, which need ~900px next to that menu.
                    // The drawer holds every size under maxSize, 800 by
                    // default: without it the size above that is not applied.
                    size: 1120,
                    maxSize: 1120,
                },
            ]}
            onClosePanel={() => setSettingsOpen(false)}
            renderContent={() => (
                <div className={styles.content}>
                    <Outlet />
                </div>
            )}
            renderFooter={renderFooter}
        />
    )
}
