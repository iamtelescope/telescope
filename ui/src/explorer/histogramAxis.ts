import { DateTime } from 'luxon'

const SECOND = 1000
const MINUTE = 60 * SECOND
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

const FORMATS: [number, string][] = [
    [365 * DAY, 'yyyy MMM'],
    [28 * DAY, 'MMM'],
    [DAY, 'MMM dd'],
    [MINUTE, 'HH:mm'],
    [SECOND, 'HH:mm:ss'],
]

/** The format of the labels for a step between ticks, in milliseconds. */
export function timeAxisFormat(step: number): string {
    for (const [from, format] of FORMATS) {
        if (step >= from) {
            return format
        }
    }
    return 'HH:mm:ss.SSS'
}

/**
 * The labels of the time axis, as a function: yagr puts the axis options into
 * uPlot again on each update without the conversion uPlot does at the start,
 * so a table of formats there breaks the chart on the next draw.
 */
export function timeAxisLabels(timeZone: string) {
    return (_self: unknown, splits: number[], _axisIdx: number, _foundSpace: number, foundIncr: number) => {
        const format = timeAxisFormat(foundIncr)
        return splits.map((split) => DateTime.fromMillis(split, { zone: timeZone }).toFormat(format))
    }
}
