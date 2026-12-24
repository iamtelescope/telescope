import { useCallback } from 'react'

import { canGrantSource, grantSourceRole, listSourceRoleBindings, revokeSourceRole, type Source } from '@/api/sources'
import { unmanageRoleBinding } from '@/api/unmanage'
import { AccessControl, type RoleBindingListParams, type Subject } from '@/components/rbac/AccessControl'

export function SourceAccessControl({ source }: { source: Source }) {
    const list = useCallback(
        (params: RoleBindingListParams, signal?: AbortSignal) => listSourceRoleBindings(source.slug, params, signal),
        [source.slug],
    )
    const grant = useCallback(
        (subject: Subject, role: string) => grantSourceRole(source.slug, subject, role),
        [source.slug],
    )
    const revoke = useCallback(
        (subject: Subject, role: string) => revokeSourceRole(source.slug, subject, role),
        [source.slug],
    )
    const unmanage = useCallback(
        (subject: Subject, role: string) => unmanageRoleBinding('sources', source.slug, subject, role),
        [source.slug],
    )

    return (
        <AccessControl
            editable={canGrantSource(source)}
            roleKind="source"
            object={source.slug}
            list={list}
            grant={grant}
            revoke={revoke}
            unmanage={unmanage}
        />
    )
}
