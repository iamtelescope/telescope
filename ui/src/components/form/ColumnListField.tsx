import { useMemo } from 'react'
import type { QAProps } from '@gravity-ui/uikit'
import { ColumnSchema, FlyqlColumns } from 'flyql-react'

import { useThemeControl } from '@/app/theme'
import { FormField } from './FormField'
import styles from './FlyqlFilterField.module.css'

interface ColumnListFieldProps extends QAProps {
    /** Omit to render the bare editor — the explorer's bar carries no labels. */
    label?: string
    value: string
    onChange: (value: string) => void
    /** Column name -> declared type, used for the autocomplete badges. */
    columns: { name: string; type: string }[]
    placeholder?: string
    error?: string
    required?: boolean
}

/**
 * A comma-separated list of column names, edited with FlyQL's columns editor so
 * the names autocomplete from the source's own schema.
 *
 * Transformers and renderers are deliberately NOT enabled: the server requires
 * every entry here to be a bare column name present in the columns map, so
 * offering `body|upper` would build an expression it rejects.
 */
export function ColumnListField({
    label,
    value,
    onChange,
    columns,
    placeholder,
    error,
    required,
    qa,
}: ColumnListFieldProps) {
    const { theme } = useThemeControl()

    const schema = useMemo(() => {
        const plain: Record<string, unknown> = {}
        for (const column of columns) {
            plain[column.name] = { type: column.type || 'string', suggest: true }
        }
        return ColumnSchema.fromPlainObject(plain)
    }, [columns])

    const editor = (
        // The marker goes on the wrapper: FlyqlColumns is a third-party editor
        // that takes no qa of its own, and its textarea is what a test types
        // into.
        <div className={styles.editor} data-qa={qa}>
            {/* capabilities is read once at mount, so it is a constant here
                rather than something that can change. */}
            <FlyqlColumns
                value={value}
                onChange={onChange}
                columns={schema}
                capabilities={{ transformers: false, renderers: false }}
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
