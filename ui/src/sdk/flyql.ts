import { ColumnSchema } from 'flyql'
import { normalizeClickHouseType } from 'flyql/generators/clickhouse'
import { normalizeStarRocksType } from 'flyql/generators/starrocks'

import type { Source } from '@/api/sources'

function typeNormalizerFor(kind: string): (type: string) => string {
    if (kind === 'clickhouse') {
        return normalizeClickHouseType
    }
    if (kind === 'starrocks') {
        return normalizeStarRocksType
    }
    // Kubernetes and Docker fetchers already emit canonical flyql tokens.
    return (type: string) => type
}

/**
 * Build a flyql `ColumnSchema` from a Source, for the explorer's editors and
 * for the pre-flight validator — both must see the same schema, or the
 * validator will reject expressions the editor happily autocompleted.
 *
 * Column types are normalized to canonical flyql tokens through the dialect
 * normalizer for the source's kind, so the editor's operator filtering sees
 * `string` rather than raw `Nullable(String)` / `DateTime64(3)`.
 */
export function buildFlyqlColumnSchema(source: Source | null | undefined): ColumnSchema {
    const plain: Record<string, unknown> = {}
    if (!source?.columns) {
        return ColumnSchema.fromPlainObject(plain)
    }
    const normalize = typeNormalizerFor(source.kind)
    for (const [name, column] of Object.entries(source.columns)) {
        // Canonical flyql tokens only. Container types used to be rewritten to
        // 'object' here, on the belief that it normalized to Type.Unknown and
        // so let the editor descend into nested keys. It does not: 'object' is
        // not a flyql type at all, ColumnSchema keeps unrecognised strings
        // verbatim, and typePermitsUnknownChildren('object') is FALSE -- so the
        // rewrite disabled the very key discovery it was meant to enable, and
        // made every transformer chain on a JSON column a type error.
        //
        // json / jsonstring / map are already permissive parents, so passing
        // them through gives nested-key autocomplete AND accurate typing.
        const normalized = column.jsonstring ? 'jsonstring' : normalize(column.type)
        plain[name] = {
            type: normalized,
            display_name: column.display_name || '',
            description: column.description || '',
            suggest: column.suggest ?? true,
            autocomplete: column.autocomplete ?? true,
            // Stored sources carry `values` as the comma-separated string the
            // form edits, so it is split here rather than passed through.
            values: splitValues(column.values),
        }
    }
    return ColumnSchema.fromPlainObject(plain)
}

/*
 * A column's suggested values.
 *
 * The form edits this as a comma-separated string and the API types it that
 * way, but the server stores `values` as an opaque json.RawMessage -- so a
 * source stored before validation, or written straight to the database, can
 * carry an array, or anything else, and reach here unvalidated. Splitting that blindly threw
 * "e.split is not a function" and took the whole explorer down with it.
 *
 * Nothing about a suggestion list is worth crashing a page over, so an
 * unrecognised shape yields no suggestions.
 */
function splitValues(values: unknown): string[] {
    if (Array.isArray(values)) {
        return values.map((value) => String(value).trim()).filter(Boolean)
    }
    if (typeof values !== 'string' || !values) {
        return []
    }
    return values
        .split(',')
        .map((value) => value.trim())
        .filter(Boolean)
}

/** Placeholder for the columns editor: every column the source declares. */
export function columnsExample(source: Source): string {
    return Object.keys(source.columns ?? {}).join(', ')
}

/**
 * Placeholder for the query editor: a filter over the source's own string
 * columns, so the example is always something that would actually run.
 */
export function flyqlExample(source: Source): string {
    const columns: string[] = []
    for (const [name, column] of Object.entries(source.columns ?? {})) {
        if (column.type.toLowerCase().includes('string') && columns.length < 4) {
            columns.push(name)
        }
    }
    if (columns.length === 1) {
        return `${columns[0]} like '%value%'`
    }
    if (columns.length === 2 || columns.length === 3) {
        return `${columns[0]} like '%value%' and ${columns[1]}!='value'`
    }
    if (columns.length === 4) {
        return `${columns[0]} like '%value%' and ${columns[1]}!='value' or (${columns[2]}~".*rege[xX]$" and ${columns[3]}!~"reg ex$")`
    }
    return ''
}
