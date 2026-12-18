import { useCallback, useMemo, useState } from 'react'
import { Icon, Popover, Text } from '@gravity-ui/uikit'
import { TriangleExclamation } from '@gravity-ui/icons'
import { FlyqlEditor } from 'flyql-react'

import { fetchAutocomplete, fetchJSONKeys } from '@/api/explorer'
import { limitRefusal } from '@/api/guardrails'
import type { Source } from '@/api/sources'
import { useThemeControl } from '@/app/theme'
import { buildFlyqlColumnSchema, flyqlExample } from '@/sdk/flyql'
import { transformerRegistry } from './flyqlRegistries'
import { withoutScopeColumns } from './scopeSelection'
import styles from '@/components/form/FlyqlFilterField.module.css'
import own from './QueryEditor.module.css'

interface QueryEditorProps {
    source: Source
    value: string
    onChange: (value: string) => void
    onSubmit: () => void
    /** Bounds the autocomplete and key-discovery samples to what is on screen. */
    from: string | number
    to: string | number
    contextColumns: Record<string, string>
}

/**
 * The explorer's FlyQL filter box. Distinct from the form's `FlyqlFilterField`:
 * value autocomplete here is served from the data itself over the current time
 * range, rather than from a static list, because the point is to filter on
 * values that actually occur in the window being looked at.
 */
export function QueryEditor({ source, value, onChange, onSubmit, from, to, contextColumns }: QueryEditorProps) {
    const { theme } = useThemeControl()

    /**
     * Suggestions refused by a query limit. The box simply goes without them,
     * but silently would read as "no such values", so the reason sits beside
     * it until a later request gets through.
     */
    const [limited, setLimited] = useState('')

    const queryable = useMemo(() => withoutScopeColumns(source), [source])
    const schema = useMemo(() => buildFlyqlColumnSchema(queryable), [queryable])
    const placeholder = useMemo(() => flyqlExample(queryable), [queryable])

    const onAutocomplete = useCallback(
        async (column: string, typed: string) => {
            const response = await fetchAutocomplete(source.slug, {
                column,
                value: typed,
                from,
                to,
                context_columns: contextColumns,
            })
            if (!response.result || !response.data) {
                if (limitRefusal(response)) {
                    setLimited(response.errors.join('; '))
                }
                return { items: [], incomplete: false }
            }
            setLimited('')
            return { items: response.data.items, incomplete: response.data.incomplete }
        },
        [source.slug, from, to, contextColumns],
    )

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
                if (limitRefusal(response)) {
                    setLimited(response.errors.join('; '))
                }
                return []
            }
            setLimited('')
            return response.data.keys
        },
        [source.slug, from, to, contextColumns],
    )

    return (
        <div className={own.row}>
            <div className={`${styles.editor} ${own.grow}`}>
                <FlyqlEditor
                    value={value}
                    onChange={onChange}
                    onSubmit={onSubmit}
                    columns={schema}
                    registry={transformerRegistry}
                    onAutocomplete={onAutocomplete}
                    onKeyDiscovery={onKeyDiscovery}
                    dark={theme === 'dark'}
                    placeholder={placeholder}
                    hasClear
                    clearButtonLabel="Clear the query"
                />
            </div>
            {limited && (
                <Popover content={<Text className={own.warningText}>{limited}</Text>} placement="bottom-end">
                    <span className={own.warning} data-qa="query-autocomplete-limited">
                        <Icon data={TriangleExclamation} size={16} />
                    </span>
                </Popover>
            )}
        </div>
    )
}
