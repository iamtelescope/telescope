import { useMemo, useRef, useState } from 'react'
import { Button, Divider, Flex, Popup, Select, Switch, Text } from '@gravity-ui/uikit'
import { Gear } from '@gravity-ui/icons'

import { canRawQuery, type Source } from '@/api/sources'
import styles from './ExplorerSettings.module.css'

interface ExplorerSettingsProps {
    source: Source
    showRawQuery: boolean
    onRawQueryChange: (showRawQuery: boolean) => void
    showGraph: boolean
    graphGroupBy: string
    onChange: (patch: { showGraph?: boolean; graphGroupBy?: string }) => void
}

/**
 * Everything about how the explorer is set up, behind one popover so the action
 * bar stays a single row: the raw SQL editor and the graph.
 *
 * One button rather than the two it replaces ("Query setup" / "Graph setup").
 * Both held a switch and nothing else most of the time, and two popovers side
 * by side made the reader choose between them before knowing what was in
 * either. Changes take effect on the next execute, like every other control
 * here.
 */
export function ExplorerSettings({
    source,
    showRawQuery,
    onRawQueryChange,
    showGraph,
    graphGroupBy,
    onChange,
}: ExplorerSettingsProps) {
    const [open, setOpen] = useState(false)
    const anchor = useRef<HTMLButtonElement>(null)

    const rawQueryAllowed = canRawQuery(source)

    // Only columns the source marks groupable — grouping by a high-cardinality
    // column produces a legend with thousands of entries. The severity column
    // is groupable by what it is: the graph starts on it. The server holds the
    // same rule and refuses any other column.
    const options = useMemo(
        () =>
            Object.entries(source.columns ?? {})
                .filter(([name, column]) => column.group_by || name === source.severity_column)
                .map(([name]) => ({ value: name, content: name })),
        [source.columns, source.severity_column],
    )

    // A group-by that the source no longer offers would silently graph nothing.
    const invalid = graphGroupBy !== '' && !options.some((option) => option.value === graphGroupBy)

    return (
        <>
            <Button
                ref={anchor}
                view="outlined"
                onClick={() => setOpen(!open)}
                selected={open}
                qa="explorer-settings"
                className={invalid ? styles.invalid : undefined}
            >
                <Button.Icon>
                    <Gear />
                </Button.Icon>
                Settings
            </Button>

            <Popup
                open={open}
                anchorElement={anchor.current}
                placement="bottom-start"
                offset={4}
                onOpenChange={setOpen}
            >
                <Flex direction="column" gap="spacing-4" className={styles.panel}>
                    <Flex direction="column" gap="spacing-2">
                        <Text variant="subheader-1">Query</Text>
                        <Flex gap="spacing-4" alignItems="center" justifyContent="space-between">
                            <Text variant="body-1">Enable raw query editor</Text>
                            <Switch
                                checked={showRawQuery}
                                disabled={!rawQueryAllowed}
                                onUpdate={onRawQueryChange}
                                qa="raw-query-toggle"
                            />
                        </Flex>
                        {/* Stated rather than left as a dead switch — "why can't I
                            turn this on" is otherwise unanswerable from the UI. */}
                        {!rawQueryAllowed && (
                            <Text variant="body-1" color="secondary">
                                {source.support_raw_query
                                    ? 'You do not have the raw query permission on this source.'
                                    : `${source.kind} sources do not support raw queries.`}
                            </Text>
                        )}
                    </Flex>

                    <Divider />

                    <Flex direction="column" gap="spacing-3">
                        <Text variant="subheader-1">Graph</Text>
                        <Flex gap="spacing-4" alignItems="center" justifyContent="space-between">
                            <Text variant="body-1">Visible</Text>
                            <Switch
                                checked={showGraph}
                                onUpdate={(checked) => onChange({ showGraph: checked })}
                                qa="graph-visible"
                            />
                        </Flex>

                        {showGraph && (
                            <Flex direction="column" gap="spacing-2">
                                <Text variant="body-1">Group by</Text>
                                <Select
                                    value={graphGroupBy ? [graphGroupBy] : []}
                                    onUpdate={(value) => onChange({ graphGroupBy: value[0] ?? '' })}
                                    options={options}
                                    filterable
                                    hasClear
                                    placeholder="No grouping"
                                    width="max"
                                    validationState={invalid ? 'invalid' : undefined}
                                    qa="graph-group-by"
                                />
                                {invalid && (
                                    <Text variant="body-1" color="danger">
                                        “{graphGroupBy}” is not a groupable column on this source.
                                    </Text>
                                )}
                            </Flex>
                        )}
                    </Flex>
                </Flex>
            </Popup>
        </>
    )
}
