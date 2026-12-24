import { useState } from 'react'

import {
    joinContextFilter,
    splitContextFilter,
    toggleContext,
    type ContextFilterParts,
    type ContextPick,
} from './contextFilter'

/**
 * The context filter of the form in its parts. The parts are state and not read
 * from the filter each time: text typed in the editor must stay there, also
 * when it looks like a list of picked contexts.
 */
export function useContextFilter(filter: string, onChange: (filter: string) => void) {
    const [last, setLast] = useState<ContextFilterParts>(() => splitContextFilter(filter))
    const parts = joinContextFilter(last) === filter ? last : splitContextFilter(filter)

    const change = (next: ContextFilterParts) => {
        setLast(next)
        onChange(joinContextFilter(next))
    }

    return {
        ...parts,
        setText: (text: string) => change({ ...parts, text }),
        toggle: (pick: ContextPick, name: string) => change(toggleContext(parts, pick, name)),
    }
}

export type ContextFilterEdit = ReturnType<typeof useContextFilter>
