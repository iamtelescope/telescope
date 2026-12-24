import { Button, Flex, Icon, Tooltip, type IconData } from '@gravity-ui/uikit'
import { Bulb, CurlyBrackets, FontCursor, Funnel, LayersVertical } from '@gravity-ui/icons'

import type { ColumnDraft } from '@/api/sources'
import styles from './ColumnToggles.module.css'

type Flag = 'autocomplete' | 'suggest' | 'jsonstring' | 'group_by' | 'facet'

/** The switches of a column, in the order of the icons and of the opened card. */
export const COLUMN_FLAGS: { flag: Flag; name: string; icon: IconData }[] = [
    { flag: 'autocomplete', name: 'Autocomplete', icon: FontCursor },
    { flag: 'suggest', name: 'Suggest', icon: Bulb },
    { flag: 'jsonstring', name: 'Treat as JSON string', icon: CurlyBrackets },
    { flag: 'group_by', name: 'Allow in GROUP BY', icon: LayersVertical },
    { flag: 'facet', name: 'Allow in Facets', icon: Funnel },
]

interface ColumnTogglesProps {
    column: ColumnDraft
    canBeFacet: boolean
    onChange: (patch: Partial<ColumnDraft>) => void
}

/**
 * The switches of a column as icons, for the closed card. Each has one place in
 * every row, so a setting reads down the list as a column: one that the column
 * cannot have leaves its place empty.
 */
export function ColumnToggles({ column, canBeFacet, onChange }: ColumnTogglesProps) {
    return (
        <Flex gap="spacing-1" alignItems="center">
            {COLUMN_FLAGS.map(({ flag, name, icon }) => {
                if (flag === 'facet' && !canBeFacet) {
                    return <span key={flag} className={styles.empty} />
                }
                const on = column[flag]
                return (
                    <Tooltip key={flag} content={`${name}: ${on ? 'on' : 'off'}`} openDelay={300}>
                        <Button
                            view="flat"
                            size="s"
                            selected={on}
                            aria-label={`${name}, ${column.name || 'new column'}`}
                            className={on ? styles.on : styles.off}
                            onClick={() => onChange({ [flag]: !on })}
                            qa={`source-column-toggle-${flag}-${column.name}`}
                        >
                            <Icon data={icon} size={16} />
                        </Button>
                    </Tooltip>
                )
            })}
        </Flex>
    )
}
