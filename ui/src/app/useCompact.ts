import { useCallback, useState } from 'react'

import { readStorage, writeStorage } from './storage'

const STORAGE_KEY = 'sidebarCollapsed'

function readStoredCompact(): boolean {
    const stored = readStorage(STORAGE_KEY)
    if (stored === null) {
        return false
    }
    try {
        return Boolean(JSON.parse(stored))
    } catch {
        return false
    }
}

export function useCompact() {
    const [compact, setCompactState] = useState<boolean>(readStoredCompact)

    const setCompact = useCallback((next: boolean) => {
        writeStorage(STORAGE_KEY, JSON.stringify(next))
        setCompactState(next)
    }, [])

    return { compact, setCompact }
}
