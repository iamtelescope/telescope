import { useId, type ReactNode } from 'react'
import { Text } from '@gravity-ui/uikit'
import type { QAProps } from '@gravity-ui/uikit'

import styles from './FormField.module.css'

// Extends Gravity's own QAProps, so a component of this app's takes `qa` and
// renders data-qa exactly the way a component of the library's does -- one
// convention, whoever wrote the component.
interface FormFieldProps extends QAProps {
    label: string
    error?: string
    required?: boolean
    children: (id: string) => ReactNode
}

// Gravity's TextInput `label` prop renders the label INSIDE the control. Forms
// in Telescope put the label above the field instead, so this is the wrapper
// every form field goes through.
export function FormField({ label, error, required, qa, children }: FormFieldProps) {
    const id = useId()

    return (
        <div className={styles.field} data-qa={qa}>
            <label htmlFor={id} className={styles.label}>
                <Text variant="body-1">{label}</Text>
                {required && <span className={styles.required}>*</span>}
            </label>
            {children(id)}
            {error && (
                <Text variant="body-1" className={styles.error}>
                    {error}
                </Text>
            )}
        </div>
    )
}
