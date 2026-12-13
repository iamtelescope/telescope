import type { TooltipRenderOptions } from '@gravity-ui/yagr'

import styles from './Chart.module.css'

const ESCAPES: Record<string, string> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }

/** A series name can come from the logs themselves, and yagr sets the result as HTML. */
function escapeHtml(text: string): string {
    return text.replace(/[&<>"']/g, (char) => ESCAPES[char])
}

/**
 * The tooltip of TimeSeriesChart, in the markup of the tooltip that
 * `@gravity-ui/charts` draws: a header, one row per series (swatch, name,
 * value at the end), every second row striped, the series under the pointer
 * marked, and the total under a divider. Chart.module.css gives it the same
 * metrics, so the two engines show one tooltip.
 *
 * yagr takes a string of HTML, not React, which is why this builds one.
 */
export function renderTimeSeriesTooltip(data: TooltipRenderOptions, lines: boolean): string {
    const { options } = data
    const title = typeof options.title === 'function' ? options.title(data) : options.title
    const header =
        typeof title === 'string' && title !== ''
            ? `<div class="${styles.tooltipHeader}">${escapeHtml(title)}</div>`
            : ''

    const swatch = lines ? `${styles.tooltipSwatch} ${styles.tooltipSwatchLine}` : styles.tooltipSwatch
    const rows = data.scales.flatMap((scale) => scale.rows)
    const body = rows
        .map((row, index) => {
            const classes = [styles.tooltipRow]
            if (index % 2 === 1) {
                classes.push(styles.tooltipRowStriped)
            }
            if (row.active) {
                classes.push(styles.tooltipRowActive)
            }
            return (
                `<tr class="${classes.join(' ')}" data-series-idx="${row.seriesIdx}">` +
                `<td><span class="${swatch}" style="background-color:${escapeHtml(row.color)}"></span></td>` +
                `<td>${escapeHtml(row.name ?? '')}</td>` +
                `<td class="${styles.tooltipValue}">${escapeHtml(String(row.value ?? '—'))}</td>` +
                '</tr>'
            )
        })
        .join('')

    // The total of the first scale: a time series here has one.
    const sum = data.scales[0]?.sum
    const totals =
        options.sum && rows.length > 1 && sum !== undefined
            ? `<div class="${styles.tooltipDivider}"></div>` +
              `<div class="${styles.tooltipTotals}"><span>Total</span><span>${escapeHtml(String(sum))}</span></div>`
            : ''

    return `${header}<table class="${styles.tooltipRows}"><tbody>${body}</tbody></table>${totals}`
}
