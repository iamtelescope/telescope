import { useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Button, Flex, Loader, Text } from '@gravity-ui/uikit'
import { Database } from '@gravity-ui/icons'

import { canEditSource, getSource, type Source } from '@/api/sources'
import { AccessDenied } from '@/components/common/AccessDenied'
import { Page } from '@/components/layout/Page'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { SourceWizard } from './SourceWizard'

export function SourceEdit() {
    const navigate = useNavigate()
    const { sourceSlug } = useParams()
    const [source, setSource] = useState<Source | null>(null)
    const [loading, setLoading] = useState(true)

    useAbortableEffect(
        (signal) => {
            if (!sourceSlug) {
                return
            }
            void getSource(sourceSlug, signal).then((response) => {
                if (response.aborted) {
                    return
                }
                setLoading(false)
                if (response.result && response.data) {
                    setSource(response.data)
                }
            })
        },
        [sourceSlug],
    )

    const crumbs = [
        { text: 'Sources', href: '/sources', icon: Database },
        { text: source?.name ?? sourceSlug ?? '…', href: source ? `/sources/${source.slug}` : undefined },
        { text: 'Edit' },
    ]

    if (loading) {
        return (
            <Page crumbs={crumbs}>
                <Flex justifyContent="center" style={{ padding: 'var(--g-spacing-8)' }}>
                    <Loader size="m" />
                </Flex>
            </Page>
        )
    }

    if (!source) {
        return (
            <Page crumbs={crumbs}>
                <Flex direction="column" gap="spacing-3" alignItems="flex-start">
                    <Text variant="body-2">Source not found.</Text>
                    <Button view="outlined" onClick={() => navigate('/sources')}>
                        Back to sources
                    </Button>
                </Flex>
            </Page>
        )
    }

    // The Edit button is already hidden without this, but the URL is reachable
    // directly. Filling in the whole wizard only to have Save rejected is a
    // worse way to learn it than being told up front.
    if (!canEditSource(source)) {
        return (
            <Page crumbs={crumbs}>
                <AccessDenied message="You don't have permission to edit this source." />
            </Page>
        )
    }

    return (
        <Page crumbs={crumbs}>
            <SourceWizard source={source} />
        </Page>
    )
}
