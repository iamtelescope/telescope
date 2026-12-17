import { useCallback, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Flex, SegmentedRadioGroup, Text } from '@gravity-ui/uikit'
import { ChartAreaStacked, ChartColumn, ChartLine } from '@gravity-ui/icons'
import type { MinimalValidConfig, TooltipRenderOptions } from '@gravity-ui/yagr'
import { DateTime } from 'luxon'

import type { GraphResult, LogRow } from '@/api/explorer'
import { TimeSeriesChart } from '@/components/chart/TimeSeriesChart'
import { severityColor } from '@/pages/sources/severityColors'
import styles from './Histogram.module.css'

type ChartType = 'column' | 'area' | 'line'

/** The server's key for the rows of every group past its group limit. */
const OTHERS_SERIES = '__others__'

const CHART_TYPES: { value: ChartType; icon: typeof ChartColumn; title: string }[] = [
    { value: 'column', icon: ChartColumn, title: 'Columns' },
    { value: 'area', icon: ChartAreaStacked, title: 'Area' },
    { value: 'line', icon: ChartLine, title: 'Line' },
]

interface HistogramProps {
    graph: GraphResult
    /** The rows on screen, used to shade the span they cover. */
    rows: LogRow[]
    timeZone: string
    /** Column the series are grouped by, or '' for a single ungrouped series. */
    groupByLabel: string
    /** Drag-select on the chart re-runs the query over that span. */
    onRangeSelect: (from: number, to: number) => void
    /** The spans that are not counted yet, shaded so they do not read as "no logs". */
    uncounted?: [number, number][]
    /** Right end of the row with the chart type. */
    actions?: ReactNode
}

/**
 * Bar widths for the column renderer. Left to itself yagr draws either hairlines
 * or slabs depending on bucket count, so the width is derived from how many
 * buckets have to fit in the measured container.
 */
function columnRenderOptions(bucketCount: number, containerWidth: number) {
    const max = 15
    // Below this the bars are drawn against a nominal 150 buckets, so a handful
    // of buckets does not produce three enormous slabs.
    const columns = Math.max(bucketCount, 150)
    // Chart padding plus one gap per column.
    const width = containerWidth - 70 - (columns + 2)

    let min = Math.floor(width / columns / 2)
    if (min <= 0 || columns > 200) {
        min = 1
    }
    if (min > max) {
        min = max
    }
    return { size: [0.3, max, min] as [number, number, number], radius: 0.2 }
}

/**
 * The span the visible rows cover, shaded on the chart.
 *
 * Only drawn when the result was truncated: then the rows are a recent slice of
 * a wider window, and the shading is what shows which part of the histogram is
 * actually on screen. An untruncated result covers everything, so there is
 * nothing to distinguish.
 */
function visibleRangePlotLines(rows: LogRow[], graph: GraphResult) {
    if (rows.length <= 1 || rows.length >= graph.total) {
        return []
    }
    return [
        {
            value: [rows[0].time.unixtime, rows[rows.length - 1].time.unixtime] as [number, number],
            color: '--g-color-base-selection',
        },
    ]
}

