import { useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { Flex, Loader } from '@gravity-ui/uikit'
import { Key } from '@gravity-ui/icons'

import { createRole, getRole, roleHref, type RoleInput } from '@/api/roles'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { Page } from '@/components/layout/Page'
import { RoleForm } from './RoleForm'

const blank: Omit<RoleInput, 'slug'> = { kind: 'source', name: '', description: '', permissions: [] }

/** A new role, empty or -- with `?from=<kind>/<slug>` -- a copy of an existing one, built-in roles included. */
export function RbacRoleNew() {
    const navigate = useNavigate()
    const [params] = useSearchParams()
    const from = params.get('from') ?? ''
    const [initial, setInitial] = useState<Omit<RoleInput, 'slug'> | null>(from ? null : blank)

    useAbortableEffect(
        (signal) => {
            if (!from) {
                return
            }
            const [kind, slug] = from.split('/')
            void getRole(kind ?? '', slug ?? '', signal).then((r) => {
                if (r.aborted) {
                    return
                }
                setInitial(
                    r.result && r.data
                        ? {
                              kind: r.data.type,
                              name: `${r.data.name} copy`,
                              description: r.data.description,
                              permissions: r.data.permissions,
                          }
                        : blank,
                )
            })
        },
        [from],
    )

    return (
        <Page
            crumbs={[{ text: 'Roles', href: '/rbac/roles', icon: Key }, { text: from ? 'Duplicate role' : 'New role' }]}
        >
            {initial === null ? (
                <Flex justifyContent="center" style={{ padding: 'var(--g-spacing-8)' }}>
                    <Loader size="m" />
                </Flex>
            ) : (
                <RoleForm
                    initial={initial}
                    submitText="Create"
                    onSubmit={createRole}
                    onSuccess={(role) => navigate(roleHref(role.type, role.slug))}
                    onCancel={() => navigate('/rbac/roles')}
                />
            )}
        </Page>
    )
}
