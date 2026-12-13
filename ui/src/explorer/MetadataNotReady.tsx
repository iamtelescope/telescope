import { useState } from 'react'
import { Dialog, Flex, Icon, Label, PlaceholderContainer, Progress, Spin, Text } from '@gravity-ui/uikit'
import { TriangleExclamation } from '@gravity-ui/icons'

import type { MetadataStatus } from '@/api/explorer'
import { sinceText } from './collectorStatus'
import styles from './MetadataNotReady.module.css'

interface MetadataNotReadyProps {
    status: MetadataStatus
}

/**
 * A Kubernetes source is served entirely from metadata collected in the
 * background, so until that first collection lands there is nothing to query.
 * The explorer is replaced rather than merely warned over: an empty namespace
 * list and an empty result set are indistinguishable from "nothing matched",
 * which is the wrong conclusion to let someone draw.
 *
 * Waiting and abandoned are told apart, because they need opposite things from
 * the reader. A spinner over a source no collector has claimed is a lie that
 * never resolves: it says "any moment now" while nothing whatsoever is
 * happening, and the person waits instead of going to look at their poller.
 */
export function MetadataNotReady({ status }: MetadataNotReadyProps) {
    const [detailsOpen, setDetailsOpen] = useState(false)

    const { ready_contexts: readyCount, total_contexts: totalCount } = status
    const percent = totalCount > 0 ? Math.round((readyCount / totalCount) * 100) : 0
    const hasDetails = status.pending_total > 0 || status.failed_total > 0
    const collecting = status.collector === 'running'

    return (
        <div className={styles.root} data-qa="metadata-not-ready">
            <PlaceholderContainer
                size="m"
                align="center"
                direction="column"
                image={collecting ? <Spin size="l" /> : <Icon data={TriangleExclamation} size={36} />}
                title={collecting ? 'This source is not ready yet' : 'Nothing is collecting this source'}
                description={
                    collecting
                        ? 'Collecting Kubernetes metadata in the background.'
                        : status.collector === 'stale'
                          ? `The collector stopped ${sinceText(status.collector_seen_at)}, before this source was ready. Nothing will change until it comes back.`
                          : status.collector === 'unknown'
                            ? "The collector's status could not be read, so whether this source is being collected is unknown."
                            : 'No collector has claimed this source, so its metadata will never be gathered. Check that a poller is running.'
                }
                actions={
                    hasDetails
                        ? [{ text: 'View details', view: 'outlined', onClick: () => setDetailsOpen(true) }]
                        : undefined
                }
                content={
                    <Flex direction="column" gap="spacing-3" alignItems="center" className={styles.content}>
                        {/* The progress bar is a promise of movement, so it is
                            only shown while something is actually moving. */}
                        {collecting && totalCount > 0 && (
                            <Flex direction="column" gap="spacing-1" className={styles.progress}>
                                <Progress value={percent} size="s" />
                                <Text variant="caption-2" color="secondary">
                                    {readyCount} of {totalCount} contexts ready
                                </Text>
                            </Flex>
                        )}

                        <Flex gap="spacing-2" wrap justifyContent="center">
                            {status.pending_total > 0 && (
                                <Label theme="info" size="s">
                                    {status.pending_total} pending
                                </Label>
                            )}
                            {status.failed_total > 0 && (
                                <Label theme="danger" size="s">
                                    {status.failed_total} unreachable
                                </Label>
                            )}
                        </Flex>
                    </Flex>
                }
            />

            <Dialog open={detailsOpen} onOpenChange={(next) => !next && setDetailsOpen(false)} maxWidth="m" fullWidth>
                <Dialog.Header caption="Metadata collection" />
                <Dialog.Body>
                    <Flex direction="column" gap="spacing-4" className={styles.list}>
                        {status.failed_total > 0 && (
                            <Flex direction="column" gap="spacing-2">
                                <Text variant="subheader-1">Unreachable contexts</Text>
                                {status.failed.map((issue) => (
                                    <div key={issue.context} className={styles.issue}>
                                        <Text variant="body-2">{issue.context}</Text>
                                        <Text variant="caption-2" color="danger">
                                            {issue.error}
                                        </Text>
                                    </div>
                                ))}
                                {status.failed_total > status.failed.length && (
                                    <Text variant="caption-2" color="secondary">
                                        and {status.failed_total - status.failed.length} more
                                    </Text>
                                )}
                            </Flex>
                        )}

                        {status.pending_total > 0 && (
                            <Flex direction="column" gap="spacing-2">
                                <Text variant="subheader-1">Still collecting</Text>
                                {status.pending.map((name) => (
                                    <Text key={name} variant="body-2">
                                        {name}
                                    </Text>
                                ))}
                                {status.pending_total > status.pending.length && (
                                    <Text variant="caption-2" color="secondary">
                                        and {status.pending_total - status.pending.length} more
                                    </Text>
                                )}
                            </Flex>
                        )}
                    </Flex>
                </Dialog.Body>
                <Dialog.Footer textButtonApply="Close" onClickButtonApply={() => setDetailsOpen(false)} />
            </Dialog>
        </div>
    )
}
