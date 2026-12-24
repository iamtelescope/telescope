import { cloneElement, useMemo, useRef, useState, type MutableRefObject, type ReactElement } from 'react'
import { Alert, Button, Card, Disclosure, Flex, Icon, Switch, Text, TextArea, TextInput } from '@gravity-ui/uikit'
import { ArrowDownToLine, Magnifier, Plus } from '@gravity-ui/icons'

import { getSourceSchema, MAX_COLUMN_DESCRIPTION, type ColumnDraft } from '@/api/sources'
import { FormField } from '@/components/form/FormField'
import { RemoveButton, RepeatableBlock } from '@/components/form/RepeatableBlock'
import { columnTypesFor } from '../columnTypes'
import { canBeFacet } from '../sourceValidation'
import { duplicateColumnNames, hasFixedSchema, type SourceDraft } from '../sourceDraft'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { ColumnToggles } from './ColumnToggles'
import { TypeSelect } from './TypeSelect'
import styles from './ColumnsStep.module.css'

function emptyColumn(): ColumnDraft {
    return {
        name: '',
        display_name: '',
        type: '',
        values: '',
        autocomplete: false,
        suggest: false,
        jsonstring: false,
        group_by: false,
        facet: false,
        description: '',
    }
}

/** The autoload request body, which differs per kind. */
function schemaRequest(draft: SourceDraft): Record<string, unknown> {
    const body: Record<string, unknown> = { connection: draft.connectionSlug }
    if (draft.kind === 'clickhouse') {
        body.database = draft.database
        body.table = draft.table
    }
    if (draft.kind === 'starrocks') {
        body.catalog = draft.catalog
        body.database = draft.database
        body.table = draft.table
    }
    if (draft.kind === 'kubernetes') {
        body.namespace = draft.namespace
    }
    return body
}

interface ColumnsStepProps {
    draft: SourceDraft
    onChange: (patch: Partial<SourceDraft>) => void
    /** True once Next has been pressed with an invalid column. */
    showValidation: boolean
    /** What stopped Next, until a column changes. */
    error?: string
    /**
     * Whether this wizard has already auto-loaded. Owned by the wizard because
     * this step unmounts when you leave it -- a local flag would reset and
     * re-add columns you had deliberately deleted.
     */
    autoloadedRef: MutableRefObject<boolean>
}

