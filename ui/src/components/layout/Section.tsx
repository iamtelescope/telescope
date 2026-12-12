import type { ReactNode } from 'react'
import { Card, Flex, Skeleton, Text } from '@gravity-ui/uikit'
import type { QAProps } from '@gravity-ui/uikit'

import styles from './Section.module.css'

interface SectionProps extends QAProps {
    title: ReactNode
    /** Buttons that act on the whole section, at the right of its heading. */
    actions?: ReactNode
    /** Sits under the heading, above the body, inside the same inset. */
    note?: ReactNode
    /**
     * A row that acts on the body -- a picker and its Add button. Kept out of
     * `children` so the body can go `flush` while these keep the inset; a
     * control row running to the card edge reads as a mistake, a table does not.
     */
    controls?: ReactNode
    /**
     * Drops the body's inset so a table runs edge to edge and its row borders
     * meet the card, the way the list pages do. The heading and controls keep
     * their own.
     */
    flush?: boolean
    children: ReactNode
}

/**
 * One titled island on a detail page: the heading lives INSIDE the card with
 * its content, so a page reads as a stack of self-contained blocks rather than
 * headings floating above framed data.
 *
 * Replaces the `<section><Text subheader-2/>…</section>` these pages each
 * repeated, so the frame, the inset and the heading spacing are set once.
 */
export function Section({ title, actions, note, controls, flush, qa, children }: SectionProps) {
    return (
        <Card view="outlined" className={styles.card} qa={qa}>
            <div className={styles.header}>
                <Text variant="subheader-2" as="h2">
                    {title}
                </Text>
                {actions && <div className={styles.actions}>{actions}</div>}
            </div>
            {note && <div className={styles.note}>{note}</div>}
            {controls && <div className={styles.controls}>{controls}</div>}
            <div className={flush ? styles.bodyFlush : styles.body}>{children}</div>
        </Card>
    )
}

/**
 * A Section before its data arrives: the real heading, skeleton rows for the
 * body.
 *
 * The heading is REAL on purpose -- "Common" and "Target" are known before the
 * fetch returns, so showing them costs nothing and turns a grey slab into the
 * page you are about to get. Only the values are unknown.
 */
export function SectionSkeleton({ title, rows = 3 }: { title: ReactNode; rows?: number }) {
    return (
        <Section title={title}>
            <Flex direction="column" gap="spacing-2">
                {Array.from({ length: rows }, (_, index) => (
                    <Skeleton key={index} className={styles.skeletonRow} />
                ))}
            </Flex>
        </Section>
    )
}
