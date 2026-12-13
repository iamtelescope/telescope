import styles from './TopProgress.module.css'

/**
 * The bar that rides the top edge of a card while that card's request is in
 * flight. One per request, so a page with two of them can report each
 * separately.
 *
 * The card it sits in must be `position: relative` -- this is absolute, and
 * anchors to the nearest positioned ancestor.
 */
export function TopProgress({ qa }: { qa?: string }) {
    return (
        <div className={styles.root} data-qa={qa}>
            <span className={styles.bar} />
            <span className={styles.barShort} />
        </div>
    )
}
