import { DateTime } from 'luxon'

import type { WindowState, WindowStatus } from './windowedGraph'

export const STATUS_TEXT: Record<WindowStatus, string> = {
    pending: 'not counted',
    running: 'counting',
    done: 'counted',
    failed: 'failed',
}

/** 40 ms, and from a second up 1.2 s. */
export function formatTook(ms: number): string {
    const whole = Math.max(1, Math.round(ms))
    return whole < 1000 ? `${whole} ms` : `${(ms / 1000).toFixed(1)} s`
}

const UNITS: [string, number][] = [
    ['d', 86_400],
    ['h', 3_600],
    ['m', 60],
    ['s', 1],
]

/** 1 d 16 h 30 m -- every unit that is not zero, to the second. */
export function formatSpan(ms: number): string {
    let rest = Math.round(ms / 1000)
    const parts: string[] = []
    for (const [unit, seconds] of UNITS) {
        const count = Math.floor(rest / seconds)
        if (count > 0) {
            parts.push(`${count} ${unit}`)
            rest -= count * seconds
        }
    }
    return parts.join(' ') || '< 1 s'
}

/** 3 h 15 m -- the two largest units, the second one rounded: for a place with little room. */
export function formatRoughSpan(ms: number): string {
    const seconds = Math.round(ms / 1000)
    const first = UNITS.findIndex(([, size]) => seconds >= size)
    if (first < 0 || first === UNITS.length - 1) {
        return formatSpan(ms)
    }
    const step = UNITS[first + 1][1]
    return formatSpan(Math.round(seconds / step) * step * 1000)
}

export const formatCount = (count: number) => count.toLocaleString('en-US')

export function windowRange(window: WindowState, timeZone: string): string {
    const at = (ms: number) => DateTime.fromMillis(ms, { zone: timeZone }).toFormat('yyyy-MM-dd HH:mm:ss')
    return `${at(window.from)} – ${at(window.to)}`
}

export function describeWindow(window: WindowState, timeZone: string): string {
    const took = window.tookMs === undefined ? '' : `, ${formatTook(window.tookMs)}`
    return `${windowRange(window, timeZone)}: ${STATUS_TEXT[window.status]}${took}`
}
