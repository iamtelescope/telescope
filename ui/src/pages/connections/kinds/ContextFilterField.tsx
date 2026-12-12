import { useMemo } from 'react'

import type { MatchedContext } from '@/api/connections'
import { FlyqlFilterField, type FlyqlColumnValues } from '@/components/form/FlyqlFilterField'

/**
 * The columns a kubeconfig context exposes to the filter -- the same four the
 * server matches on (see contextToMap in the kubernetes datasource).
 */
const CONTEXT_KEYS: (keyof MatchedContext)[] = ['name', 'cluster', 'user', 'namespace']

interface ContextFilterFieldProps {
    value: string
    onChange: (value: string) => void
    error?: string
    /** From the last test; feeds real values into value autocomplete. */
    contexts?: MatchedContext[]
}

export function ContextFilterField({ value, onChange, error, contexts }: ContextFilterFieldProps) {
    const values = useMemo<FlyqlColumnValues>(() => {
        const out: FlyqlColumnValues = {}
        for (const key of CONTEXT_KEYS) {
            out[key] = [...new Set((contexts ?? []).map((c) => c[key]).filter(Boolean))].sort()
        }
        return out
    }, [contexts])

    return (
        <FlyqlFilterField
            label="Context FlyQL filter"
            value={value}
            onChange={onChange}
            columns={CONTEXT_KEYS as string[]}
            values={values}
            error={error}
            placeholder='(name ~ "staging" or name ~ "development") and not name ~ "production"'
        />
    )
}
