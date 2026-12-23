import { Alert } from '@gravity-ui/uikit'

import styles from './ManagedAlert.module.css'

interface ManagedAlertProps {
    /** The label of the object; nothing is shown when it is empty. */
    manager?: string
    /** What the object is, for the sentence: "connection", "role", ... */
    what: string
}

/*
 * The banner of an object that another tool, such as Terraform, manages. The
 * label is text from a client: React renders it as text, never as markup.
 */
export function ManagedAlert({ manager, what }: ManagedAlertProps) {
    if (!manager) {
        return null
    }
    return (
        <Alert
            theme="info"
            title={`Managed by ${manager}`}
            message={`Change this ${what} in ${manager}: a change made here can be undone the next time it runs. Telescope asks before it saves one.`}
            qa="managed-alert"
            className={styles.alert}
        />
    )
}
