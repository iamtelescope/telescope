import type { ReactNode } from 'react'
import { Icon, PlaceholderContainer, type IconData } from '@gravity-ui/uikit'
import { CircleQuestion, Hierarchy, Magnifier, Play, Tray, TriangleExclamation } from '@gravity-ui/icons'

import styles from './EmptyState.module.css'

/** Why there is nothing to show -- which the icon says the same way everywhere. */
export type EmptyReason = 'empty' | 'no-match' | 'failed' | 'not-found' | 'needs-scope' | 'ready'

const ICONS: Record<EmptyReason, IconData> = {
    empty: Tray,
    'no-match': Magnifier,
    failed: TriangleExclamation,
    'not-found': CircleQuestion,
    'needs-scope': Hierarchy,
    ready: Play,
}

interface EmptyStateProps {
    reason?: EmptyReason
    title: string
    description?: ReactNode
    /** `m` for a whole page standing empty (not found), `s` inside a card or table. */
    size?: 's' | 'm'
    actions?: { text: string; onClick: () => void }[]
    qa?: string
}

/**
 * Nothing to show, and why. The icon names the reason rather than the thing --
 * the page, its crumbs and its column headers already say what the list is of,
 * so a sources icon over an empty sources table told the reader nothing they
 * did not know, while "nothing yet", "nothing matches" and "could not load"
 * read the same on every page.
 */
export function EmptyState({ reason = 'empty', title, description, size = 's', actions, qa }: EmptyStateProps) {
    return (
        <div data-qa={qa}>
            <PlaceholderContainer
                size={size}
                align="center"
                direction="column"
                image={
                    <Icon
                        data={ICONS[reason]}
                        size={size === 'm' ? 40 : 32}
                        className={reason === 'failed' ? styles.failed : styles.icon}
                    />
                }
                title={title}
                description={description}
                actions={actions?.map((a) => ({ text: a.text, view: 'outlined' as const, onClick: a.onClick }))}
            />
        </div>
    )
}

/** The reason a list came back empty, from what the list already knows. */
export function emptyReason(list: { failed?: boolean; filtered?: boolean }): EmptyReason {
    if (list.failed) {
        return 'failed'
    }
    return list.filtered ? 'no-match' : 'empty'
}