export function Histogram({ graph, rows, timeZone, groupByLabel, onRangeSelect, uncounted, actions }: HistogramProps) {
    const [chartType, setChartType] = useState<ChartType>('column')
    const containerRef = useRef<HTMLDivElement>(null)

    const [chartWidth, setChartWidth] = useState(0)

    useLayoutEffect(() => {
        const element = containerRef.current
        if (!element) {
            return
        }
        const observer = new ResizeObserver(([entry]) => {
            setChartWidth(Math.round(entry.contentRect.width))
        })
        observer.observe(element)
        return () => observer.disconnect()
    }, [])

    /** The bucket's timestamp, in the timezone the results are shown in. */
    const renderTitle = useCallback(
        (data: TooltipRenderOptions) => DateTime.fromMillis(data.x, { zone: timeZone }).toFormat('yyyy-MM-dd HH:mm:ss'),
        [timeZone],
    )

    const config = useMemo<MinimalValidConfig>(() => {
        const series = Object.entries(graph.data).map(([name, data]) => ({
            name: name === OTHERS_SERIES ? 'Others' : name,
            data,
            id: name,
            color: severityColor(name),
        }))

        return {
            timeline: graph.timestamps,
            series,
            legend: { show: true },
            scales: {
                // Stacking is what makes the bars read as a total per bucket.
                // A line chart stacks into an unreadable pile, so it opts out.
                y: { stacking: chartType !== 'line' },
            },
            tooltip: {
                sum: true,
                title: renderTitle,
                // Bucket counts are whole numbers; the default renders 23.00.
                precision: 0,
                // Biggest contributor first, so the dominant level is on top.
                sort: (a, b) => Number(b.originalValue ?? 0) - Number(a.originalValue ?? 0),
            },
            chart: {
                // Drag selects a time range that we reload; yagr's own zoom
                // would additionally rescale the axes and fight that.
                select: { zoom: false },
                appearance: { drawOrder: ['plotLines', 'axes', 'series'] },
                series: {
                    type: chartType,
                    renderOptions:
                        chartType === 'column' ? columnRenderOptions(graph.timestamps.length, chartWidth) : undefined,
                    lineWidth: 1,
                    width: 1,
                },
            },
            axes: {
                x: {
                    plotLines: [
                        ...visibleRangePlotLines(rows, graph),
                        ...(uncounted ?? []).map((value) => ({ value, color: '--g-color-base-generic-medium' })),
                    ],
                    // tick incr, format, then uPlot's per-unit overrides
                    values: [
                        [3600 * 24 * 365 * 1000, '{YYYY} {MMM}', null, null, null, null, null, null, 1],
                        [3600 * 24 * 28 * 1000, '{MMM}', null, null, null, null, null, null, 1],
                        [3600 * 24 * 1000, '{MMM} {DD}', null, null, null, null, null, null, 1],
                        [3600 * 1000, '{HH}:{mm}', null, null, null, null, null, null, 1],
                        [60 * 1000, '{HH}:{mm}', null, null, null, null, null, null, 1],
                        [1 * 1000, '{HH}:{mm}:{ss}', null, null, null, null, null, null, 1],
                        [0.001 * 1000, '{HH}:{mm}:{ss}.{fff}', null, null, null, null, null, null, 1],
                    ],
                },
            },
        }
    }, [graph, rows, chartType, chartWidth, renderTitle, uncounted])

    return (
        <Flex direction="column" gap="spacing-2">
            <Flex gap="spacing-4" alignItems="center">
                <SegmentedRadioGroup
                    size="s"
                    value={chartType}
                    onUpdate={(value) => setChartType(value as ChartType)}
                    qa="histogram-chart-type"
                >
                    {CHART_TYPES.map(({ value, icon: Icon, title }) => (
                        <SegmentedRadioGroup.Option key={value} value={value} title={title}>
                            {/* See .chartTypeIcon — an icon needs a wrapper here
                                or it rides high in the option. */}
                            <span className={styles.chartTypeIcon}>
                                <Icon />
                            </span>
                        </SegmentedRadioGroup.Option>
                    ))}
                </SegmentedRadioGroup>

                <Flex gap="spacing-1" alignItems="center">
                    <Text variant="body-1" color="secondary">
                        group by:
                    </Text>
                    <Text variant="body-1">{groupByLabel || '–'}</Text>
                </Flex>
                {actions && <div className={styles.actions}>{actions}</div>}
            </Flex>

            {/* The chart waits one frame for the measurement above, rather
                than initialising at zero width and immediately rebuilding. */}
            <div ref={containerRef} className={styles.chart} data-qa="explorer-histogram">
                {chartWidth > 0 && (
                    <TimeSeriesChart
                        id="explorer-histogram"
                        config={config}
                        timeZone={timeZone}
                        onSelect={onRangeSelect}
                    />
                )}
            </div>
        </Flex>
    )
}
