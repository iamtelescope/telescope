import { Icon, PlaceholderContainer } from '@gravity-ui/uikit'
import { Lock } from '@gravity-ui/icons'

import styles from './AccessDenied.module.css'

interface AccessDeniedProps {
    message?: string
}

export function AccessDenied({ message }: AccessDeniedProps) {
    return (
        <PlaceholderContainer
            size="m"
            align="center"
            direction="column"
            image={<Icon data={Lock} size={40} className={styles.icon} />}
            title="Access denied"
            description={message ?? "You don't have permission to view this page."}
        />
    )
}
