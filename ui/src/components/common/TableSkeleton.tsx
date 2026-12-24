import type { ReactNode } from 'react'
import { Flex, Skeleton } from '@gravity-ui/uikit'

import { EmptyState, type EmptyReason } from './EmptyState'

import tableStyles from '@/components/table/DataTable.module.css'
import styles from './TableSkeleton.module.css'

/**
 * Just enough of DataTable's column to draw a header from.
 *
 * Deliberately not the real generic type: the page's columns carry templates
 * bound to a row type neither this nor TableEmptyState has rows of, and only
 * the id, the label and the width matter here.
 */
export interface SkeletonColumn {
    id: string
    name?: string | (() => ReactNode)
    width?: number | string
    /** DataTable puts this on every cell in the column; both components below do the same. */
    className?: string
    /**
     * `meta.shrink` marks a column that sizes itself to its content. It lives in
     * meta because the page hands ONE array to both this and DataTable.
     */
    meta?: Record<string, unknown>
}

// Fixed layout splits the width by the declared widths, which is what keeps
// an ordinary skeleton row aligned. A shrink-to-fit column cannot work under
// it -- the browser has to measure content to size the column -- so a table
// carrying one switches to auto. Shared by TableSkeleton and TableEmptyState
// so the header never shifts width between loading, empty and filled.
function tableClassName(columns: readonly SkeletonColumn[]): string {
    const shrinks = columns.some((column) => column.meta?.shrink)
    return shrinks ? `${styles.table} ${styles.autoLayout}` : styles.table
}

function TableHead({ columns }: { columns: readonly SkeletonColumn[] }) {
    return (
        <thead>
            <tr>
                {columns.map((column) => (
                    <th
                        key={column.id}
                        className={column.className ? `${styles.head} ${column.className}` : styles.head}
                        style={{ width: column.width }}
                    >
                        {typeof column.name === 'string' ? column.name : ''}
                    </th>
                ))}
            </tr>
        </thead>
    )
}

/**
 * The table's shape before it has data: real headers, real column widths, a
 * skeleton bar per cell.
 *
 * A plain <table> rather than DataTable, which needs row data and would run
 * each column's template against it. The class names are this module's own,
 * sized to match DataTable's metrics.
 */
export function TableSkeleton({ columns, rows }: { columns?: readonly SkeletonColumn[]; rows: number }) {
    // Without columns there is nothing to line up with, so fall back to bars.
    if (!columns || columns.length === 0) {
        return (
            <Flex direction="column" gap="spacing-2" className={styles.bars}>
                {Array.from({ length: rows }, (_, index) => (
                    <Skeleton key={index} style={{ height: 32 }} />
                ))}
            </Flex>
        )
    }

    return (
        <div className={tableStyles.scroll}>
            <table className={tableClassName(columns)} aria-hidden>
                <TableHead columns={columns} />
                <tbody>
                    {Array.from({ length: rows }, (_, row) => (
                        <tr key={row}>
                            {columns.map((column) => (
                                <td
                                    key={column.id}
                                    className={column.className ? `${styles.cell} ${column.className}` : styles.cell}
                                >
                                    <Skeleton className={styles.bar} />
                                </td>
                            ))}
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    )
}

/**
 * The table's shape once it has columns but no rows: the same real header
 * TableSkeleton draws, with the empty-state illustration filling the body in
 * place of a stack of rows -- so a list that came back empty never loses its
 * columns, the same way a list that is still loading never does.
 */
export function TableEmptyState({
    columns,
    reason,
    text,
    description,
}: {
    columns?: readonly SkeletonColumn[]
    reason: EmptyReason
    text: string
    /** A secondary line under the title, e.g. hedging that "found none" and
        "can't see any" look identical from here. Its own line rather than
        appended to `text` -- `title` wraps mid-sentence at this width. */
    description?: ReactNode
}) {
    const placeholder = <EmptyState reason={reason} title={text} description={description} />

    // Without columns there is nothing to line up a header with, so this
    // degrades to the same bare placeholder the pre-table empty state used.
    if (!columns || columns.length === 0) {
        return <div className={styles.bars}>{placeholder}</div>
    }

    return (
        <div className={tableStyles.scroll}>
            <table className={tableClassName(columns)}>
                <TableHead columns={columns} />
                <tbody>
                    <tr>
                        <td colSpan={columns.length} className={styles.emptyCell}>
                            {placeholder}
                        </td>
                    </tr>
                </tbody>
            </table>
        </div>
    )
}
