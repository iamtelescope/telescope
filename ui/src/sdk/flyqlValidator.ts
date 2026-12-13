/**
 * Client-side FlyQL validator. Runs the same parse + diagnose flow the server
 * runs, so an obviously-broken query is caught before the round-trip.
 *
 * Server validation stays authoritative (RBAC, fetcher failures, schema drift);
 * this is a pre-filter, never a replacement.
 */

import { diagnose as diagnoseQueryFn, parse as parseQuery, type RawDiagnostic } from 'flyql'
import { diagnose as diagnoseColumnsFn, parse as parseColumns } from 'flyql/columns'

import type { Source } from '@/api/sources'
import { buildFlyqlColumnSchema } from './flyql'
import { rendererRegistry, transformerRegistry } from '@/explorer/flyqlRegistries'

const COLUMNS_CAPABILITIES = { transformers: true, renderers: true }

export type DiagnosticSection = 'columns' | 'query'

export interface FlyqlDiagnostic extends RawDiagnostic {
    /** Which input it came from, so the view can label it. */
    section: DiagnosticSection
    /** The original text, so the view can render the offending span. */
    input: string
}

// flyql's diagnose() takes positional args and the two entry points differ:
//   flyql        (query):   diagnose(ast, schema, registry?)
//   flyql/columns (cols):   diagnose(parsed, schema, registry?, rendererRegistry?)
// Pinned here so a signature change is reconciled in one place.
function diagnoseQuery(ast: unknown, schema: ReturnType<typeof buildFlyqlColumnSchema>) {
    return diagnoseQueryFn(ast, schema, transformerRegistry)
}

function diagnoseColumns(parsed: ReturnType<typeof parseColumns>, schema: ReturnType<typeof buildFlyqlColumnSchema>) {
    return diagnoseColumnsFn(parsed, schema, transformerRegistry, rendererRegistry)
}

function parseErrorDiagnostic(error: unknown, input: string, section: DiagnosticSection): FlyqlDiagnostic {
    const err = error as { message?: string; range?: RawDiagnostic['range']; code?: string } | null
    return {
        section,
        input,
        message: err?.message || String(error) || 'parse error',
        range: err?.range ?? null,
        code: err?.code || 'parse_error',
        severity: 'error',
    }
}

function validateColumns(schema: ReturnType<typeof buildFlyqlColumnSchema>, text: string): FlyqlDiagnostic[] {
    if (!text.trim()) {
        return []
    }
    let parsed
    try {
        parsed = parseColumns(text, COLUMNS_CAPABILITIES)
    } catch (error) {
        return [parseErrorDiagnostic(error, text, 'columns')]
    }
    // Unknown-column diagnostics used to be suppressed wholesale here, on the
    // grounds that they fired on every `labels.app`. They did -- but only
    // because buildFlyqlColumnSchema was rewriting container types to the
    // invalid token 'object', which made them non-permissive parents. With
    // canonical types, flyql suppresses nested-key misses itself (see
    // typePermitsUnknownChildren) and only reports a root that genuinely is not
    // in the schema, which is exactly what should be reported: the server
    // rejects it too, and before this the editor let it through to render as a
    // silently empty column.
    return diagnoseColumns(parsed, schema)
        .filter((d) => d.severity === 'error')
        .map((d) => ({ ...d, section: 'columns' as const, input: text }))
}

function validateQuery(schema: ReturnType<typeof buildFlyqlColumnSchema>, text: string): FlyqlDiagnostic[] {
    if (!text.trim()) {
        return []
    }
    let parsed
    try {
        parsed = parseQuery(text)
    } catch (error) {
        return [parseErrorDiagnostic(error, text, 'query')]
    }
    // Degenerate input can yield a parser with a null root, which flyql's
    // diagnose treats as undefined behaviour — short-circuit instead.
    if (!parsed?.root) {
        return []
    }
    return diagnoseQuery(parsed.root, schema)
        .filter((d) => d.severity === 'error')
        .map((d) => ({ ...d, section: 'query' as const, input: text }))
}

export function validateFlyqlInputs(
    source: Source,
    inputs: { query: string; columns: string },
): { valid: boolean; diagnostics: FlyqlDiagnostic[] } {
    const schema = buildFlyqlColumnSchema(source)
    const diagnostics = [...validateColumns(schema, inputs.columns), ...validateQuery(schema, inputs.query)]
    return { valid: diagnostics.length === 0, diagnostics }
}
