import { createContext, use, useCallback, useState, type ReactNode } from 'react'
import { Button, Flex, Loader, Text } from '@gravity-ui/uikit'

import { fetchCurrentUser } from '@/api/auth'
import { fetchConfig } from '@/api/config'
import { defaultConfig, type AppConfig, type User } from '@/api/types'
import { withBase } from './basePath'
import { useAbortableEffect } from './useAbortableEffect'

interface Bootstrap {
    user: User
    config: AppConfig
}

const BootstrapContext = createContext<Bootstrap | null>(null)

export function useCurrentUser(): User {
    const value = use(BootstrapContext)
    if (!value) {
        throw new Error('useCurrentUser must be used inside BootstrapProvider')
    }
    return value.user
}

export function useAppConfig(): AppConfig {
    const value = use(BootstrapContext)
    if (!value) {
        throw new Error('useAppConfig must be used inside BootstrapProvider')
    }
    return value.config
}

type Status =
    | { kind: 'loading' }
    | { kind: 'ready'; value: Bootstrap }
    | { kind: 'unavailable'; errors: string[]; limited?: boolean }

// The app never renders a shell for an anonymous visitor: whoami is the gate,
// and an anonymous result hands the browser to the server-rendered /login page,
// which is the only login UI Telescope has. A server that is merely unreachable
// must NOT trigger that redirect -- /login lives on the same dead server, so
// redirecting would strand the user on a proxy error page.
export function BootstrapProvider({ children }: { children: ReactNode }) {
    const [status, setStatus] = useState<Status>({ kind: 'loading' })
    const [attempt, setAttempt] = useState(0)

    const retry = useCallback(() => {
        setStatus({ kind: 'loading' })
        setAttempt((n) => n + 1)
    }, [])

    useAbortableEffect(
        (signal) => {
            const load = async () => {
                const [auth, config] = await Promise.all([fetchCurrentUser(signal), fetchConfig(signal)])
                if (signal.aborted) {
                    return
                }
                if (auth.status === 'anonymous') {
                    const here = window.location.pathname + window.location.search
                    window.location.assign(`${withBase('/login')}?next=${encodeURIComponent(here)}`)
                    return
                }
                if (auth.status === 'unavailable') {
                    setStatus({ kind: 'unavailable', errors: auth.errors, limited: auth.limited })
                    return
                }
                setStatus({ kind: 'ready', value: { user: auth.user, config: config ?? defaultConfig } })
            }

            // fetchCurrentUser/fetchConfig never reject by contract, but a bug in
            // either would otherwise leave the spinner up forever.
            void load().catch((err: unknown) => {
                if (!signal.aborted) {
                    setStatus({ kind: 'unavailable', errors: [err instanceof Error ? err.message : String(err)] })
                }
            })
        },
        [attempt],
    )

    if (status.kind === 'loading') {
        return (
            // Loader, not Spin: the same mark the breadcrumb loader uses, so
            // the app's one "working" signal looks the same from the first
            // frame to the last.
            <Flex height="100vh" alignItems="center" justifyContent="center">
                <Loader size="l" />
            </Flex>
        )
    }

    if (status.kind === 'unavailable') {
        return (
            <Flex direction="column" gap="spacing-4" alignItems="center" justifyContent="center" height="100vh">
                <Text variant="header-1" qa="bootstrap-error">
                    {status.limited ? 'Too many requests' : 'Telescope is unreachable'}
                </Text>
                {status.errors.length > 0 && (
                    <Text variant="body-1" color="secondary">
                        {status.errors.join(', ')}
                    </Text>
                )}
                <Button view="action" size="l" onClick={retry}>
                    Retry
                </Button>
            </Flex>
        )
    }

    return <BootstrapContext value={status.value}>{children}</BootstrapContext>
}
