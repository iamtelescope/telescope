import { useMemo, useState } from 'react'
import { Button, Card, Flex, Icon, Select, Switch, Text, TextInput } from '@gravity-ui/uikit'
import { Plus, TrashBin } from '@gravity-ui/icons'

import {
    getSource,
    listSources,
    type ScopeField,
    type ScopeValueCase,
    type ScopeValuesKind,
    type Source,
} from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { FlyqlFilterField } from '@/components/form/FlyqlFilterField'
import { FormField } from '@/components/form/FormField'
import { splitColumnList, type SourceDraft } from '../sourceDraft'
import styles from './SettingsStep.module.css'

const VALUES_OPTIONS: { value: ScopeValuesKind; content: string }[] = [
    { value: 'source', content: 'From a generic source' },
    { value: 'list', content: 'A fixed list' },
    { value: 'any', content: 'Typed by hand' },
]

const CASE_OPTIONS: { value: ScopeValueCase | ''; content: string }[] = [
    { value: '', content: 'As is' },
    { value: 'lower', content: 'Lower case' },
    { value: 'upper', content: 'Upper case' },
]

interface ScopeEditorProps {
    draft: SourceDraft
    onChange: (patch: Partial<SourceDraft>) => void
    error?: string
}

export function ScopeEditor({ draft, onChange, error }: ScopeEditorProps) {
    const update = (index: number, patch: Partial<ScopeField>) => {
        const old = draft.scope[index]
        const changed = { ...old, ...patch }
        onChange({
            scope: draft.scope.map((f, i) => {
                if (i === index) {
                    return changed
                }
                if (f.depends_on && f.depends_on === old.column) {
                    return { ...f, depends_on: changed.source === f.source ? changed.column : undefined }
                }
                return f
            }),
        })
    }
    const remove = (index: number) => {
        const gone = draft.scope[index].column
        onChange({
            scope: draft.scope
                .filter((_, i) => i !== index)
                .map((f) => (f.depends_on === gone ? { ...f, depends_on: undefined } : f)),
        })
    }

    return (
        <Flex direction="column" gap="spacing-3" qa="source-scope">
            <Flex direction="column" gap="spacing-1">
                <Text variant="subheader-2">Scope</Text>
                <Text variant="body-1" color="secondary">
                    Columns the reader chooses above the query. Each read of the table gets their values as a filter.
                </Text>
                {error && <Text color="danger">{error}</Text>}
            </Flex>
            {draft.scope.map((field, index) => (
                <ScopeFieldCard
                    key={index}
                    index={index}
                    field={field}
                    draft={draft}
                    onUpdate={(patch) => update(index, patch)}
                    onRemove={() => remove(index)}
                />
            ))}
            <div>
                <Button
                    view="outlined"
                    qa="source-scope-add"
                    onClick={() =>
                        onChange({ scope: [...draft.scope, { column: '', required: true, values: 'source' }] })
                    }
                >
                    <Button.Icon>
                        <Plus />
                    </Button.Icon>
                    Add field
                </Button>
            </div>
        </Flex>
    )
}

interface ScopeFieldCardProps {
    index: number
    field: ScopeField
    draft: SourceDraft
    onUpdate: (patch: Partial<ScopeField>) => void
    onRemove: () => void
}

