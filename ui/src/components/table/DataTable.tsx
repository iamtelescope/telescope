import { useMemo, useState, type CSSProperties, type ReactNode } from 'react'
import { Table, selectionColumn, useTable } from '@gravity-ui/table'
import type { ColumnDef, RowSelectionState, SortingState } from '@gravity-ui/table/tanstack'
import type { QAProps } from '@gravity-ui/uikit'

import styles from './DataTable.module.css'

export interface SortEntry {
    column: string
    order: 'asc' | 'desc'
}

/** The order of a table: at most one entry, an empty list for "as given". */
export type SortState = SortEntry[]

export interface DataTableColumn<T> {
    id: string
    name?: string | (() => ReactNode)
    /** In px. A column without one takes the width that the others leave. */
    width?: number
    className?: string
    align?: 'start' | 'center' | 'end'
    /** Without one the cell shows `item[id]`, or a dash when that is empty. */
    template?: (item: T, index: number) => ReactNode
    /**
     * `sort` lets the header order the rows: `true` compares `item[id]`, a
     * function compares two items. `shrink` is read by the table skeleton.
     */
    meta?: {
        sort?: boolean | ((a: T, b: T) => number)
        shrink?: boolean
    }
}

interface DataTableProps<T> extends QAProps {
    data: readonly T[]
    columns: readonly DataTableColumn<T>[]
    getRowId?: (item: T, index: number) => string
    /** The order is the caller's state. Without it the table keeps its own. */
    sortState?: SortState
    onSortStateChange?: (state: SortState) => void
    defaultSortState?: SortState
    /** The rows arrive in order (from the server): the table only shows it. */
    disableDataSorting?: boolean
    /** There is always an order: a header goes between its two, never back to none. */
    alwaysSorted?: boolean
    /** Given, the table gets a column of checkboxes. Needs `getRowId`. */
    selectedIds?: readonly string[]
    onSelectionChange?: (ids: string[]) => void
    onRowClick?: (item: T) => void
    rowClassName?: string | ((item: T) => string | undefined)
    className?: string
    /**
     * On the frame that scrolls. A `max-height` there gives the table a
     * vertical scroll of its own; pair it with `stickyHeader`.
     */
    scrollClassName?: string
    stickyHeader?: boolean
    emptyMessage?: ReactNode
}

const PLACEHOLDER = '—'

function valueOf(item: unknown, id: string): unknown {
    return item !== null && typeof item === 'object' ? (item as Record<string, unknown>)[id] : undefined
}

function compareValues(a: unknown, b: unknown): number {
    if (typeof a === 'number' && typeof b === 'number') {
        return a - b
    }
    if (a === null || a === undefined || a === '') {
        return b === null || b === undefined || b === '' ? 0 : -1
    }
    if (b === null || b === undefined || b === '') {
        return 1
    }
    return String(a).localeCompare(String(b))
}

function join(...names: (string | undefined)[]): string {
    return names.filter(Boolean).join(' ')
}

/**
 * The one table of the app: `@gravity-ui/table` at size `s`, with a column
 * shape that carries no TanStack types into the pages.
 *
 * What it adds to the library table is small and all through its own props:
 * full width, a hover on every row, a column without a width that takes the
 * slack, and the old `sortState` / `selectedIds` shapes that the list hooks
 * speak. It scrolls sideways in a frame of its own, so a wide table never moves
 * the page, the heading or the pagination around it.
 */