export function ColumnsStep({ draft, onChange, showValidation, error, autoloadedRef }: ColumnsStepProps) {
    const [loading, setLoading] = useState(false)
    const [loadError, setLoadError] = useState('')
    const [notice, setNotice] = useState('')
    // Docker and Kubernetes have a fixed schema: columns can be tuned but not
    // added or removed, so those controls are hidden rather than disabled.
    const fixedSchema = hasFixedSchema(draft.kind)
    const types = columnTypesFor(draft.kind)

    // A column has no id of its own and its name is typed here, so the step
    // gives each a key: without one, removing a column hands its open card to
    // the next.
    const nextKey = useRef(0)
    const keys = useRef<number[]>([])
    while (keys.current.length < draft.columns.length) {
        keys.current.push(nextKey.current++)
    }
    keys.current.length = draft.columns.length

    const [search, setSearch] = useState('')
    // Edited under the current search: they stay listed when the new name does
    // not match, or the field would vanish from under the cursor.
    const [edited, setEdited] = useState<ReadonlySet<number>>(new Set())
    const changeSearch = (next: string) => {
        setSearch(next)
        setEdited(new Set())
    }

    const setColumn = (index: number, patch: Partial<ColumnDraft>) => {
        if (search) {
            setEdited((current) => new Set(current).add(keys.current[index]))
        }
        const next = draft.columns.map((c, i) => (i === index ? { ...c, ...patch } : c))
        onChange({ columns: next })
    }

    const removeColumn = (index: number) => {
        keys.current.splice(index, 1)
        onChange({ columns: draft.columns.filter((_, i) => i !== index) })
    }

    const autoload = async (signal?: AbortSignal) => {
        setLoading(true)
        setLoadError('')
        setNotice('')
        const response = await getSourceSchema(draft.kind, schemaRequest(draft), signal)
        // The target changed, or the step was left, while this was in flight --
        // appending its columns now would graft one connection's schema onto
        // another's draft.
        if (response.aborted) {
            return
        }
        setLoading(false)

        if (!response.result || !response.validation.result) {
            const fields = Object.values(response.validation.fields).join('; ')
            setLoadError(response.errors.join(', ') || fields || 'Failed to load schema')
            return
        }

        // Merge rather than replace: hand-tuned columns already in the list keep
        // their settings, and only genuinely new ones are appended.
        const existing = new Set(draft.columns.map((c) => c.name))
        const added = (response.data ?? []).filter((c) => !existing.has(c.name))
        if (added.length === 0) {
            setNotice('No new columns found — everything the target reports is already listed.')
            return
        }
        onChange({
            columns: [
                ...draft.columns,
                ...added.map((c) => ({
                    name: c.name,
                    display_name: c.display_name || '',
                    type: c.type,
                    values: c.values || '',
                    autocomplete: c.autocomplete || false,
                    suggest: c.suggest || false,
                    jsonstring: c.jsonstring || false,
                    group_by: c.group_by || false,
                    facet: c.facet || false,
                    description: c.description || '',
                })),
            ],
        })
        setNotice(
            `Added ${added.length} column${added.length === 1 ? '' : 's'}: ${added.map((c) => c.name).join(', ')}`,
        )
    }

    const autoloadRef = useRef(autoload)
    autoloadRef.current = autoload

    useAbortableEffect((signal) => {
        if (autoloadedRef.current || !draft.connectionSlug || draft.columns.length > 0) {
            return
        }
        autoloadedRef.current = true
        void autoloadRef.current(signal)
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [])

    const invalid = (column: ColumnDraft) => showValidation && (!column.name.trim() || !column.type.trim())

    // Two columns with one name is not a per-field problem -- neither row is
    // wrong on its own -- so it is called out above the list AND marked on every
    // row that shares the name.
    const duplicates = useMemo(() => new Set(duplicateColumnNames(draft.columns)), [draft.columns])
    const isDuplicate = (column: ColumnDraft) => duplicates.has(column.name.trim())

    const needle = search.trim().toLowerCase()
    // A column with a problem is always listed: the message above the list
    // counts it, and a search must not hide what it is about.
    const listed = draft.columns
        .map((column, index) => ({ column, index, key: keys.current[index] }))
        .filter(
            ({ column, key }) =>
                needle === '' ||
                column.name.toLowerCase().includes(needle) ||
                column.display_name.toLowerCase().includes(needle) ||
                edited.has(key) ||
                invalid(column) ||
                isDuplicate(column),
        )

    return (
        <RepeatableBlock
            title="Columns"
            note={
                draft.columns.length === 0
                    ? 'No columns yet.'
                    : `${draft.columns.length} column${draft.columns.length === 1 ? '' : 's'}`
            }
            actions={
                <>
                    <Button view="outlined" onClick={() => void autoload()} loading={loading}>
                        <Button.Icon>
                            <ArrowDownToLine />
                        </Button.Icon>
                        Autoload columns
                    </Button>
                    {!fixedSchema && (
                        <Button
                            view="outlined"
                            onClick={() => {
                                changeSearch('')
                                onChange({ columns: [...draft.columns, emptyColumn()] })
                            }}
                        >
                            <Button.Icon>
                                <Plus />
                            </Button.Icon>
                            Add column
                        </Button>
                    )}
                </>
            }
        >
            {error && <Alert theme="danger" message={error} qa="source-columns-error" />}
            {loadError && <Alert theme="danger" message={loadError} onClose={() => setLoadError('')} />}
            {notice && <Alert theme="info" message={notice} onClose={() => setNotice('')} />}
            {duplicates.size > 0 && (
                <Alert
                    theme="danger"
                    title="Duplicate column names"
                    message={`${[...duplicates].join(', ')} — each column must be named once, or all but the last will be discarded on save.`}
                />
            )}

            {draft.columns.length > 0 && (
                <TextInput
                    value={search}
                    onUpdate={changeSearch}
                    placeholder="Filter by name"
                    hasClear
                    startContent={<Icon data={Magnifier} size={14} className={styles.searchIcon} />}
                    qa="source-columns-search"
                />
            )}

            {draft.columns.length === 0 ? (
                <Text variant="body-1" color="secondary">
                    {fixedSchema
                        ? 'Use "Autoload columns" to pull in this datasource\'s fixed schema.'
                        : 'Autoload them from the target, or add them by hand.'}
                </Text>
            ) : listed.length === 0 ? (
                <Text variant="body-1" color="secondary" qa="source-columns-no-match">
                    No columns match the filter.
                </Text>
            ) : (
                <Flex direction="column" gap="spacing-2">
                    {listed.map(({ column, index, key }) => (
                        <Card key={key} view="outlined" qa="source-column">
                            <Disclosure
                                size="m"
                                keepMounted={false}
                                summary={
                                    <Flex gap="spacing-2" alignItems="center">
                                        <Text variant="code-inline-2">{column.name || 'New column'}</Text>
                                        {column.type && (
                                            <Text variant="code-inline-1" color="brand" qa="source-column-type">
                                                {column.type}
                                            </Text>
                                        )}
                                        {invalid(column) && (
                                            <Text variant="body-1" color="danger">
                                                needs a name and a type
                                            </Text>
                                        )}
                                        {isDuplicate(column) && (
                                            <Text variant="body-1" color="danger">
                                                duplicate name
                                            </Text>
                                        )}
                                    </Flex>
                                }
                            >
                                <Disclosure.Summary>
                                    {(_summaryProps, defaultSummary) => (
                                        <Flex alignItems="center" className={styles.summaryRow}>
                                            {/* DefaultDisclosureSummary merges a
                                                className into its own, but the
                                                render prop hands the element
                                                back with its props widened to
                                                unknown. */}
                                            {cloneElement(defaultSummary as ReactElement<{ className?: string }>, {
                                                className: styles.summaryTrigger,
                                            })}
                                            <Flex gap="spacing-3" alignItems="center" className={styles.summaryActions}>
                                                <ColumnToggles
                                                    column={column}
                                                    canBeFacet={canBeFacet(column, draft)}
                                                    onChange={(patch) => setColumn(index, patch)}
                                                />
                                                {!fixedSchema && (
                                                    <RemoveButton
                                                        label={`Remove ${column.name || 'column'}`}
                                                        onClick={() => removeColumn(index)}
                                                    />
                                                )}
                                            </Flex>
                                        </Flex>
                                    )}
                                </Disclosure.Summary>
                                <Flex direction="column" gap="spacing-4" className={styles.body}>
                                    <div className={styles.grid}>
                                        <FormField
                                            label="Name"
                                            required
                                            error={
                                                showValidation && !column.name.trim() ? 'Name is required' : undefined
                                            }
                                        >
                                            {(id) => (
                                                <TextInput
                                                    id={id}
                                                    value={column.name}
                                                    onUpdate={(v) => setColumn(index, { name: v })}
                                                    disabled={fixedSchema}
                                                    validationState={
                                                        showValidation && !column.name.trim() ? 'invalid' : undefined
                                                    }
                                                />
                                            )}
                                        </FormField>
                                        <FormField label="Display name">
                                            {(id) => (
                                                <TextInput
                                                    id={id}
                                                    value={column.display_name}
                                                    onUpdate={(v) => setColumn(index, { display_name: v })}
                                                />
                                            )}
                                        </FormField>
                                        <FormField
                                            label="Type"
                                            required
                                            error={
                                                showValidation && !column.type.trim() ? 'Type is required' : undefined
                                            }
                                        >
                                            {() => (
                                                <TypeSelect
                                                    value={column.type}
                                                    options={types}
                                                    onUpdate={(type) => setColumn(index, { type })}
                                                    invalid={showValidation && !column.type.trim()}
                                                />
                                            )}
                                        </FormField>
                                        <FormField label="Values">
                                            {(id) => (
                                                <TextInput
                                                    id={id}
                                                    value={column.values}
                                                    onUpdate={(v) => setColumn(index, { values: v })}
                                                />
                                            )}
                                        </FormField>
                                    </div>

                                    <FormField label="Description">
                                        {(id) => (
                                            <TextArea
                                                id={id}
                                                value={column.description}
                                                onUpdate={(v) => setColumn(index, { description: v })}
                                                minRows={2}
                                                maxRows={6}
                                                placeholder="What the column holds"
                                                controlProps={{ maxLength: MAX_COLUMN_DESCRIPTION }}
                                            />
                                        )}
                                    </FormField>

                                    <div className={styles.grid}>
                                        <Switch
                                            checked={column.autocomplete}
                                            onUpdate={(v) => setColumn(index, { autocomplete: v })}
                                        >
                                            Autocomplete
                                        </Switch>
                                        <Switch
                                            checked={column.suggest}
                                            onUpdate={(v) => setColumn(index, { suggest: v })}
                                        >
                                            Suggest
                                        </Switch>
                                        <Switch
                                            checked={column.jsonstring}
                                            onUpdate={(v) => setColumn(index, { jsonstring: v })}
                                            qa={`source-column-json-${column.name}`}
                                        >
                                            Treat as JSON string
                                        </Switch>
                                        <Switch
                                            checked={column.group_by}
                                            onUpdate={(v) => setColumn(index, { group_by: v })}
                                        >
                                            Allow in GROUP BY
                                        </Switch>
                                        {canBeFacet(column, draft) && (
                                            <Switch
                                                checked={column.facet}
                                                onUpdate={(v) => setColumn(index, { facet: v })}
                                                qa={`source-column-facet-${column.name}`}
                                            >
                                                Allow in Facets
                                            </Switch>
                                        )}
                                    </div>
                                </Flex>
                            </Disclosure>
                        </Card>
                    ))}
                </Flex>
            )}
        </RepeatableBlock>
    )
}
