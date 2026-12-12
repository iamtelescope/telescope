import { useCallback, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Flex, Loader, Text } from '@gravity-ui/uikit'
import { PersonsLock } from '@gravity-ui/icons'

import { getGroup, renameGroup, type RbacGroup } from '@/api/rbac'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { Page } from '@/components/layout/Page'
import { GroupForm } from './GroupForm'

export function RbacGroupEdit() {
    const navigate = useNavigate()
    const { groupSlug: slug = '' } = useParams()

    const [group, setGroup] = useState<RbacGroup | null>(null)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)

    const load = useCallback(
        async (signal?: AbortSignal) => {
            const response = await getGroup(slug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setNotFound(true)
                return
            }
            setGroup(response.data)
        },
        [slug],
    )

    useAbortableEffect((signal) => void load(signal), [load])

    const crumbs = [
        { text: 'Groups', href: '/rbac/groups', icon: PersonsLock },
        ...(group ? [{ text: group.name, href: `/rbac/groups/${slug}` }] : []),
        { text: 'Edit' },
    ]

    return (
        <Page crumbs={crumbs}>
            {loading ? (
                <Flex justifyContent="center" style={{ padding: 'var(--g-spacing-8)' }}>
                    <Loader size="m" />
                </Flex>
            ) : notFound || !group ? (
                <Text variant="body-2">Group not found.</Text>
            ) : (
                <GroupForm
                    initialSlug={group.slug}
                    initialName={group.name}
                    submitText="Save"
                    onSubmit={({ name }) => renameGroup(slug, name)}
                    onSuccess={() => navigate(`/rbac/groups/${slug}`)}
                    onCancel={() => navigate(`/rbac/groups/${slug}`)}
                />
            )}
        </Page>
    )
}
