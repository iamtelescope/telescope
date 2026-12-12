import { Label } from '@gravity-ui/uikit'

import { formatDateTime } from '@/app/datetime'
import type { RbacUser } from '@/api/rbac'

type InviteUser = Pick<RbacUser, 'pending' | 'invite_expired' | 'invite_expires_at'>

/**
 * Whether the invite is still redeemable is the server's call, not the
 * browser's: `invite_expired` is decided against the server clock, and the
 * date is only ever shown, never compared.
 */
export function InviteLabel({ user }: { user: InviteUser }) {
    if (!user.pending) {
        return null
    }
    if (user.invite_expired) {
        return <Label theme="danger">Invite expired</Label>
    }
    return <Label theme="info">Invite pending</Label>
}

export function inviteExpiryText(user: InviteUser): string | null {
    if (!user.pending || !user.invite_expires_at) {
        return null
    }
    const when = formatDateTime(user.invite_expires_at)
    return user.invite_expired ? `Expired ${when}` : `Expires ${when}`
}
