/**
 * `flyql` ships as untranspiled ESM with no bundled types. Only the surface
 * Telescope actually calls is declared here — see `src/sdk/flyql.ts` and
 * `src/sdk/flyqlValidator.ts`.
 *
 * The diagnose() signatures are positional (JS has no kwargs) and differ
 * between core and columns; they are pinned in the validator so a future flyql
 * release that inserts a parameter only has to be reconciled in one place.
 */
declare module 'flyql' {
    export class ColumnSchema {
        static fromPlainObject(obj: Record<string, unknown>): ColumnSchema
    }

    /** A parsed query. `root` is null for degenerate input. */
    export interface ParsedQuery {
        root: unknown | null
    }

    export function parse(text: string): ParsedQuery

    /** Builds a key from its segments, with quotes only where the parser needs them. */
    export function formatKey(segments: string[]): string

    export function diagnose(ast: unknown, schema: ColumnSchema, registry?: unknown): RawDiagnostic[]

    /** flyql reports an unrecognised column under this code. */
    export const CODE_UNKNOWN_COLUMN: string

    export interface RawDiagnostic {
        message: string
        code?: string
        severity?: string
        range?: { start: number; end?: number } | null
    }
}

declare module 'flyql/columns' {
    import type { ColumnSchema, RawDiagnostic } from 'flyql'

    export interface ParsedColumnExpr {
        name: string
    }

    export function parse(
        text: string,
        capabilities?: { transformers?: boolean; renderers?: boolean },
    ): ParsedColumnExpr[]

    export function diagnose(
        parsed: ParsedColumnExpr[],
        schema: ColumnSchema,
        registry?: unknown,
        rendererRegistry?: unknown,
    ): RawDiagnostic[]
}

declare module 'flyql/generators/clickhouse' {
    export function normalizeClickHouseType(type: string): string
}

declare module 'flyql/generators/starrocks' {
    export function normalizeStarRocksType(type: string): string
}

declare module 'flyql/highlight' {
    /**
     * Standalone syntax highlighter -- no editor, no DOM, no schema. Returns an
     * HTML string of `<span class="flyql-*">` tokens styled by the same CSS
     * variables the editor uses, with the text HTML-escaped on the way through.
     */
    export function highlight(text: string, options?: { mode?: 'query' | 'columns' }): string
}

declare module 'flyql/matcher' {
    /** A LIKE pattern made ready for `matchLike`. */
    export interface CompiledLike {
        readonly ignoreCase: boolean
    }

    /** `%` is any text, `_` one character; a backslash before one of them makes it plain. */
    export function compileLike(pattern: string, ignoreCase?: boolean): CompiledLike

    /** Throws when the comparison needs more than `maxSteps` steps. */
    export function matchLike(compiled: CompiledLike, value: string, maxSteps?: number): boolean

    export class Record {
        constructor(data: globalThis.Record<string, unknown>)
    }

    export class Evaluator {
        /** Throws on `~` and `!~` when no regex engine is given. */
        evaluate(node: unknown, record: Record): boolean
    }
}
