import { Icon, Text } from '@gravity-ui/uikit'
import { TriangleExclamation } from '@gravity-ui/icons'

import styles from './LimitMessage.module.css'

interface LimitMessageProps {
    rowsCount: number
    /** From the graph payload; undefined when the graph was not fetched. */
    totalCount?: number
    /** Server-supplied note, which replaces the generated sentence. */
    message?: string | null
}

/**
 * Warns that the result set was cut short.
 *
 * Shown only when something was actually withheld -- either the server said so,
 * or the total is known and exceeds the rows on screen. With no total (the
 * graph was not fetched) there is nothing to compare against, so a silent
 * truncation stays silent rather than guessing.
 */
export function LimitMessage({ rowsCount, totalCount, message }: LimitMessageProps) {
    const truncated = totalCount !== undefined && rowsCount < totalCount
    if (!message && !truncated) {
        return null
    }

    return (
        <div className={styles.root}>
            <Icon data={TriangleExclamation} size={14} className={styles.icon} />
            <Text variant="body-1">
                {message ? (
                    message
                ) : (
                    <>
                        Displaying limited results: Only{' '}
                        <strong>
                            {rowsCount} out of {totalCount}
                        </strong>{' '}
                        matching entries are shown.
                    </>
                )}{' '}
                Refine your filter or adjust the limit to view more.
            </Text>
        </div>
    )
}
