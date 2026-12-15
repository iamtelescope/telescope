import { Button, Icon, Tooltip } from '@gravity-ui/uikit'
import { LayoutSideContentLeft } from '@gravity-ui/icons'

import styles from './FacetsPanel.module.css'

interface FacetsToggleProps {
    open: boolean
    onToggle: () => void
    disabled?: boolean
}

/** The one control of the facets panel: in its top left corner when open, in the same corner of the table when closed. */
export function FacetsToggle({ open, onToggle, disabled = false }: FacetsToggleProps) {
    const hint = disabled
        ? 'No column of this source is allowed in facets. Turn on Allow in Facets for a column in the source settings.'
        : open
          ? 'Hide facets'
          : 'Show facets'
    return (
        <Tooltip content={hint}>
            <span className={styles.toggle}>
                <Button
                    view={open ? 'flat' : 'outlined'}
                    size="m"
                    onClick={onToggle}
                    disabled={disabled}
                    selected={open}
                    aria-label={open ? 'Hide facets' : 'Show facets'}
                    qa="explorer-facets-toggle"
                >
                    <Icon data={LayoutSideContentLeft} size={16} />
                </Button>
            </span>
        </Tooltip>
    )
}
