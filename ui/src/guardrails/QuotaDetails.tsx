import { Flex, Label, Progress, Text } from '@gravity-ui/uikit'

import type { GuardrailResource, Quota } from '@/api/guardrails'
import { counterLabel, fillLevel, formatDuration, isRate, streamBytesText } from './limitsMath'

const PROGRESS_THEME = { ok: 'success', warning: 'warning', danger: 'danger' } as const

function where(r: GuardrailResource): string {
    return r.name ? `${r.kind} ${r.name}` : r.kind
}

const same = (a: GuardrailResource, b: GuardrailResource) => a.kind === b.kind && a.name === b.name

/** Where the reader stands against every limit of this source. */
export function QuotaDetails({ source, quota }: { source: string; quota: Quota }) {
    return (
        <Flex direction="column" gap="spacing-3" qa="explorer-quota">
            <Text variant="subheader-2">Your guardrails on {source}</Text>
            {quota.personal.length > 0 && (
                <Text color="secondary" qa="explorer-quota-personal">
                    You have an override on {quota.personal.map(where).join(' and ')}: your per-user limits there are
                    your own.
                </Text>
            )}
            {quota.counters.length === 0 && <Text color="secondary">No limit on queries is set.</Text>}
            {quota.counters.map((c) => (
                <Flex key={`${c.resource.kind}:${c.counter}`} direction="column" gap="spacing-1">
                    <Flex justifyContent="space-between" gap="spacing-3">
                        <Flex gap="spacing-1" alignItems="center">
                            <Text>
                                {counterLabel(c.counter)}
                                {isRate(c.counter) && c.period_ms ? ` (${formatDuration(c.period_ms)})` : ''}
                            </Text>
                            {c.counter.endsWith('_per_user') && quota.personal.some((p) => same(p, c.resource)) && (
                                <Label size="xs" theme="info">
                                    yours
                                </Label>
                            )}
                        </Flex>
                        <Text>
                            {c.used} / {c.limit}
                        </Text>
                    </Flex>
                    <Progress
                        size="xs"
                        value={Math.min(100, (c.used / Math.max(1, c.limit)) * 100)}
                        theme={PROGRESS_THEME[fillLevel(c.used, c.limit)]}
                    />
                    <Text variant="caption-2" color="secondary">
                        on {where(c.resource)}
                        {isRate(c.counter) && c.reset_in_ms
                            ? `, back in full in ${formatDuration(Math.ceil(c.reset_in_ms / 1000) * 1000)}`
                            : ''}
                    </Text>
                </Flex>
            ))}
            <Flex direction="column" gap="spacing-1">
                <Text>
                    Timeout: {formatDuration(quota.timeout_ms)}{' '}
                    <Text as="span" color="secondary">
                        on {where(quota.timeout_from)}
                    </Text>
                </Text>
                {quota.max_time_range_ms !== null && quota.max_time_range_from && (
                    <Text>
                        Longest time range: {formatDuration(quota.max_time_range_ms)}{' '}
                        <Text as="span" color="secondary">
                            on {where(quota.max_time_range_from)}
                        </Text>
                    </Text>
                )}
                {quota.max_stream_bytes_per_minute && (
                    <Text>
                        Live stream data: {streamBytesText(quota.max_stream_bytes_per_minute.value)}{' '}
                        <Text as="span" color="secondary">
                            on {where(quota.max_stream_bytes_per_minute.from)}
                        </Text>
                    </Text>
                )}
                {quota.max_stream_targets && (
                    <Text>
                        Containers per live stream: {quota.max_stream_targets.value}{' '}
                        <Text as="span" color="secondary">
                            on {where(quota.max_stream_targets.from)}
                        </Text>
                    </Text>
                )}
            </Flex>
        </Flex>
    )
}
