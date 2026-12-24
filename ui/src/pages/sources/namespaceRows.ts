import type { ContextNamespaces } from '@/api/sources'
import { matchesSearch } from '@/pages/connections/contextFilter'

/** The contexts and, in them, the namespaces that a search keeps. */
export function searchNamespaces(contexts: ContextNamespaces[], search: string): ContextNamespaces[] {
    if (search.trim() === '') {
        return contexts
    }
    return contexts.flatMap((row) => {
        if (matchesSearch([row.context, row.error ?? ''], search)) {
            return [row]
        }
        const namespaces = row.namespaces.filter((name) => matchesSearch([row.context, name], search))
        return namespaces.length > 0 ? [{ ...row, namespaces }] : []
    })
}
