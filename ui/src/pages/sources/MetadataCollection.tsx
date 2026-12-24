import { DefinitionList, Flex, Label, Text } from '@gravity-ui/uikit'

import type { MetadataStatus } from '@/api/explorer'
import type { CollectionStatus } from '@/api/sources'
import { Timestamp } from '@/components/common/Timestamp'
import { Section } from '@/components/layout/Section'
import { sinceText } from '@/explorer/collectorStatus'

/**
 * The health of a source's background collection, on the source's own page.
 *
 * The explorer says the same thing, but only while it is wrong and only to
 * somebody running a query. This is where you can see that a collector has been
 * down for a day BEFORE anyone complains about stale pods — and it is readable
 * by anyone with `read` on the source, including people who never query it.
 */
export function MetadataCollection({
    status,
    lease,
}: {
    status: MetadataStatus
    /** The server process that collects; it arrives with the table of contexts. */
    lease?: CollectionStatus['lease']
}) {
    return (
        <Section title="Metadata collection">
            <DefinitionList responsive>
                <DefinitionList.Item name="Collector">
                    <Flex gap="spacing-2" alignItems="center" wrap>
                        <Label theme={collectorTheme(status.collector)} size="s">
                            {collectorText(status.collector)}
                        </Label>
                        {status.collector !== 'absent' && (
                            <Text variant="body-1" color="secondary">
                                last reported {sinceText(status.collector_seen_at)}
                            </Text>
                        )}
                    </Flex>
                </DefinitionList.Item>

                <DefinitionList.Item name="Contexts">
                    <Flex gap="spacing-2" alignItems="center" wrap>
                        <Text variant="body-1">
                            {status.ready_contexts} of {status.total_contexts} collected
                        </Text>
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
                </DefinitionList.Item>

                {lease && (
                    <DefinitionList.Item name="Collected by">
                        <Text variant="body-1" qa="collection-lease-owner">
                            {lease.owner}
                        </Text>
                    </DefinitionList.Item>
                )}
                {lease && (
                    <DefinitionList.Item name="Lease renewed">
                        <Timestamp value={lease.renewed_at} relative />
                    </DefinitionList.Item>
                )}
            </DefinitionList>
        </Section>
    )
}

function collectorText(collector: MetadataStatus['collector']): string {
    switch (collector) {
        case 'running':
            return 'Running'
        case 'stale':
            return 'Stopped'
        default:
            return 'Not running'
    }
}

function collectorTheme(collector: MetadataStatus['collector']): 'success' | 'warning' | 'danger' {
    switch (collector) {
        case 'running':
            return 'success'
        case 'stale':
            return 'warning'
        // Nothing has ever claimed the source, so it will never become ready on
        // its own -- a worse state than a collector that merely stopped.
        default:
            return 'danger'
    }
}
