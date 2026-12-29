import { useEffect, useMemo } from 'react'
import { Alert, Flex, Select, Switch, Text, TextArea, TextInput } from '@gravity-ui/uikit'

import { ColumnListField } from '@/components/form/ColumnListField'
import { FlyqlFilterField } from '@/components/form/FlyqlFilterField'
import { FormField } from '@/components/form/FormField'
import { isDateColumnType, isTimeColumnType } from '../columnTypes'
import { severityFromRules } from '@/api/sources'
import { hasFixedSchema, isTableKind, type SourceDraft } from '../sourceDraft'
import { FIXED_TIME_COLUMN } from '../sourceValidation'
import { ScopeEditor } from './ScopeEditor'
import { SeverityRulesEditor } from './SeverityRulesEditor'
import type { StepErrors } from './types'
import styles from './SettingsStep.module.css'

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

const DEFAULT_CHOSEN_BY_KIND: Record<string, string[]> = {
    docker: ['stream', 'container_name', 'body'],
    kubernetes: ['pod', 'container', 'body'],
}

interface SettingsStepProps {
    draft: SourceDraft
    onChange: (patch: Partial<SourceDraft>) => void
    errors: StepErrors
}

export function SettingsStep({ draft, onChange, errors }: SettingsStepProps) {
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

    // With the types, so that a key of a JSON column (`labels.app`) is known too.
    const filterColumns = useMemo(
        () =>
            Object.fromEntries(draft.columns.map((c) => [c.name, { type: c.type, suggest: true, autocomplete: true }])),
        [draft.columns],
    )
    const rowFilterField = (
        <Flex direction="column" gap="spacing-1" qa="source-row-filter">
            {fixedSchema ? (
                <FlyqlFilterField
                    label="Row filter"
                    value={draft.rowFilter}
                    onChange={(v) => onChange({ rowFilter: v })}
                    columns={filterColumns}
                    error={errors.row_filter}
                />
            ) : (
                <FormField label="Row filter" error={errors.row_filter}>
                    {(id) => (
                        <TextArea
                            id={id}
                            className={styles.sql}
                            value={draft.rowFilter}
                            onUpdate={(v) => onChange({ rowFilter: v })}
                            minRows={3}
                            maxRows={12}
                            validationState={errors.row_filter ? 'invalid' : undefined}
                        />
                    )}
                </FormField>
            )}
            <Text variant="body-1" color="secondary">
                {fixedSchema
                    ? 'FlyQL. Every row must match it, together with the query.'
                    : 'SQL condition. Added to the WHERE of every query as it is, raw queries included.'}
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

                {rowFilterField}

                {severityFromRules(draft.kind) && (
                    <Flex direction="column" gap="spacing-2">
                        {errors.severity_rules && <Alert theme="danger" message={errors.severity_rules} />}
                        <SeverityRulesEditor
                            value={draft.severityRules}
                            onChange={(rules) => onChange({ severityRules: rules })}
                        />
                    </Flex>
                )}

                {executeToggle}
            </Flex>
        )
    }

    return (
        <Flex direction="column" gap="spacing-5">
            <div className={styles.grid}>
                <FormField label="Time column" error={errors.time_column} required={draft.sourceType !== 'generic'}>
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
                {draft.sourceType !== 'generic' && (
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
                )}
            </div>

            {isTableKind(draft.kind) && draft.sourceType === 'logs' && (
                <Flex direction="column" gap="spacing-1">
                    <FormField label="Order by" error={errors.order_by}>
                        {(id) => (
                            <TextInput
                                id={id}
                                qa="source-order-by"
                                value={draft.orderBy}
                                onUpdate={(v) => onChange({ orderBy: v })}
                                placeholder={
                                    draft.timeColumn
                                        ? `toStartOfHour(${draft.timeColumn}) DESC, ${draft.timeColumn} DESC`
                                        : 'Newest first'
                                }
                                hasClear
                            />
                        )}
                    </FormField>
                    <Text variant="body-1" color="secondary">
                        For a table whose sorting key is not the time column alone. Empty: the rows are sorted by the
                        time column, newest first. The expression must give the newest rows first too: Telescope does
                        not check this, and with another order the row limit and the pages return wrong rows.
                    </Text>
                </Flex>
            )}

            {/* Outside the grid: it holds an expression that can run to many
                column names, so it gets the form's full width. */}
            {chosenField}

            {rowFilterField}

            {executeToggle}

            {isTableKind(draft.kind) && draft.sourceType === 'logs' && (
                <ScopeEditor draft={draft} onChange={onChange} error={errors.scope} />
            )}
        </Flex>
    )
}
