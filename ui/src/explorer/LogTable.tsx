import { useMemo } from 'react'
import { DateTime } from 'luxon'
import { Tooltip } from '@gravity-ui/uikit'

import type { LogRow, ParsedColumn } from '@/api/explorer'
import { severityColor } from '@/pages/sources/severityColors'
import { applyColumnPipeline } from './flyqlRegistries'
import styles from './LogTable.module.css'

/**
 * Values longer than this wrap instead of staying on one line. Short cells
 * stay `nowrap` so the grid keeps its dense, scannable rhythm.
 */
const WRAP_AT = 50

/**
 * Read a cell out of the row, following flyql's pre-split segments.
 *
 * Segments arrive already unquoted, so `labels."app.kubernetes.io/name"` is
 * ['labels', 'app.kubernetes.io/name'] and a literal-dot key matches directly.
 * A dotted name that is actually flat in `data` is rejoined as a fallback.
 */
function extractSegment(column: ParsedColumn, data: Record<string, unknown>): unknown {
    const segments = column.segments?.length ? column.segments : column.name ? column.name.split('.') : []
    let cursor: unknown = data
    for (let i = 0; i < segments.length; i += 1) {
        if (cursor === null || typeof cursor !== 'object') {
            return undefined
        }
        const bag = cursor as Record<string, unknown>
        const segment = segments[i]
        if (!(segment in bag)) {
            if (i === 0) {
                const rejoined = segments.join('.')
                if (rejoined in bag) {
                    return bag[rejoined]
                }
            }
            return undefined
        }
        cursor = bag[segment]
    }
    return cursor
}

function renderCell(column: ParsedColumn, data: Record<string, unknown>) {
    const raw = column.is_segmented ? extractSegment(column, data) : data[column.root_name]
    return applyColumnPipeline(column, raw)
}

function cellLength(value: unknown): number {
    return typeof value === 'object' && value !== null ? JSON.stringify(value).length : String(value).length
}

/**
 * Drop the parts of the timestamp that are the same on every row AND equal to
 * today — showing "2026" a thousand times down a column tells nobody anything.
 */
function useTimeFormat(rows: LogRow[], timeZone: string): string {
    return useMemo(() => {
        const times = rows.map((row) => DateTime.fromMillis(row.time.unixtime, { zone: timeZone }))
        const today = DateTime.now().setZone(timeZone)
        const uniform = (values: number[], todayValue: number) => {
            const set = new Set(values)
            return set.size === 1 && set.values().next().value === todayValue
        }

        if (
            !uniform(
                times.map((t) => t.year),
                today.year,
            )
        ) {
            return 'yyyy MMM dd, HH:mm:ss'
        }
        if (
            !uniform(
                times.map((t) => t.month),
                today.month,
            ) ||
            !uniform(
                times.map((t) => t.day),
                today.day,
            )
        ) {
            return 'MMM dd, HH:mm:ss'
        }
        return 'HH:mm:ss'
    }, [rows, timeZone])
}

interface LogTableProps {
    rows: LogRow[]
    columns: ParsedColumn[]
    timeZone: string
    onRowClick: (row: LogRow) => void
    /** The source's column descriptions, by column name; a header with one shows it on hover. */
    descriptions?: Record<string, string>
}

export function LogTable({ rows, columns, timeZone, onRowClick, descriptions = {} }: LogTableProps) {
    const format = useTimeFormat(rows, timeZone)
    // Only widen the time column when something actually has sub-second detail.
    const showMicroseconds = useMemo(() => rows.some((row) => Number(row.time.microseconds) !== 0), [rows])

    if (rows.length === 0) {
        return (
            <div className={styles.empty}>
                <p className={styles.emptyTitle}>No data to display</p>
                <p>The query was successful, but returned no results. Check your filters or time range.</p>
            </div>
        )
    }

    return (
        <div className={styles.scroll} data-qa="explorer-table">
            <table className={styles.table}>
                <thead>
                    <tr>
                        <th className={styles.stripeHead} />
                        <th className={styles.head}>Time</th>
                        {columns.map((column) => {
                            // A key inside a JSON column is not what the column's description describes.
                            const description = column.is_segmented ? '' : descriptions[column.root_name]
                            const label = column.display_name || column.name
                            return (
                                <th key={column.name} className={styles.head}>
                                    {description ? (
                                        <Tooltip content={<span className={styles.description}>{description}</span>}>
                                            <span className={styles.described}>{label}</span>
                                        </Tooltip>
                                    ) : (
                                        label
                                    )}
                                </th>
                            )
                        })}
                    </tr>
                </thead>
                <tbody>
                    {rows.map((row, index) => (
                        <tr
                            key={index}
                            className={styles.row}
                            onClick={() => onRowClick(row)}
                            data-qa={`table-row-${index}`}
                        >
                            <td className={styles.stripeCell}>
                                {row.severity ? (
                                    <div
                                        className={styles.stripe}
                                        style={{ backgroundColor: severityColor(row.severity) }}
                                        title={row.severity}
                                    />
                                ) : null}
                            </td>
                            <td className={styles.timeCell}>
                                <pre className={styles.pre}>
                                    {DateTime.fromMillis(row.time.unixtime, { zone: timeZone }).toFormat(format)}
                                    {showMicroseconds && (
                                        <>
                                            .<span className={styles.micros}>{row.time.microseconds}</span>
                                        </>
                                    )}
                                </pre>
                            </td>
                            {columns.map((column) => {
                                const cell = renderCell(column, row.data)
                                const wrap = cellLength(cell.value) > WRAP_AT
                                return (
                                    <td key={column.name} className={styles.cell}>
                                        {cell.isHtml ? (
                                            // Renderer output is HTML by contract
                                            // (highlight, href) and is escaped
                                            // inside the renderers themselves.
                                            <div
                                                className={wrap ? styles.wrap : undefined}
                                                dangerouslySetInnerHTML={{ __html: String(cell.value) }}
                                            />
                                        ) : (
                                            <pre className={wrap ? `${styles.pre} ${styles.wrap}` : styles.pre}>
                                                {cell.value === null || cell.value === undefined || cell.value === ''
                                                    ? '–'
                                                    : typeof cell.value === 'object'
                                                      ? JSON.stringify(cell.value)
                                                      : String(cell.value)}
                                            </pre>
                                        )}
                                    </td>
                                )
                            })}
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    )
}
