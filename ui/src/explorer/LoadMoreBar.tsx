import type { Ref } from 'react'
import { Button, Flex, Icon, Select, Text } from '@gravity-ui/uikit'
import { ArrowDown, ChevronDown, TriangleExclamation } from '@gravity-ui/icons'

import { SubmitButton } from '@/components/common/SubmitButton'
import { LOAD_MORE_SLOW_ROWS, loadMoreIsSlow, loadMoreSizes, rowsShown } from './loadMore'
import styles from './LoadMoreBar.module.css'

interface LoadMoreBarProps {
    rowsCount: number
    /** How many rows match, from the graph; undefined when there is none. */
    totalCount?: number
    /** The range has older rows than the ones on screen. */
    hasMore: boolean
    /** Something is missing from the rows, so the end of them is not "all". */
    incomplete: boolean
    /** The limit of the query that ran. */
    limit: number
    size: number
    onSizeChange: (size: number) => void
    onLoad: () => void
    loading: boolean
    /** A new run is under way: the rows on screen are about to go. */
    disabled: boolean
    error: string
    /** Why the last read gave fewer rows than asked for. */
    shortRead: string
}

/**
 * The end of the log table: a button for the next, older rows of the query that
 * ran, or the note that there are none.
 *
 * Not `LoadMoreRow`, which loads by itself as it scrolls into view: here each
 * load is a query of its own that counts in the guardrails, so the reader asks
 * for it.
 */
export function LoadMoreBar({
    rowsCount,
    totalCount,
    hasMore,
    incomplete,
    limit,
    size,
    onSizeChange,
    onLoad,
    loading,
    disabled,
    error,
    shortRead,
}: LoadMoreBarProps) {
    const shown = (
        <Text color="secondary" qa="explorer-load-more-count">
            {rowsShown(rowsCount, totalCount)}
        </Text>
    )

    if (!hasMore) {
        return (
            <Flex direction="column" alignItems="center" gap="spacing-1" className={styles.root}>
                {shown}
                <Text color="secondary" qa="explorer-load-more-end">
                    {incomplete ? 'No more rows to load' : 'These are all the rows of the time range'}
                </Text>
            </Flex>
        )
    }

    return (
        <Flex direction="column" alignItems="center" gap="spacing-2" className={styles.root}>
            {shown}
            <Flex alignItems="center" gap="spacing-1">
                <SubmitButton
                    icon={<ArrowDown />}
                    loading={loading}
                    disabled={disabled}
                    onClick={onLoad}
                    qa="explorer-load-more"
                >
                    Load {size} more
                </SubmitButton>
                <Select
                    value={[String(size)]}
                    onUpdate={(v) => onSizeChange(Number(v[0]))}
                    options={loadMoreSizes(limit).map((n) => ({ value: String(n), content: String(n) }))}
                    disabled={loading || disabled}
                    renderControl={({ open, ref, triggerProps }) => (
                        <Button
                            ref={ref as Ref<HTMLButtonElement>}
                            selected={open}
                            disabled={loading || disabled}
                            qa="explorer-load-more-size"
                            {...triggerProps}
                            aria-label="Rows to load"
                        >
                            <Icon data={ChevronDown} />
                        </Button>
                    )}
                />
            </Flex>
            {shortRead && !error && (
                <Text className={styles.short} qa="explorer-load-more-short">
                    {shortRead} Load more goes on from there.
                </Text>
            )}
            {error && (
                <Text color="danger" className={styles.error} qa="explorer-load-more-error">
                    {error}
                </Text>
            )}
            {loadMoreIsSlow(rowsCount) && (
                <Flex alignItems="center" gap="spacing-1" className={styles.slow} qa="explorer-load-more-slow">
                    <Icon data={TriangleExclamation} size={14} />
                    <Text>
                        {LOAD_MORE_SLOW_ROWS.toLocaleString('en-US')} rows or more are on screen: loading more can slow
                        the browser down.
                    </Text>
                </Flex>
            )}
        </Flex>
    )
}