export function DataTable<T>({
    data,
    columns,
    getRowId,
    sortState,
    onSortStateChange,
    defaultSortState,
    disableDataSorting = false,
    alwaysSorted = false,
    selectedIds,
    onSelectionChange,
    onRowClick,
    rowClassName,
    className,
    scrollClassName,
    stickyHeader,
    emptyMessage,
    qa,
}: DataTableProps<T>) {
    const selectable = selectedIds !== undefined
    const byId = useMemo(() => new Map(columns.map((column) => [column.id, column])), [columns])

    const defs = useMemo<ColumnDef<T>[]>(() => {
        const own = columns.map((column): ColumnDef<T> => {
            const sort = column.meta?.sort
            const name = column.name
            const template = column.template
            return {
                id: column.id,
                // A column without an accessor cannot be sorted, even when
                // the server does the sorting.
                accessorFn: (item) => valueOf(item, column.id),
                // An element, not bare text: the library lets the text of a
                // sortable header shrink to nothing, and then a narrow column
                // cuts its own name.
                header: typeof name === 'function' ? () => name() : name ? () => <span>{name}</span> : '',
                cell: template
                    ? (context) => template(context.row.original, context.row.index)
                    : (context) => {
                          const value = context.getValue()
                          return typeof value === 'number' || (typeof value === 'string' && value !== '')
                              ? value
                              : PLACEHOLDER
                      },
                size: column.width,
                enableSorting: Boolean(sort),
                sortingFn:
                    typeof sort === 'function'
                        ? (a, b) => sort(a.original, b.original)
                        : (a, b, id) => compareValues(a.getValue(id), b.getValue(id)),
            }
        })
        return selectable ? [selectionColumn as ColumnDef<T>, ...own] : own
    }, [columns, selectable])

    const [ownSort, setOwnSort] = useState<SortState>(defaultSortState ?? [])
    const currentSort = sortState ?? ownSort
    const sorting = useMemo<SortingState>(
        () => currentSort.map((entry) => ({ id: entry.column, desc: entry.order === 'desc' })),
        [currentSort],
    )

    const rowSelection = useMemo<RowSelectionState>(
        () => Object.fromEntries((selectedIds ?? []).map((id) => [id, true])),
        [selectedIds],
    )

    // TanStack memoizes on the identity of `data`; a new array on every render
    // would rebuild the row model each time.
    const rows = data as T[]

    const table = useTable({
        columns: defs,
        data: rows,
        getRowId,
        enableSorting: true,
        manualSorting: disableDataSorting,
        // Ascending first for every column: the default starts numbers at
        // descending, and the server lists expect one order of clicks.
        sortDescFirst: false,
        enableSortingRemoval: !alwaysSorted,
        enableRowSelection: selectable,
        enableMultiRowSelection: selectable,
        state: { sorting, rowSelection },
        onSortingChange: (updater) => {
            const next = typeof updater === 'function' ? updater(sorting) : updater
            const state = next.map((entry): SortEntry => ({ column: entry.id, order: entry.desc ? 'desc' : 'asc' }))
            if (sortState === undefined) {
                setOwnSort(state)
            }
            onSortStateChange?.(state)
        },
        onRowSelectionChange: (updater) => {
            const next = typeof updater === 'function' ? updater(rowSelection) : updater
            onSelectionChange?.(Object.keys(next).filter((id) => next[id]))
        },
    })

    // The library always writes a width (150px when the column names none).
    // Clearing it for such a column lets the browser give it what is left.
    const styleOf = (id: string): CSSProperties | undefined => {
        const column = byId.get(id)
        if (!column) {
            return undefined
        }
        const style: CSSProperties = {}
        if (column.width === undefined) {
            style.width = undefined
        }
        if (column.align) {
            style.textAlign = column.align
        }
        return style
    }

    return (
        <div className={join(styles.scroll, scrollClassName)}>
            <Table
                table={table}
                size="s"
                stickyHeader={stickyHeader}
                qa={qa}
                className={join(styles.table, className)}
                rowClassName={(row) =>
                    join(
                        styles.row,
                        typeof rowClassName === 'function' ? row && rowClassName(row.original) : rowClassName,
                    )
                }
                headerCellClassName={(header) => join(styles.headCell, byId.get(header.column.id)?.className)}
                headerCellAttributes={(header) => ({ style: styleOf(header.column.id) })}
                cellClassName={(cell) => join(styles.cell, cell && byId.get(cell.column.id)?.className)}
                cellAttributes={(cell) => ({ style: cell ? styleOf(cell.column.id) : undefined })}
                onRowClick={onRowClick ? (row) => onRowClick(row.original) : undefined}
                emptyContent={emptyMessage}
            />
        </div>
    )
}
