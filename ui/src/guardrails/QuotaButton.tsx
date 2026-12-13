import { Button, Flex, Label, Popover, Progress, Text } from '@gravity-ui/uikit'
import { Speedometer } from '@gravity-ui/icons'

import type { GuardrailResource, Quota } from '@/api/guardrails'
import { counterLabel, fillLevel, formatDuration, fullestCounter, isRate } from './limitsMath'
import styles from './QuotaButton.module.css'

const PROGRESS_THEME = { ok: 'success', warning: 'warning', danger: 'danger' } as const

function where(r: GuardrailResource): string {
    return r.name ? `${r.kind} ${r.name}` : r.kind
}

const same = (a: GuardrailResource, b: GuardrailResource) => a.kind === b.kind && a.name === b.name

interface QuotaButtonProps {
    source: string
    quota: Quota | null
    /** Reads the quota again, for a hover or a click. */
    onPeek?: () => void
}

/**
 * Where the reader stands against the limits of this source. The bar is the
 * rate allowance with the least room left: concurrency is back at zero between
 * runs, so a bar of it would always read empty. The popover lists every limit.
 */
export function QuotaButton({ source, quota, onPeek }: QuotaButtonProps) {
    if (!quota) {
        return null
    }
    const fullest = fullestCounter(quota.counters.filter((c) => isRate(c.counter)))

    const content = (
        <Flex direction="column" gap="spacing-3" className={styles.content} qa="explorer-quota-popup">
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
            </Flex>
        </Flex>
    )

    return (
        <Popover content={content} trigger="click" placement="bottom-end">
            <Button
                view="flat"
                qa="explorer-quota"
                title="Your guardrails on this source"
                onMouseEnter={onPeek}
                onClick={onPeek}
            >
                <Button.Icon>
                    <Speedometer />
                </Button.Icon>
                <span className={styles.trigger}>
                    Rate limit:
                    {fullest ? (
                        <Progress
                            className={styles.bar}
                            size="m"
                            value={Math.min(100, (fullest.used / Math.max(1, fullest.limit)) * 100)}
                            theme={PROGRESS_THEME[fillLevel(fullest.used, fullest.limit)]}
                            text={`${fullest.used} / ${fullest.limit}`}
                            qa="explorer-quota-bar"
                        />
                    ) : (
                        <Text color="secondary">no rate limit</Text>
                    )}
                </span>
            </Button>
        </Popover>
    )
}
