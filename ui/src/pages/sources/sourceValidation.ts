import type { ColumnDraft } from '@/api/sources'
import { SLUG_HINT, SLUG_PATTERN } from '@/api/slug'
import { isDateColumnType, isFacetable, isTimeColumnType } from './columnTypes'
import { duplicateColumnNames, hasFixedSchema, isTableKind, splitColumnList, type SourceDraft } from './sourceDraft'
import type { StepErrors } from './steps/types'

export type StepId = 'connection' | 'columns' | 'settings' | 'naming' | 'review'

/** Docker and Kubernetes always name their timestamp column `time`. */
export const FIXED_TIME_COLUMN = 'time'

/** The most streams the server takes for one query, maxStreamsCeiling there. */
const MAX_STREAMS = 100000

/** Which step owns a given server field, so a refused save opens the right one. */
const STEP_FOR_FIELD: Record<string, StepId> = {
    connection: 'connection',
    data: 'connection',
    catalog: 'connection',
    database: 'connection',
    table: 'connection',
    settings: 'connection',
    graph_window_seconds: 'connection',
    graph_parallel_queries: 'connection',
    namespace: 'connection',
    namespace_label_selector: 'connection',
    namespace_field_selector: 'connection',
    pod_label_selector: 'connection',
    pod_field_selector: 'connection',
    max_streams: 'connection',
    type: 'connection',
    columns: 'columns',
    column_descriptions: 'columns',
    time_column: 'settings',
    date_column: 'settings',
    severity_column: 'settings',
    severity_rules: 'settings',
    scope: 'settings',
    order_by: 'settings',
    row_filter: 'settings',
    default_chosen_columns: 'settings',
    execute_query_on_open: 'settings',
    slug: 'naming',
    name: 'naming',
    description: 'naming',
}

const STEP_ORDER: StepId[] = ['connection', 'columns', 'settings', 'naming']

/** The first step with a refused field, or null when no step owns any of them. */
export function stepOfErrors(fields: StepErrors): StepId | null {
    const owning = new Set(Object.keys(fields).map((field) => STEP_FOR_FIELD[field]))
    return STEP_ORDER.find((step) => owning.has(step)) ?? null
}

/** The server field that a key of the draft is sent as, when the names differ only in case: `timeColumn`. */
export function fieldOfDraftKey(key: string): string {
    return key === 'connectionSlug' ? 'connection' : key.replace(/[A-Z]/g, (c) => `_${c.toLowerCase()}`)
}

/** The query timeout is a guardrail: the server refuses the setting that would go around it. */
const TIMEOUT_SETTING: Record<string, string> = { clickhouse: 'max_execution_time', starrocks: 'query_timeout' }

export function validateConnection(draft: SourceDraft, hidden: boolean): StepErrors {
    const errors: StepErrors = {}
    if (!draft.connectionSlug && !hidden) {
        errors.connection = 'Connection is required'
        return errors
    }
    if (draft.kind === 'starrocks' && !draft.catalog.trim()) {
        errors.catalog = 'Catalog is required for StarRocks'
    }
    if (draft.kind === 'clickhouse' || draft.kind === 'starrocks') {
        if (!draft.database.trim()) {
            errors.database = 'Database is required'
        }
        if (!draft.table.trim()) {
            errors.table = 'Table is required'
        }
        const timeout = TIMEOUT_SETTING[draft.kind]
        if (new RegExp(`(^|[\\s,])${timeout}\\s*=`, 'i').test(draft.settings)) {
            errors.settings = `${timeout} cannot be set here: the query timeout comes from the guardrails of the source`
        }
    }
    if (draft.kind === 'kubernetes' && draft.maxStreams !== '') {
        const streams = Number(draft.maxStreams)
        if (!Number.isInteger(streams) || streams < 0 || streams > MAX_STREAMS) {
            errors.max_streams = `Expected a whole number from 0 to ${MAX_STREAMS}`
        }
    }
    return errors
}

/** Whether a column can be a facet: not the time column, nor a type whose values cannot be counted. */
export function canBeFacet(column: ColumnDraft, draft: SourceDraft): boolean {
    const name = column.name.trim()
    const time = hasFixedSchema(draft.kind) ? FIXED_TIME_COLUMN : draft.timeColumn
    return (name === '' || name !== time) && isFacetable(column.type, column.jsonstring)
}

/**
 * The draft with the facet flag off where a column cannot have it. The form
 * hides the switch of such a column, so a flag set before the column became
 * JSON, or the time column, has to go on its own.
 */
