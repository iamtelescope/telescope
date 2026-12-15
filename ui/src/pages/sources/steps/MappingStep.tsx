import { useEffect, useMemo } from 'react'
import { Flex, Select, Switch, Text, TextInput } from '@gravity-ui/uikit'

import { ColumnListField } from '@/components/form/ColumnListField'
import { FormField } from '@/components/form/FormField'
import { isDateColumnType, isTimeColumnType } from '../columnTypes'
import { severityFromRules } from '@/api/sources'
import { hasFixedSchema, splitColumnList, type SourceDraft } from '../sourceDraft'
import { SeverityRulesEditor } from './SeverityRulesEditor'
import type { StepErrors } from './types'
import styles from './MappingStep.module.css'

function bucketColumns(draft: SourceDraft) {
    const time: string[] = []
    const date: string[] = []
    const severity: string[] = []

    for (const column of draft.columns) {
        if (!column.name || !column.type) {
            continue
        }
        if (isTimeColumnType(draft.kind, column.type)) {
            time.push(column.name)
        } else if (isDateColumnType(draft.kind, column.type)) {
            date.push(column.name)
        } else {
            severity.push(column.name)
        }
    }
    return { time, date, severity }
}

/** Names in the default-chosen list that no column actually provides. */
export function unknownChosenColumns(draft: SourceDraft): string[] {
    const known = new Set(draft.columns.map((c) => c.name))
    return splitColumnList(draft.defaultChosenColumns).filter((name) => !known.has(name))
}

/** Docker and Kubernetes always name their timestamp column `time`. */
const FIXED_TIME_COLUMN = 'time'

const DEFAULT_CHOSEN_BY_KIND: Record<string, string[]> = {
    docker: ['stream', 'container_name', 'body'],
    kubernetes: ['pod', 'container', 'body'],
}

interface MappingStepProps {
    draft: SourceDraft
    onChange: (patch: Partial<SourceDraft>) => void
    errors: StepErrors
}

export function MappingStep({ draft, onChange, errors }: MappingStepProps) {
    const buckets = useMemo(() => bucketColumns(draft), [draft])
    const fixedSchema = hasFixedSchema(draft.kind)

    /**
     * Docker and Kubernetes have a fixed time column and a conventional set of
     * columns to show by default. The time field renders as a disabled `time`
     * box, which is display only -- the DRAFT has to carry it too, or a blank
     * time_column reaches the server and the save is rejected.
     *
     * Defaults are filtered against the columns the source actually reports, so
     * a seed can never introduce a name that fails validation.
     */
    useEffect(() => {
        if (!fixedSchema) {
            return
        }
        const patch: Partial<SourceDraft> = {}
        if (draft.timeColumn !== FIXED_TIME_COLUMN) {
            patch.timeColumn = FIXED_TIME_COLUMN
        }
        if (!draft.defaultChosenColumns.trim()) {
            const known = new Set(draft.columns.map((c) => c.name))
            const seed = (DEFAULT_CHOSEN_BY_KIND[draft.kind] ?? []).filter((name) => known.has(name))
            if (seed.length > 0) {
                patch.defaultChosenColumns = seed.join(', ')
            }
        }
        if (Object.keys(patch).length > 0) {
            onChange(patch)
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [fixedSchema, draft.kind, draft.columns, draft.timeColumn, draft.defaultChosenColumns])

    const chosenField = (
        <Flex direction="column" gap="spacing-1">
            <ColumnListField
                qa="source-default-columns"
                label="Default chosen columns"
                value={draft.defaultChosenColumns}
                onChange={(v) => onChange({ defaultChosenColumns: v })}
                columns={draft.columns}
                error={errors.default_chosen_columns}
                required
                placeholder={draft.columns
                    .slice(0, 3)
                    .map((c) => c.name)
                    .join(', ')}
            />
            <Text variant="body-1" color="secondary">
                The columns the explorer shows before anyone picks their own.
            </Text>
        </Flex>
    )

    const executeToggle = (
        <Flex direction="column" gap="spacing-1">
            <Switch checked={draft.executeQueryOnOpen} onUpdate={(v) => onChange({ executeQueryOnOpen: v })}>
                Execute query on open
            </Switch>
            <Text variant="body-1" color="secondary">
                Run the default query as soon as the source is opened, rather than waiting to be asked.
            </Text>
        </Flex>
    )

    // Docker and Kubernetes have a fixed time column and no severity column;
    // severity is derived from the body by rules instead.
    if (fixedSchema) {
        return (
            <Flex direction="column" gap="spacing-5">
                <div className={styles.grid}>
                    <FormField label="Time column">{(id) => <TextInput id={id} value="time" disabled />}</FormField>
                </div>

                {/* Outside the grid: it holds an expression that can run to
                    many column names, so it gets the form's full width. */}
                {chosenField}

                {severityFromRules(draft.kind) && (
                    <SeverityRulesEditor
                        value={draft.severityRules}
                        onChange={(rules) => onChange({ severityRules: rules })}
                    />
                )}

                {executeToggle}
            </Flex>
        )
    }

    return (
        <Flex direction="column" gap="spacing-5">
            <div className={styles.grid}>
                <FormField label="Time column" error={errors.time_column} required>
                    {() => (
                        <Select
                            qa="source-time-column"
                            value={draft.timeColumn ? [draft.timeColumn] : []}
                            onUpdate={(v) => onChange({ timeColumn: v[0] ?? '' })}
                            options={buckets.time.map((name) => ({ value: name, content: name }))}
                            placeholder="Select a column…"
                            filterable
                            hasClear
                            width="max"
                        />
                    )}
                </FormField>
                <FormField label="Date column" error={errors.date_column}>
                    {() => (
                        <Select
                            value={draft.dateColumn ? [draft.dateColumn] : []}
                            onUpdate={(v) => onChange({ dateColumn: v[0] ?? '' })}
                            options={buckets.date.map((name) => ({ value: name, content: name }))}
                            placeholder="None"
                            filterable
                            hasClear
                            width="max"
                        />
                    )}
                </FormField>
                <FormField label="Severity column" error={errors.severity_column}>
                    {() => (
                        <Select
                            value={draft.severityColumn ? [draft.severityColumn] : []}
                            onUpdate={(v) => onChange({ severityColumn: v[0] ?? '' })}
                            options={buckets.severity.map((name) => ({ value: name, content: name }))}
                            placeholder="None"
                            filterable
                            hasClear
                            width="max"
                        />
                    )}
                </FormField>
            </div>

            {/* Outside the grid: it holds an expression that can run to many
                column names, so it gets the form's full width. */}
            {chosenField}

            {executeToggle}
        </Flex>
    )
}
