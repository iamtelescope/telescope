import type { SeverityRemapRule } from '@/api/sources'

/** The common spellings of each level. The server matches a pattern against the whole extracted value. */
export const DEFAULT_SEVERITY_REMAP: readonly SeverityRemapRule[] = [
    { pattern: 'trace', value: 'TRACE', case_insensitive: true },
    { pattern: 'debug', value: 'DEBUG', case_insensitive: true },
    { pattern: 'info|information', value: 'INFO', case_insensitive: true },
    { pattern: 'warn|warning', value: 'WARN', case_insensitive: true },
    { pattern: 'error|err', value: 'ERROR', case_insensitive: true },
    { pattern: 'crit|critical', value: 'CRITICAL', case_insensitive: true },
    { pattern: 'fatal', value: 'FATAL', case_insensitive: true },
]

/** The default rules whose pattern is not among `rules` yet. */
export function missingSeverityDefaults(rules: readonly SeverityRemapRule[]): SeverityRemapRule[] {
    const present = new Set(rules.map((rule) => rule.pattern.trim()))
    return DEFAULT_SEVERITY_REMAP.filter((rule) => !present.has(rule.pattern)).map((rule) => ({ ...rule }))
}
