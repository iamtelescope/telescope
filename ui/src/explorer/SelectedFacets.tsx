import { useState } from 'react'
import { Button, Flex, Icon, Label, Tooltip } from '@gravity-ui/uikit'
import { CodeMerge, TrashBin } from '@gravity-ui/icons'

import { FlyqlHighlight } from '@/components/common/FlyqlHighlight'
import { facetPath, selectedFacetCondition, type SelectedFacet } from './facets'
import styles from './SelectedFacets.module.css'

interface SelectedFacetsProps {
    selected: SelectedFacet[]
    types: Record<string, string>
    onRemove: (facet: SelectedFacet) => void
    onMoveToQuery: () => void
    onClear: () => void
}

/**
 * Grows and shrinks rather than appearing at once, so the page under it slides
 * instead of jumping. While it shrinks it keeps showing the values it had.
 */
export function SelectedFacets({ selected, types, onRemove, onMoveToQuery, onClear }: SelectedFacetsProps) {
    const open = selected.length > 0
    const [leaving, setLeaving] = useState<SelectedFacet[]>([])
    if (open && leaving !== selected) {
        setLeaving(selected)
    }
    const shown = open ? selected : leaving

    return (
        <div
            className={styles.reveal}
            data-open={open}
            inert={!open}
            onTransitionEnd={(event) => {
                if (!open && event.target === event.currentTarget) {
                    setLeaving([])
                }
            }}
        >
            <div className={styles.inner}>
                {shown.length > 0 && (
                    <Flex
                        gap="spacing-2"
                        alignItems="center"
                        wrap
                        className={styles.root}
                        qa={open ? 'explorer-selected-facets' : undefined}
                    >
                        {shown.map((s) => {
                            const condition = selectedFacetCondition(s, types[s.column] ?? '')
                            return (
                                <Tooltip
                                    key={`${facetPath(s)}\u0000${s.value ?? '\u0000null'}`}
                                    content={<FlyqlHighlight value={condition} mode="query" className={styles.full} />}
                                    className={styles.tip}
                                    openDelay={300}
                                >
                                    <Label
                                        size="s"
                                        theme={s.operator === '=' ? 'normal' : 'danger'}
                                        type="close"
                                        onCloseClick={() => onRemove(s)}
                                        className={styles.chip}
                                        qa={open ? 'explorer-selected-facet' : undefined}
                                    >
                                        <FlyqlHighlight value={condition} mode="query" className={styles.code} />
                                    </Label>
                                </Tooltip>
                            )
                        })}
                        <Tooltip content="Move to query: add these conditions to the query filter and clear them here">
                            <Button
                                view="flat-secondary"
                                size="s"
                                onClick={onMoveToQuery}
                                aria-label="Move to query"
                                qa={open ? 'explorer-facets-to-query' : undefined}
                            >
                                <Icon data={CodeMerge} size={14} />
                            </Button>
                        </Tooltip>
                        <Tooltip content="Clear all facets">
                            <Button
                                view="flat-secondary"
                                size="s"
                                onClick={onClear}
                                aria-label="Clear all facets"
                                qa={open ? 'explorer-facets-clear' : undefined}
                            >
                                <Icon data={TrashBin} size={14} />
                            </Button>
                        </Tooltip>
                    </Flex>
                )}
            </div>
        </div>
    )
}
