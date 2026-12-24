import { Alert } from '@gravity-ui/uikit'

import styles from './ManagedAlert.module.css'
import { UnmanageControl, type Unmanage } from './Unmanage'

interface ManagedAlertProps {
    /** The label of the object; nothing is shown when it is empty. */
    manager?: string
    /** What the object is, for the sentence: "connection", "role", ... */
    what: string
    /** Unset for a reader who may not edit the object: there is no button then. */
    unmanage?: Unmanage
}

/*
 * The banner of an object that another tool, such as Terraform, manages. The
 * label is text from a client: React renders it as text, never as markup.
 */
export function ManagedAlert({ manager, what, unmanage }: ManagedAlertProps) {
    if (!manager) {
        return null
    }
    return (
        <Alert
            theme="info"
            title={`Managed by ${manager}`}
            message={`Change this ${what} in ${manager}: a change made here can be undone the next time it runs. Telescope asks before it saves one.`}
            actions={
                unmanage && (
                    <Alert.Actions>
                        <UnmanageControl
                            manager={manager}
                            what={what}
                            unmanage={unmanage}
                            trigger={(ask) => (
                                <Alert.Action view="outlined" onClick={ask} qa="managed-remove">
                                    Remove from {manager} management
                                </Alert.Action>
                            )}
                        />
                    </Alert.Actions>
                )
            }
            qa="managed-alert"
            className={styles.alert}
        />
    )
}
