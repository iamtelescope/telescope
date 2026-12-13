import { createContext, use, useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { ThemeProvider } from '@gravity-ui/uikit'

import { readStorage, writeStorage } from './storage'

export type Theme = 'light' | 'dark'
/** What the user chose. 'system' follows the OS and is the default. */
export type ThemePreference = 'system' | Theme

const STORAGE_KEY = 'telescope-theme'
const DARK_QUERY = '(prefers-color-scheme: dark)'

function systemTheme(): Theme {
    return window.matchMedia(DARK_QUERY).matches ? 'dark' : 'light'
}

function readStoredPreference(): ThemePreference {
    const stored = readStorage(STORAGE_KEY)
    return stored === 'light' || stored === 'dark' ? stored : 'system'
}

interface ThemeControl {
    /** The theme actually in effect. */
    theme: Theme
    /** What the user selected, which may be 'system'. */
    preference: ThemePreference
    setPreference: (next: ThemePreference) => void
}

const ThemeControlContext = createContext<ThemeControl | null>(null)

export function useThemeControl(): ThemeControl {
    const value = use(ThemeControlContext)
    if (!value) {
        throw new Error('useThemeControl must be used inside AppThemeProvider')
    }
    return value
}

// Owns the theme so the selector in the settings panel and the Gravity
// ThemeProvider that applies it are backed by one piece of state.
export function AppThemeProvider({ children }: { children: ReactNode }) {
    const [preference, setPreferenceState] = useState<ThemePreference>(readStoredPreference)
    const [system, setSystem] = useState<Theme>(systemTheme)

    useEffect(() => {
        const media = window.matchMedia(DARK_QUERY)
        const onChange = (event: MediaQueryListEvent) => setSystem(event.matches ? 'dark' : 'light')
        media.addEventListener('change', onChange)
        return () => media.removeEventListener('change', onChange)
    }, [])

    const setPreference = useCallback((next: ThemePreference) => {
        // 'system' is stored as an empty value, so only an explicit override is
        // ever persisted and readStoredPreference falls back to 'system'.
        writeStorage(STORAGE_KEY, next === 'system' ? '' : next)
        setPreferenceState(next)
    }, [])

    const theme = preference === 'system' ? system : preference

    const control = useMemo(() => ({ theme, preference, setPreference }), [theme, preference, setPreference])

    return (
        <ThemeControlContext value={control}>
            <ThemeProvider theme={theme}>{children}</ThemeProvider>
        </ThemeControlContext>
    )
}
