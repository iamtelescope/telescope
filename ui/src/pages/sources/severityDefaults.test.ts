import { describe, expect, it } from 'vitest'

import { SEVERITY_LEVELS } from '@/api/sources'
import { DEFAULT_SEVERITY_REMAP, missingSeverityDefaults } from './severityDefaults'

/** As the server applies a rule: the whole value, the first rule that matches. */
function remap(value: string): string {
    const rule = DEFAULT_SEVERITY_REMAP.find((r) =>
        new RegExp(`^(?:${r.pattern})$`, r.case_insensitive ? 'i' : '').test(value),
    )
    return rule?.value ?? value
}

describe('DEFAULT_SEVERITY_REMAP', () => {
    it('maps the common spellings in any case', () => {
        expect(['info', 'Information', 'WARNING', 'warn', 'Err', 'error', 'crit', 'CRITICAL'].map(remap)).toEqual([
            'INFO',
            'INFO',
            'WARN',
            'WARN',
            'ERROR',
            'ERROR',
            'CRITICAL',
            'CRITICAL',
        ])
    })

    it('maps only onto known levels', () => {
        for (const rule of DEFAULT_SEVERITY_REMAP) {
            expect(SEVERITY_LEVELS).toContain(rule.value)
        }
    })
})

describe('missingSeverityDefaults', () => {
    it('gives the whole set for an empty list', () => {
        expect(missingSeverityDefaults([])).toEqual(DEFAULT_SEVERITY_REMAP)
    })

    it('leaves out a pattern that is there, whatever it maps to', () => {
        const missing = missingSeverityDefaults([{ pattern: ' fatal ', value: 'ERROR', case_insensitive: false }])
        expect(missing).toHaveLength(DEFAULT_SEVERITY_REMAP.length - 1)
        expect(missing.map((rule) => rule.pattern)).not.toContain('fatal')
    })

    it('gives nothing once all are there', () => {
        expect(missingSeverityDefaults(DEFAULT_SEVERITY_REMAP)).toEqual([])
    })
})
