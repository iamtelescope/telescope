import { Label, Text } from '@gravity-ui/uikit'

import { Timestamp } from '@/components/common/Timestamp'
import type { RbacUser } from '@/api/rbac'

type InviteUser = Pick<RbacUser, 'pending' | 'invite_expired'>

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

export function InviteExpiry({ at, expired }: { at: string; expired: boolean }) {
    return (
        <Text color={expired ? 'danger' : 'primary'}>
            {expired ? 'Expired' : 'Expires'} <Timestamp value={at} />
        </Text>
    )
}
