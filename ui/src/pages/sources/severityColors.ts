const UNKNOWN = '#d568fb'
const FATAL = '#e3554c'
const ERROR = FATAL
const WARN = '#edb359'
const INFO = '#9bcce4'
const DEBUG = '#60ac53'
const TRACE = '#009aa3'

/** Handed out to severities that are not in the table below. */
const PALETTE = [
    '#2caffe',
    '#544fc5',
    '#00e272',
    '#fe6a35',
    '#6b8abc',
    '#2ee0ca',
    UNKNOWN,
    FATAL,
    WARN,
    INFO,
    DEBUG,
    TRACE,
]

const SEVERITY_COLORS: Record<string, string> = {
    UNKNOWN,
    FATAL,
    ERROR,
    WARN,
    WARNING: WARN,
    INFO,
    DEBUG,
    TRACE,
    EMERGENCY: FATAL,
    VERBOSE: TRACE,
    AUDIT: INFO,
    SUCCESS: DEBUG,
    OK: DEBUG,
    FAILURE: ERROR,
    PANIC: FATAL,
    EXCEPTION: FATAL,
    CRIT: FATAL,
    CRITICAL: ERROR,
    CONFIG: INFO,
    INFORMATIONAL: INFO,
    NOTICE: INFO,
    NORMAL: INFO,
    O: FATAL,
    0: FATAL,
    1: ERROR,
    2: ERROR,
    3: ERROR,
    4: WARN,
    5: INFO,
    6: DEBUG,
    7: TRACE,
}

/**
 * Unrecognised severities get a distinct colour rather than all collapsing onto
 * one. Assignment is remembered so a given value keeps its colour for the life
 * of the page -- two rows with the same custom level always match.
 */
const assigned = new Map<string, string>()
let nextIndex = 0

export function severityColor(level: string): string {
    const key = String(level).toUpperCase()
    const known = SEVERITY_COLORS[key]
    if (known !== undefined) {
        return known
    }
    const seen = assigned.get(key)
    if (seen !== undefined) {
        return seen
    }
    const color = PALETTE[nextIndex]
    nextIndex = (nextIndex + 1) % PALETTE.length
    assigned.set(key, color)
    return color
}

/**
 * Black or white text for a severity swatch, by perceived luminance. The
 * palette is fixed and theme-independent, so a Gravity token cannot do this.
 */
export function contrastColor(hex: string): string {
    const value = hex.replace(/^#/, '')
    const r = parseInt(value.slice(0, 2), 16)
    const g = parseInt(value.slice(2, 4), 16)
    const b = parseInt(value.slice(4, 6), 16)
    const luma = 0.2126 * r + 0.7152 * g + 0.0722 * b
    return luma > 150 ? 'black' : 'white'
}
