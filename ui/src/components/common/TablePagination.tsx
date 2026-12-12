import { Flex, Pagination, Skeleton, Text } from '@gravity-ui/uikit'

import styles from './TablePagination.module.css'

export interface TablePaginationState {
    page: number
    pageSize: number
    pageSizeOptions: readonly number[]
    total: number
    onPageChange: (page: number) => void
    onPageSizeChange: (size: number) => void
}

interface TablePaginationProps extends TablePaginationState {
    qa?: string
    /** The first page has not landed: the footer is drawn as a skeleton. */
    loading?: boolean
}

/**
 * The footer of a server-paged table: where this page sits ("51–100 of 340")
 * on the left, the pager and the page-size selector on the right.
 *
 * Always drawn -- one page or none, and while loading as a skeleton -- so the
 * count and the selector are always where you expect them, and the frame does
 * not change height when rows arrive. It goes inside the table's frame, under
 * the rows it describes.
 */
export function TablePagination({ qa, loading, ...pagination }: TablePaginationProps) {
    if (loading) {
        return (
            <Flex className={styles.footer} alignItems="center" justifyContent="space-between" gap="spacing-3">
                <Skeleton className={styles.rangeSkeleton} />
                <Skeleton className={styles.pagesSkeleton} />
            </Flex>
        )
    }
    return (
        <Flex className={styles.footer} alignItems="center" justifyContent="space-between" gap="spacing-3">
            <Text color="secondary" qa={qa && `${qa}-range`}>
                {rangeLabel(pagination.page, pagination.pageSize, pagination.total)}
            </Text>
            <Pagination
                qa={qa && `${qa}-pagination`}
                page={pagination.page}
                pageSize={pagination.pageSize}
                total={pagination.total}
                pageSizeOptions={[...pagination.pageSizeOptions]}
                onUpdate={(page, pageSize) => {
                    // The sizer reports its own idea of the page -- the old
                    // number, clamped. The list works out the page that keeps
                    // the first row in view.
                    if (pageSize !== pagination.pageSize) {
                        pagination.onPageSizeChange(pageSize)
                    } else {
                        pagination.onPageChange(page)
                    }
                }}
                compact
            />
        </Flex>
    )
}

/** "51–100 of 340" -- where this page sits in the whole filtered set. */
function rangeLabel(page: number, pageSize: number, total: number): string {
    if (total === 0) {
        return '0 of 0'
    }
    const from = (page - 1) * pageSize + 1
    const to = Math.min(page * pageSize, total)
    return `${from}–${to} of ${total}`
}
