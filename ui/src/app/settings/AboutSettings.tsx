import { useState } from 'react'
import { Alert, ClipboardButton, DefinitionList, Flex, Skeleton, Text } from '@gravity-ui/uikit'

import { fetchVersion, type BuildInfo } from '@/api/version'
import { useAbortableEffect } from '@/app/useAbortableEffect'

interface LoadError {
    title: string
    detail: string
}

// What this installation is running. Readable by any signed-in user: it is the
// first thing a bug report needs, and `latest` is not an answer.
export function AboutSettings() {
    const [build, setBuild] = useState<BuildInfo | null>(null)
    const [error, setError] = useState<LoadError | null>(null)

    useAbortableEffect((signal) => {
        void fetchVersion(signal).then((response) => {
            if (response.aborted) {
                return
            }
            if (response.result && response.data) {
                setBuild(response.data)
                return
            }
            // The envelope already separates "nobody answered" from "the server
            // said no", and they need different things from the reader: one is
            // an outage, the other is a reply worth quoting.
            setError({
                title: response.transportError ? 'Telescope did not answer' : 'Telescope could not report its version',
                detail: response.errors.join(' ') || 'No reason given.',
            })
        })
    }, [])

    if (error) {
        return <Alert theme="danger" title={error.title} message={error.detail} />
    }
    if (!build) {
        return <Skeleton style={{ height: 48 }} />
    }

    return (
        <DefinitionList responsive>
            <DefinitionList.Item name="Version">{build.version}</DefinitionList.Item>
            <DefinitionList.Item name="Commit">
                <Flex gap="spacing-2" alignItems="center">
                    <Text variant="code-inline-1">{build.commit}</Text>
                    <ClipboardButton text={build.commit} size="s" />
                </Flex>
            </DefinitionList.Item>
        </DefinitionList>
    )
}
