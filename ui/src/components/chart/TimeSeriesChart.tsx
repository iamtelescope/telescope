import { lazy, Suspense, useMemo } from 'react'
import { Skeleton, useThemeValue } from '@gravity-ui/uikit'
import type { MinimalValidConfig, YagrTheme } from '@gravity-ui/yagr'
import { DateTime } from 'luxon'

import '@gravity-ui/yagr/index.css'

import { ChartFrame } from './ChartFrame'
import styles from './Chart.module.css'
import { renderTimeSeriesTooltip } from './timeSeriesTooltip'

// uPlot and yagr are only needed where a time series is on screen.
const YagrChart = lazy(() => import('@gravity-ui/yagr/react'))

const YAGR_THEMES: YagrTheme[] = ['light', 'dark', 'light-hc', 'dark-hc']

interface TimeSeriesChartProps {
    id: string
    config: MinimalValidConfig
    /** The zone the axis reads in. Without one it is the zone of the browser. */
    timeZone?: string
    onSelect?: (from: number, to: number) => void
}

/**
 * uPlot builds its axis ticks with `new Date()`, so they come out in the zone
 * of the browser. This shifts each instant by the difference between that zone
 * and the wanted one, which makes the same code print the wanted wall clock.
 */
function zoneAligner(timeZone: string) {
    return (timestamp: number) => {
        const browser = DateTime.fromMillis(timestamp).offset
        const wanted = DateTime.fromMillis(timestamp, { zone: timeZone }).offset
        return new Date(timestamp - (browser - wanted) * 60_000)
    }
}

/**
 * A dense time series on a canvas: yagr (uPlot). The one case where the app
 * does not use Chart: `@gravity-ui/charts` draws one SVG node per bar, and the
 * explorer histogram can hold a thousand groups over hundreds of intervals.
 *
 * yagr knows nothing about UIKit, so this component is what keeps it in step
 * with Chart: the theme comes from UIKit, and Chart.module.css points yagr's
 * own variables at the tokens that `@gravity-ui/charts` uses, restyles its
 * legend to the same marks and spacing, and the tooltip is drawn in the same
 * markup (timeSeriesTooltip.ts).
 * Timestamps are in milliseconds.
 *
 * The chart fills its parent, which therefore needs a height of its own.
 */
export function TimeSeriesChart({ id, config, timeZone, onSelect }: TimeSeriesChartProps) {
    // UIKit allows a theme with a name of its own; yagr knows only the four
    // built-in ones, so any other name falls back to light.
    const uikitTheme = useThemeValue()
    const theme: YagrTheme = YAGR_THEMES.includes(uikitTheme as YagrTheme) ? (uikitTheme as YagrTheme) : 'light'

    const full = useMemo<MinimalValidConfig>(() => {
        const edit = config.editUplotOptions
        const lines = config.chart?.series?.type === 'line'
        return {
            ...config,
            chart: {
                timeMultiplier: 1,
                size: { adaptive: true },
                ...config.chart,
                appearance: { ...config.chart?.appearance, theme },
            },
            tooltip: {
                ...config.tooltip,
                // `className` replaces the class of yagr's default look, which
                // the markup below does not use.
                className: styles.tooltip,
                render: (data) => renderTimeSeriesTooltip(data, lines),
            },
            editUplotOptions: (options) => {
                const next = timeZone ? { ...options, tzDate: zoneAligner(timeZone) } : options
                return edit ? edit(next) : next
            },
        }
    }, [config, theme, timeZone])

    return (
        <ChartFrame>
            {/* A skeleton and not a spinner: this shows for one chunk fetch, in
                a band that is about to become a chart. */}
            <Suspense fallback={<Skeleton className={styles.loader} />}>
                <div className={styles.timeSeries}>
                    <YagrChart id={id} config={full} onSelect={onSelect} />
                </div>
            </Suspense>
        </ChartFrame>
    )
}
