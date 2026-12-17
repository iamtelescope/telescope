import type { ScopeField, Source } from '@/api/sources'

/** Values are separated by commas; inside a value `\,` is a comma and `\\` a backslash, as the server reads them. */
export function splitScopeValues(value: string | undefined): string[] {
    const values = ['']
    for (const [part] of (value ?? '').matchAll(/\\[\\,]|[^]/gu)) {
        if (part === ',') {
            values.push('')
        } else {
            values[values.length - 1] += part.length === 2 && part[0] === '\\' ? part[1] : part
        }
    }
    return values.map((v) => v.trim()).filter(Boolean)
}

export const joinScopeValues = (values: string[]) => values.map((v) => v.replace(/[\\,]/g, '\\$&')).join(',')

export function missingScopeFields(source: Source, selected: Record<string, string>): string[] {
    return (source.scope ?? [])
        .filter((field) => field.required && splitScopeValues(selected[field.column]).length === 0)
        .map((field) => field.column)
}

export const isScopeColumn = (source: Source, column: string) =>
    (source.scope ?? []).some((field) => field.column === column)

export function withoutScopeColumns(source: Source): Source {
    if (!source.scope?.length) {
        return source
    }
    return {
        ...source,
        columns: Object.fromEntries(Object.entries(source.columns).filter(([name]) => !isScopeColumn(source, name))),
    }
}

/** The selection in one line: `eu / ns-1 +2`, a field left open reads as `*`. */
export function formatScopeSelection(source: Source, selected: Record<string, string>): string {
    const parts = source.scope.map((field) => {
        const values = splitScopeValues(selected[field.column])
        if (values.length === 0) {
            return '*'
        }
        return values.length === 1 ? values[0] : `${values[0]} +${values.length - 1}`
    })
    return parts.every((part) => part === '*') ? 'everything' : parts.join(' / ')
}

/** The display name of the column, or its name with a capital, as the table heads it. */
export const scopeLabel = (source: Source, column: string) =>
    source.columns?.[column]?.display_name || column.charAt(0).toUpperCase() + column.slice(1)

/** What is chosen in the fields this one depends on, directly or through another. */
export function parentSelection(
    source: Source,
    field: ScopeField,
    selected: Record<string, string>,
): Record<string, string> {
    const parents: Record<string, string> = {}
    for (let name = field.depends_on; name; name = source.scope.find((f) => f.column === name)?.depends_on) {
        if (splitScopeValues(selected[name]).length > 0) {
            parents[name] = selected[name]
        }
    }
    return parents
}

const listFormat = new Intl.ListFormat('en')

/** "Region and Namespace". */
export const listScopeLabels = (source: Source, columns: string[]) =>
    listFormat.format(columns.map((column) => scopeLabel(source, column)))
