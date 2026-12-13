/**
 * flyql-react ships untranspiled JSX with no bundled types. Only the surface
 * Telescope actually uses is declared here.
 */
declare module 'flyql-react' {
    import type { ReactNode, Ref } from 'react'

    export interface FlyqlDiagnostic {
        message: string
        severity?: string
        start?: number
        end?: number
    }

    export interface FlyqlEditorHandle {
        focus(): void
        blur(): void
        getQueryStatus(): unknown
        flushDiagnostics(): void
    }

    /** What `onAutocomplete` must resolve to — mirrors the server's shape. */
    export interface FlyqlAutocompleteResult {
        items: string[]
        incomplete: boolean
    }

    /** One key found inside a schemaless column, from `onKeyDiscovery`. */
    export interface FlyqlDiscoveredKey {
        name: string
        type: string
        has_children: boolean
    }

    export interface FlyqlEditorProps {
        value?: string
        onChange?: (value: string) => void
        columns?: unknown
        parameters?: unknown[]
        placeholder?: string
        autofocus?: boolean
        debug?: boolean
        debounceMs?: number
        dark?: boolean
        registry?: unknown
        /**
         * Rendered inside the field, ahead of the query text, in the prefix
         * slot it shares with the icon. A string label also becomes the
         * input's accessible name. Added in flyql 1.2.0.
         */
        label?: ReactNode
        /** `false` drops the built-in magnifier glyph. */
        icon?: ReactNode | (() => ReactNode) | false
        /**
         * `false` refuses line breaks: Shift+Enter stops inserting one and
         * pasted newlines are collapsed to spaces. For fields that sit in a
         * toolbar row and must stay one line high.
         */
        multiline?: boolean
        /**
         * Renders a clear button at the trailing edge, shown only while there
         * is something to clear. Clearing fires `onChange('')` like any other
         * edit and returns focus to the input.
         */
        hasClear?: boolean
        /** Accessible name for the clear button. Defaults to "Clear". */
        clearButtonLabel?: string
        onSubmit?: () => void
        onParseError?: (error: unknown) => void
        onFocus?: () => void
        onBlur?: () => void
        onDiagnostics?: (diagnostics: FlyqlDiagnostic[]) => void
        /** Called with the column under the caret and the value typed so far. */
        onAutocomplete?: (column: string, value: string) => Promise<FlyqlAutocompleteResult>
        /** Called with the column and the path walked into it so far. */
        onKeyDiscovery?: (column: string, segments: string[]) => Promise<FlyqlDiscoveredKey[]>
        ref?: Ref<FlyqlEditorHandle>
    }

    export const FlyqlEditor: (props: FlyqlEditorProps) => JSX.Element

    export interface FlyqlColumnsProps extends Omit<FlyqlEditorProps, 'parameters'> {
        /** Read once at mount; remount with a `key` to change it. */
        capabilities?: { transformers?: boolean; renderers?: boolean }
        rendererRegistry?: unknown
        loading?: ReactNode | (() => ReactNode)
        onParsedChange?: (columns: unknown) => void
    }

    export const FlyqlColumns: (props: FlyqlColumnsProps) => JSX.Element

    export class ColumnSchema {
        static fromPlainObject(obj: Record<string, unknown>): ColumnSchema
    }
    export class Column {}
    export class EditorEngine {}
    export class ColumnsEngine {}
}
