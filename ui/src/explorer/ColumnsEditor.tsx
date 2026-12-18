import { useCallback, useMemo } from 'react'
import { FlyqlColumns } from 'flyql-react'

import { fetchJSONKeys } from '@/api/explorer'
import type { Source } from '@/api/sources'
import { useThemeControl } from '@/app/theme'
import { buildFlyqlColumnSchema, columnsExample } from '@/sdk/flyql'
import { rendererRegistry, transformerRegistry } from './flyqlRegistries'
import styles from '@/components/form/FlyqlFilterField.module.css'

interface ColumnsEditorProps {
    source: Source
    value: string
    onChange: (value: string) => void
    onSubmit: () => void
    /** Bounds the key-discovery sample to what is on screen. */
    from: string | number
    to: string | number
    contextColumns: Record<string, string>
}

/**
 * The explorer's columns box. Distinct from the form's `ColumnListField`:
 * here transformers and renderers ARE enabled, because the explorer accepts
 * full pipelines (`body|json|pretty`) and `LogTable` renders them. The form
 * takes bare column names only, so it deliberately keeps them off.
 */
export function ColumnsEditor({ source, value, onChange, onSubmit, from, to, contextColumns }: ColumnsEditorProps) {
    const { theme } = useThemeControl()

    const schema = useMemo(() => buildFlyqlColumnSchema(source), [source])
    const placeholder = useMemo(() => columnsExample(source), [source])

    /**
     * Nested keys inside a JSON column are not in the schema — they are sampled
     * from the data on demand. A failure degrades to no suggestions rather than
     * surfacing an error, since the user can always type the path out.
     */
    const onKeyDiscovery = useCallback(
        async (column: string, segments: string[]) => {
            const response = await fetchJSONKeys(source.slug, {
                column,
                segments,
                from,
                to,
                context_columns: contextColumns,
            })
            if (!response.result || !response.data) {
                return []
            }
            return response.data.keys
        },
        [source.slug, from, to, contextColumns],
    )

    return (
        <div className={styles.editor}>
            {/* `capabilities` is read once at mount, so it is a constant. */}
            <FlyqlColumns
                value={value}
                onChange={onChange}
                onSubmit={onSubmit}
                columns={schema}
                capabilities={{ transformers: true, renderers: true }}
                registry={transformerRegistry}
                rendererRegistry={rendererRegistry}
                onKeyDiscovery={onKeyDiscovery}
                dark={theme === 'dark'}
                placeholder={placeholder}
                hasClear
                clearButtonLabel="Clear the columns"
            />
        </div>
    )
}