export function withoutImpossibleFacets(draft: SourceDraft): SourceDraft {
    if (!draft.columns.some((c) => c.facet && !canBeFacet(c, draft))) {
        return draft
    }
    return {
        ...draft,
        columns: draft.columns.map((c) => (c.facet && !canBeFacet(c, draft) ? { ...c, facet: false } : c)),
    }
}

/** Duplicate names stop the step too; ColumnsStep reports them on its own, as they appear. */
export function validateColumns(draft: SourceDraft): StepErrors {
    if (draft.columns.length === 0) {
        return { columns: 'Add at least one column' }
    }
    const problems: string[] = []
    const unnamed = draft.columns.filter((c) => !c.name.trim() || !c.type.trim()).length
    if (unnamed > 0) {
        problems.push(
            unnamed === 1 ? 'One column needs a name and a type' : `${unnamed} columns need a name and a type`,
        )
    }
    const duplicates = duplicateColumnNames(draft.columns).filter(Boolean)
    if (duplicates.length > 0) {
        problems.push(`Duplicate names: ${duplicates.join(', ')}`)
    }
    return problems.length > 0 ? { columns: problems.join('. ') } : {}
}

/** Names in the default-chosen list that no column actually provides. */
export function unknownChosenColumns(draft: SourceDraft): string[] {
    const known = new Set(draft.columns.map((c) => c.name))
    return splitColumnList(draft.defaultChosenColumns).filter((name) => !known.has(name))
}

function severityRulesProblem(draft: SourceDraft): string {
    const bad = (draft.severityRules?.extract ?? []).findIndex((rule) =>
        rule.type === 'json' ? rule.path.length === 0 : !rule.pattern,
    )
    if (bad === -1) {
        return ''
    }
    const what = draft.severityRules?.extract[bad].type === 'json' ? 'path' : 'regex pattern'
    return `Extraction rule ${bad + 1} needs a ${what}`
}

export function validateSettings(draft: SourceDraft): StepErrors {
    const errors: StepErrors = {}
    const byName = new Map(draft.columns.map((c) => [c.name, c]))
    if (hasFixedSchema(draft.kind)) {
        const rules = severityRulesProblem(draft)
        if (rules) {
            errors.severity_rules = rules
        }
    } else {
        // A column picked here can be gone or changed since: the Columns step is one click back.
        const time = byName.get(draft.timeColumn)
        if (!draft.timeColumn.trim()) {
            if (draft.sourceType !== 'generic') {
                errors.time_column = 'Time column is required'
            }
        } else if (!time) {
            errors.time_column = `No such column: ${draft.timeColumn}`
        } else if (!isTimeColumnType(draft.kind, time.type)) {
            errors.time_column = `${draft.timeColumn} does not have a time type`
        }
        const date = byName.get(draft.dateColumn)
        if (draft.dateColumn && !date) {
            errors.date_column = `No such column: ${draft.dateColumn}`
        } else if (date && !isDateColumnType(draft.kind, date.type)) {
            errors.date_column = `${draft.dateColumn} does not have a date type`
        }
        if (draft.severityColumn && !byName.has(draft.severityColumn)) {
            errors.severity_column = `No such column: ${draft.severityColumn}`
        }
    }
    if (splitColumnList(draft.defaultChosenColumns).length === 0) {
        errors.default_chosen_columns = 'Default chosen columns is required'
    } else {
        const unknown = unknownChosenColumns(draft)
        if (unknown.length > 0) {
            errors.default_chosen_columns = `No such column: ${unknown.join(', ')}`
        }
    }
    const open = draft.scope.find(
        (f) =>
            !f.column ||
            (f.values === 'source' && (!f.source || !f.source_column)) ||
            (f.values === 'list' && !f.list?.length),
    )
    if (isTableKind(draft.kind) && draft.sourceType === 'logs' && open) {
        errors.scope = `${open.column || 'A new field'}: fill in the required settings`
    }
    return errors
}

export function validateNaming(draft: SourceDraft): StepErrors {
    const errors: StepErrors = {}
    if (!draft.name.trim()) {
        errors.name = 'Name is required'
    }
    if (draft.slug && !SLUG_PATTERN.test(draft.slug)) {
        errors.slug = SLUG_HINT
    }
    return errors
}

/** What stops the reader from leaving a step; empty when nothing does. */
export function validateStep(step: StepId, draft: SourceDraft, connectionHidden: boolean): StepErrors {
    switch (step) {
        case 'connection':
            return validateConnection(draft, connectionHidden)
        case 'columns':
            return validateColumns(draft)
        case 'settings':
            return validateSettings(draft)
        case 'naming':
            return validateNaming(draft)
        case 'review':
            return {}
    }
}
