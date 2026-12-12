import { useMemo } from 'react'
import { ColumnSchema, FlyqlEditor } from 'flyql-react'

import { useThemeControl } from '@/app/theme'
import { FormField } from './FormField'
import styles from './FlyqlFilterField.module.css'

/** Column name -> the distinct values autocomplete should offer, if known. */
export type FlyqlColumnValues = Record<string, string[]>

interface FlyqlFilterFieldProps {
    /** Omit to render the bare editor — the explorer's bar carries no labels. */
    label?: string
    value: string
    onChange: (value: string) => void
    /** Enter in the editor, for a field that runs a search rather than sits in a form. */
    onSubmit?: () => void
    /**
     * Columns the expression may reference: flat names, or FlyQL's plain-object
     * schema when the thing being filtered is a nested object and `a.b` has to
     * resolve segment by segment.
     */
    columns: string[] | Record<string, unknown>
    /**
     * Known values per column. Marking columns `autocomplete` matters even when
     * empty: without it FlyQL reports "autocompletion is disabled for this
     * column" whenever the caret sits in a value, which is noise. With it and
     * no values, the panel simply stays empty.
     */
    values?: FlyqlColumnValues
    placeholder?: string
    error?: string
    required?: boolean
}

/**
 * Any field whose contents are a FlyQL expression. Gives column autocomplete
 * and syntax highlighting instead of a bare text box, so "what can I filter
 * on?" is something the field answers itself.
 */
export function FlyqlFilterField({
    label,
    value,
    onChange,
    onSubmit,
    columns,
    values,
    placeholder,
    error,
    required,
}: FlyqlFilterFieldProps) {
    const { theme } = useThemeControl()

    // The editor re-reads `columns`, so newly discovered values widen
    // autocomplete without remounting.
    const schema = useMemo(() => {
        if (!Array.isArray(columns)) {
            return ColumnSchema.fromPlainObject(columns)
        }
        const plain: Record<string, unknown> = {}
        for (const name of columns) {
            plain[name] = {
                type: 'string',
                suggest: true,
                autocomplete: true,
                values: values?.[name] ?? [],
            }
        }
        return ColumnSchema.fromPlainObject(plain)
    }, [columns, values])

    const editor = (
        <div className={styles.editor}>
            <FlyqlEditor
                value={value}
                onChange={onChange}
                onSubmit={onSubmit}
                columns={schema}
                dark={theme === 'dark'}
                placeholder={placeholder}
            />
        </div>
    )

    if (!label) {
        return editor
    }

    return (
        <FormField label={label} error={error} required={required}>
            {() => editor}
        </FormField>
    )
}
