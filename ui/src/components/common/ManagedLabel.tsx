import { Label } from '@gravity-ui/uikit'

import styles from './ManagedAlert.module.css'

/** ManagedAlert for one row of a table: the row is an object of its own, with its own label. */
export function ManagedLabel({ manager }: { manager?: string }) {
    if (!manager) {
        return null
    }
    return (
        <Label theme="info" size="xs" title={`Managed by ${manager}`} qa="managed-label" className={styles.label}>
            managed by {manager}
        </Label>
    )
}