function ScopeFieldCard({ index, field, draft, onUpdate, onRemove }: ScopeFieldCardProps) {
    const taken = draft.scope.filter((_, i) => i !== index).map((f) => f.column)
    const columns = draft.columns
        .map((c) => c.name)
        .filter((name) => name && name !== draft.timeColumn && name !== draft.dateColumn && !taken.includes(name))
    const parents = draft.scope
        .slice(0, index)
        .filter((f) => f.column && f.values === 'source' && f.source && f.source === field.source)

    const sources = useRemoteSearch<Source>(
        async (q, offset, signal) => {
            const r = await listSources(
                { q, offset, limit: REMOTE_SEARCH_LIMIT, access: 'use', type: 'generic' },
                signal,
            )
            return r.result ? (r.data ?? null) : null
        },
        [],
        (s) => s.slug,
        field.values === 'source',
    )
    const [linked, setLinked] = useState<Source | null>(null)
    useAbortableEffect(
        (signal) => {
            setLinked(null)
            if (!field.source) {
                return
            }
            void getSource(field.source, signal).then((r) => {
                if (!r.aborted && r.result && r.data) {
                    setLinked(r.data)
                }
            })
        },
        [field.source],
    )

    const sourceOptions = sources.items.map((s) => ({ value: s.slug, content: s.name }))
    if (field.source && !sourceOptions.some((o) => o.value === field.source)) {
        sourceOptions.unshift({ value: field.source, content: linked?.name ?? field.source })
    }
    const linkedColumns = useMemo(() => Object.keys(linked?.columns ?? {}), [linked])
    const sourceColumns =
        field.source_column && !linkedColumns.includes(field.source_column)
            ? [field.source_column, ...linkedColumns]
            : linkedColumns
    const toOptions = (names: string[]) => names.map((name) => ({ value: name, content: name }))

    return (
        <Card view="outlined" className={styles.scopeField} qa={`source-scope-field-${index}`}>
            <Flex direction="column" gap="spacing-4">
                <div className={styles.grid}>
                    <FormField label="Column" required>
                        {() => (
                            <Select
                                qa="scope-column"
                                value={field.column ? [field.column] : []}
                                onUpdate={(v) => onUpdate({ column: v[0] ?? '' })}
                                options={toOptions(
                                    field.column && !columns.includes(field.column)
                                        ? [field.column, ...columns]
                                        : columns,
                                )}
                                placeholder="Select a column…"
                                filterable
                                width="max"
                            />
                        )}
                    </FormField>
                    <FormField label="Values" required>
                        {() => (
                            <Select
                                qa="scope-values"
                                value={[field.values]}
                                onUpdate={(v) =>
                                    onUpdate({
                                        values: v[0] as ScopeValuesKind,
                                        list: undefined,
                                        source: undefined,
                                        source_column: undefined,
                                        source_filter: undefined,
                                        source_case: undefined,
                                        depends_on: undefined,
                                        allow_other: undefined,
                                    })
                                }
                                options={VALUES_OPTIONS}
                                width="max"
                            />
                        )}
                    </FormField>
                </div>

                {field.values === 'list' && <ListValues field={field} onUpdate={onUpdate} />}

                {field.values === 'source' && (
                    <>
                        <div className={styles.grid}>
                            <FormField label="Source of the values" required>
                                {() => (
                                    <Select
                                        qa="scope-source"
                                        value={field.source ? [field.source] : []}
                                        onUpdate={(v) =>
                                            onUpdate({
                                                source: v[0],
                                                source_column: undefined,
                                                source_filter: undefined,
                                                source_case: undefined,
                                                depends_on: undefined,
                                            })
                                        }
                                        options={sources.withMore(sourceOptions)}
                                        {...sources.selectProps}
                                        renderOption={renderWithLoadMore(sources)}
                                        placeholder="Select a generic source…"
                                        width="max"
                                    />
                                )}
                            </FormField>
                            <FormField label="Column of that source" required>
                                {() => (
                                    <Select
                                        qa="scope-source-column"
                                        value={field.source_column ? [field.source_column] : []}
                                        onUpdate={(v) => onUpdate({ source_column: v[0] })}
                                        options={toOptions(sourceColumns)}
                                        disabled={!field.source}
                                        placeholder={field.source ? 'Select a column…' : 'Select a source first'}
                                        filterable
                                        width="max"
                                    />
                                )}
                            </FormField>
                            <FormField label="Case of the values">
                                {() => (
                                    <Select
                                        qa="scope-source-case"
                                        value={[field.source_case ?? '']}
                                        onUpdate={(v) =>
                                            onUpdate({ source_case: (v[0] || undefined) as ScopeValueCase | undefined })
                                        }
                                        options={CASE_OPTIONS}
                                        width="max"
                                    />
                                )}
                            </FormField>
                            <FormField label="Depends on">
                                {() => (
                                    <Select
                                        qa="scope-depends-on"
                                        value={field.depends_on ? [field.depends_on] : []}
                                        onUpdate={(v) => onUpdate({ depends_on: v[0] })}
                                        options={toOptions(parents.map((f) => f.column))}
                                        disabled={parents.length === 0}
                                        placeholder="Nothing"
                                        hasClear
                                        width="max"
                                    />
                                )}
                            </FormField>
                        </div>
                        <FlyqlFilterField
                            key={linked?.slug ?? ''}
                            label="Filter of that source"
                            value={field.source_filter ?? ''}
                            onChange={(v) => onUpdate({ source_filter: v })}
                            columns={linkedColumns}
                        />
                    </>
                )}

                <Flex justifyContent="space-between" alignItems="center">
                    <Flex gap="spacing-5" alignItems="center">
                        <Switch
                            checked={field.required}
                            onUpdate={(v) => onUpdate({ required: v })}
                            qa="scope-required"
                        >
                            Required
                        </Switch>
                        {field.values !== 'any' && (
                            <Switch
                                checked={field.allow_other === true}
                                onUpdate={(v) => onUpdate({ allow_other: v || undefined })}
                                qa="scope-allow-other"
                            >
                                Allow other values
                            </Switch>
                        )}
                    </Flex>
                    <Button view="flat-danger" size="s" onClick={onRemove} qa="scope-remove">
                        <Icon data={TrashBin} size={14} />
                        Remove
                    </Button>
                </Flex>
            </Flex>
        </Card>
    )
}

function ListValues({ field, onUpdate }: { field: ScopeField; onUpdate: (patch: Partial<ScopeField>) => void }) {
    const [text, setText] = useState((field.list ?? []).join(', '))
    return (
        <FormField label="List of values" required>
            {(id) => (
                <TextInput
                    id={id}
                    qa="scope-list"
                    value={text}
                    onUpdate={(v) => {
                        setText(v)
                        onUpdate({ list: splitColumnList(v) })
                    }}
                    placeholder="dev, staging, prod"
                />
            )}
        </FormField>
    )
}
