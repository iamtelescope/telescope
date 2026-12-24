import type { ReactNode } from 'react'
import { Button, Card, Flex, Text, type QAProps } from '@gravity-ui/uikit'
import { TrashBin } from '@gravity-ui/icons'

import styles from './RepeatableBlock.module.css'

interface RepeatableBlockProps extends QAProps {
    title: string
    note?: ReactNode
    /** The button that adds one more, and any other for the whole list. */
    actions?: ReactNode
    /** One card for each: `RepeatableCard`, or a card of the block's own. */
    children?: ReactNode
}

/**
 * A part of a form that holds several of the same thing: columns, rules, scope
 * fields. The heading with the add button at its end, then a card for each.
 */
export function RepeatableBlock({ title, note, actions, children, qa }: RepeatableBlockProps) {
    return (
        <Flex as="section" direction="column" gap="spacing-3" qa={qa}>
            <Flex direction="column" gap="spacing-1">
                <Flex justifyContent="space-between" alignItems="center" gap="spacing-2" wrap>
                    <Text variant="subheader-2" as="h3">
                        {title}
                    </Text>
                    {actions && <Flex gap="spacing-2">{actions}</Flex>}
                </Flex>
                {note && (
                    <Text variant="body-1" color="secondary" as="div">
                        {note}
                    </Text>
                )}
            </Flex>
            {children}
        </Flex>
    )
}

interface RemoveButtonProps extends QAProps {
    label: string
    onClick: () => void
}

/** Takes one card out of the block: in its top right corner. */
export function RemoveButton({ label, onClick, qa }: RemoveButtonProps) {
    return (
        <Button view="flat" size="s" title={label} aria-label={label} onClick={onClick} qa={qa}>
            <Button.Icon>
                <TrashBin />
            </Button.Icon>
        </Button>
    )
}

interface RepeatableCardProps extends QAProps {
    removeLabel: string
    onRemove: () => void
    removeQa?: string
    children: ReactNode
}

export function RepeatableCard({ removeLabel, onRemove, removeQa, children, qa }: RepeatableCardProps) {
    return (
        <Card view="outlined" className={styles.card} qa={qa}>
            <div className={styles.content}>{children}</div>
            <RemoveButton label={removeLabel} onClick={onRemove} qa={removeQa} />
        </Card>
    )
}
