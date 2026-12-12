import type { ParsedColumn } from '@/api/explorer'

export declare const transformerRegistry: {
    get(name: string): unknown
}

export declare const rendererRegistry: {
    get(name: string): unknown
}

export interface RenderedCell {
    /** Transformed value, or the raw value if any stage threw. */
    value: unknown
    /** True when `value` is an HTML string produced by a renderer. */
    isHtml: boolean
}

export declare function applyColumnPipeline(column: ParsedColumn, value: unknown): RenderedCell
