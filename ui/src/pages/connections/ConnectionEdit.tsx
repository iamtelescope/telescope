import { useCallback, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Button, Flex, Loader, Text } from '@gravity-ui/uikit'
import { PlugConnection } from '@gravity-ui/icons'

import { canEdit, getConnection, type Connection } from '@/api/connections'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { AccessDenied } from '@/components/common/AccessDenied'
import { Page } from '@/components/layout/Page'
import { ConnectionWizard } from './ConnectionWizard'

export function ConnectionEdit() {
    const navigate = useNavigate()
    const { connectionSlug } = useParams()
    const slug = connectionSlug ?? ''

    const [connection, setConnection] = useState<Connection | null>(null)
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)

    const load = useCallback(
        async (signal?: AbortSignal) => {
            const response = await getConnection(slug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            if (!response.result || !response.data) {
                setNotFound(true)
                return
            }
            setConnection(response.data)
        },
        [slug],
    )

    useAbortableEffect((signal) => void load(signal), [load])

    const crumbs = [
        { text: 'Connections', href: '/connections', icon: PlugConnection },
        ...(connection ? [{ text: connection.name, href: `/connections/${slug}` }] : []),
        { text: 'Edit' },
    ]

    return (
        <Page crumbs={crumbs}>
            {loading ? (
                <Flex justifyContent="center" style={{ padding: 'var(--g-spacing-8)' }}>
                    <Loader size="m" />
                </Flex>
            ) : notFound || !connection ? (
                <Flex direction="column" gap="spacing-3" alignItems="flex-start">
                    <Text variant="body-2">Connection not found.</Text>
                    <Button view="outlined" onClick={() => navigate('/connections')}>
                        Back to connections
                    </Button>
                </Flex>
            ) : !canEdit(connection) ? (
                // Reachable by URL even though the Edit button is hidden. Said
                // once here rather than after a filled-in form is rejected.
                <AccessDenied message="You don't have permission to edit this connection." />
            ) : (
                <ConnectionWizard connection={connection} />
            )}
        </Page>
    )
}
