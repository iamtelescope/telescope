import { useMemo, useState } from 'react'
import { Button, Flex, Tab, TabList, TabProvider, Text } from '@gravity-ui/uikit'
import { Xmark } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import { DateTime } from 'luxon'

import type { LogRow } from '@/api/explorer'
import type { Source } from '@/api/sources'
import { formatKey } from 'flyql'
import { contrastColor, severityColor } from '@/pages/sources/severityColors'
import styles from './LogRowDrawer.module.css'

interface FlatEntry {
    path: string[]
    value: unknown
}

/** Depth-first flatten, keeping explicit nulls as leaves. */
function flatten(value: unknown, path: string[], out: FlatEntry[]): FlatEntry[] {
    if (typeof value === 'object') {
        if (value === null) {
            out.push({ path, value })
            return out
        }
        for (const [key, child] of Object.entries(value)) {
            flatten(child, [...path, key], out)
        }
        return out
    }
    out.push({ path, value })
    return out
}

const pathForQuery = formatKey

const pathForDisplay = (path: string[]) => path.join('.')

interface LogRowDrawerProps {
    source: Source
    row: LogRow
    timeZone: string
    onAddExpression: (path: string, operator: string, value: unknown) => void
    /** Column names currently displayed, so those rows can be marked. */
    selectedColumns: string[]
    /** The veil is hidden, so this button is the only way out besides Escape. */
    onClose: () => void
}

export function LogRowDrawer({ source, row, timeZone, onAddExpression, selectedColumns, onClose }: LogRowDrawerProps) {
    const [tab, setTab] = useState('flattened')

    const entries = useMemo(() => flatten(row.data, [], []), [row])

    const timestamp = useMemo(() => {
        const base = DateTime.fromMillis(row.time.unixtime, { zone: timeZone }).toFormat('yyyy-MM-dd HH:mm:ss')
        return `${base}.${row.time.microseconds}`
    }, [row, timeZone])

    const columns = useMemo<DataTableColumn<FlatEntry>[]>(
        () => [
            {
                id: 'path',
                name: 'Path',
                meta: {
                    sort: (a: FlatEntry, b: FlatEntry) => pathForDisplay(a.path).localeCompare(pathForDisplay(b.path)),
                },
                template: (entry) => {
                    const display = pathForDisplay(entry.path)
                    return (
                        <Flex gap="spacing-2" alignItems="center">
                            <Button
                                size="s"
                                view="outlined"
                                onClick={() => onAddExpression(pathForQuery(entry.path), '=', entry.value)}
                                title={`Filter where ${display} equals this value`}
                            >
                                =
                            </Button>
                            <Button
                                size="s"
                                view="outlined"
                                onClick={() => onAddExpression(pathForQuery(entry.path), '!=', entry.value)}
                                title={`Filter where ${display} differs from this value`}
                            >
                                !=
                            </Button>
                            <Text
                                variant="code-inline-2"
                                color={selectedColumns.includes(display) ? 'info' : undefined}
                            >
                                {display}
                            </Text>
                        </Flex>
                    )
                },
            },
            {
                id: 'value',
                name: 'Value',
                meta: { sort: (a: FlatEntry, b: FlatEntry) => String(a.value).localeCompare(String(b.value)) },
                template: (entry) =>
                    entry.value === null || entry.value === undefined || entry.value === '' ? (
                        <Text color="hint">–</Text>
                    ) : (
                        <pre className={styles.value}>{String(entry.value)}</pre>
                    ),
            },
        ],
        [onAddExpression, selectedColumns],
    )

    return (
        <div className={styles.root} style={{ borderTopColor: severityColor(row.severity) }} data-qa="log-row-drawer">
            <Flex gap="spacing-3" alignItems="center" className={styles.header}>
                {/* The severity palette is fixed and theme-independent, so this
                    is a domain chip rather than a Gravity Label, which cannot
                    take an arbitrary background. */}
                {source.severity_column && row.severity ? (
                    <span
                        className={styles.severity}
                        style={{
                            backgroundColor: severityColor(row.severity),
                            color: contrastColor(severityColor(row.severity)),
                        }}
                    >
                        {source.severity_column}: {row.severity}
                    </span>
                ) : null}
                <Text variant="code-inline-2">{timestamp}</Text>

                {/* Pushed to the far right, mirroring the settings panel. */}
                <Button view="flat" className={styles.close} onClick={onClose} aria-label="Close row details">
                    <Button.Icon>
                        <Xmark />
                    </Button.Icon>
                </Button>
            </Flex>

            <TabProvider value={tab} onUpdate={setTab}>
                <TabList className={styles.tabs}>
                    <Tab value="flattened">Flattened</Tab>
                    <Tab value="json">JSON</Tab>
                </TabList>
            </TabProvider>

            {tab === 'flattened' ? (
                <DataTable
                    data={entries}
                    columns={columns}
                    getRowId={(entry) => pathForDisplay(entry.path)}
                    className={styles.table}
                    scrollClassName={styles.body}
                    stickyHeader
                />
            ) : (
                <pre className={`${styles.body} ${styles.json}`}>{JSON.stringify(row, null, 2)}</pre>
            )}
        </div>
    )
}
