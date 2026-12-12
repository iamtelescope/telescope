import type { ReactNode } from 'react'
import { Card, Flex, Icon, TextInput } from '@gravity-ui/uikit'
import type { QAProps } from '@gravity-ui/uikit'
import { Magnifier } from '@gravity-ui/icons'

import { emptyReason } from './EmptyState'
import { TableEmptyState, TableSkeleton, type SkeletonColumn } from './TableSkeleton'
import { TablePagination, type TablePaginationState } from './TablePagination'
import { TopProgress } from './TopProgress'
import styles from './DataTableCard.module.css'

interface DataTableCardProps extends QAProps {
    loading?: boolean
    isEmpty: boolean
    /** The last request failed: the empty state says so instead of "nothing here". */
    failed?: boolean
    /**
     * A filter other than the search input is narrowing the list. The search
     * input counts on its own, so only extra filters need to say so.
     */
    filtered?: boolean
    emptyText: string
    /** A secondary line under emptyText, on its own row -- see TableEmptyState. */
    emptyDescription?: ReactNode
    search?: string
    onSearch?: (value: string) => void
    searchPlaceholder?: string
    /** Further filters, on the search input's row, after it. */
    filters?: ReactNode
    /**
     * The table's own columns. Given them, the loading AND empty states draw
     * the real header and column widths instead of losing them -- neither
     * re-lays-out the page once rows do land.
     */
    columns?: readonly SkeletonColumn[]
    /** Rows of skeleton to draw while loading. */
    skeletonRows?: number
    /**
     * A later request is in flight while the current rows stay on screen -- a
     * page turn, a new filter. Drawn as the bar along the card's top edge.
     */
    refreshing?: boolean
    /** Server-side paging -- see TablePagination. */
    pagination?: TablePaginationState
    children: ReactNode
}

// `qa` comes from Gravity's QAProps and marks the card, its filter input and
// its empty state, so a test can name the table it means on a page with more
// than one.
//
// Shared frame for the list pages: a filter input above an outlined card
// holding the table, plus the loading and empty states, so each list stays
// declarative. The page title lives in the ActionBar breadcrumb, so there is no
// heading here.
//
// The card is the same island the explorer puts around its graph and results,
// and forms around their fields -- without it the rows sit directly on the page
// background with nothing bounding them. The filter stays OUTSIDE it for the
// same reason the explorer's controls sit outside its cards: the island is the
// data, not the things acting on it.
export function DataTableCard({
    qa,
    loading,
    isEmpty,
    failed,
    filtered,
    emptyText,
    emptyDescription,
    search,
    onSearch,
    searchPlaceholder,
    filters,
    columns,
    skeletonRows = 8,
    refreshing,
    pagination,
    children,
}: DataTableCardProps) {
    // gap 2, not 3: it has to equal Page's own --g-spacing-2 content padding,
    // so the run from the action bar down to the input matches the run from the
    // input down to the card.
    return (
        <Flex direction="column" gap="spacing-2">
            {(onSearch || filters) && (
                <Flex gap="spacing-2" alignItems="center" wrap>
                    {onSearch && (
                        <div className={styles.search}>
                            <TextInput
                                qa={qa && `${qa}-filter`}
                                value={search ?? ''}
                                onUpdate={onSearch}
                                placeholder={searchPlaceholder}
                                startContent={<Icon data={Magnifier} size={16} className={styles.searchIcon} />}
                                hasClear
                                disabled={loading}
                            />
                        </div>
                    )}
                    {filters}
                </Flex>
            )}

            <Card view="outlined" className={styles.card} qa={qa}>
                {refreshing && !loading && <TopProgress qa={qa && `${qa}-progress`} />}
                <div className={styles.scroll}>
                    {loading ? (
                        <TableSkeleton columns={columns} rows={skeletonRows} />
                    ) : isEmpty ? (
                        <div data-qa={qa && `${qa}-empty`}>
                            <TableEmptyState
                                columns={columns}
                                reason={emptyReason({ failed, filtered: filtered || Boolean(search) })}
                                text={emptyText}
                                description={emptyDescription}
                            />
                        </div>
                    ) : (
                        children
                    )}
                </div>

                {pagination && <TablePagination qa={qa} loading={loading} {...pagination} />}
            </Card>
        </Flex>
    )
}
