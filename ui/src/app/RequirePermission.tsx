import type { ReactNode } from 'react'
import { Lock } from '@gravity-ui/icons'

import { AccessDenied } from '@/components/common/AccessDenied'
import { Page } from '@/components/layout/Page'
import { useCurrentUser } from './BootstrapProvider'

interface RequirePermissionProps {
    /** A permission string as returned by whoami, e.g. 'global_read_user'; with a list, any one of them. */
    permission: string | string[]
    message?: string
    children: ReactNode
}

// Route-level gate. The server enforces every one of these endpoints too --
// this exists so an unauthorised user gets a clear page instead of a table that
// renders and then fails, and so each admin slice does not invent its own check.
export function RequirePermission({ permission, message, children }: RequirePermissionProps) {
    const user = useCurrentUser()

    const wanted = typeof permission === 'string' ? [permission] : permission
    if (!wanted.some((p) => user.permissions.includes(p))) {
        return (
            <Page crumbs={[{ text: 'Access denied', icon: Lock }]}>
                <AccessDenied message={message} />
            </Page>
        )
    }

    return <>{children}</>
}
