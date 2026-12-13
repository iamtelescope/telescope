import { useMemo } from 'react'
import { Flex, Select, Text } from '@gravity-ui/uikit'

import type { ContextColumnsData } from '@/api/explorer'
import styles from './ContextColumns.module.css'

/** Green when running, red when dead, grey for everything in between. */
function statusTheme(status: string): string {
    if (status === 'running') {
        return 'var(--g-color-text-positive)'
    }
    if (status === 'dead') {
        return 'var(--g-color-text-danger)'
    }
    return 'var(--g-color-text-hint)'
}

interface DockerContextColumnsProps {
    value: Record<string, string>
    onChange: (name: string, value: string) => void
    data: ContextColumnsData | null
}

/** Narrows a Docker source to a set of containers before the query runs. */
export function DockerContextColumns({ value, onChange, data }: DockerContextColumnsProps) {
    const containers = useMemo(() => data?.containers ?? [], [data])

    if (containers.length === 0) {
        return null
    }

    const selected = (value.container ?? '').split(',').filter(Boolean)

    return (
        <Flex gap="spacing-2" alignItems="center" wrap>
            <div className={styles.control}>
                <Select
                    multiple
                    hasClear
                    filterable
                    // Selected names are listed inline, so a dozen containers
                    // would otherwise stretch the control across the toolbar.
                    // The counter states how many are on; the names themselves
                    // truncate, and the full set is in the dropdown. Only shown
                    // once something is selected, so an untouched control does
                    // not carry a permanent "0" badge.
                    hasCounter={selected.length > 0}
                    label="Container"
                    value={selected}
                    onUpdate={(next) => onChange('container', next.join(','))}
                    options={containers.map((c) => ({
                        value: c.name,
                        content: c.name,
                        data: { status: c.status },
                    }))}
                    placeholder="All containers"
                    width="max"
                    renderOption={(option) => (
                        <Flex gap="spacing-2" alignItems="center">
                            <span
                                className={styles.dot}
                                style={{ background: statusTheme(String(option.data?.status)) }}
                            />
                            <Text variant="body-1" color="secondary">
                                [{String(option.data?.status)}]
                            </Text>
                            <Text variant="body-1">{option.value}</Text>
                        </Flex>
                    )}
                />
            </div>
        </Flex>
    )
}
