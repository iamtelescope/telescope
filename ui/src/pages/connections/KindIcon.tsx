import { Flex } from '@gravity-ui/uikit'

import clickhouse from '@/assets/clickhouse.png'
import docker from '@/assets/docker.png'
import kubernetes from '@/assets/kubernetes.png'
import starrocks from '@/assets/starrocks.png'
import { KIND_LABELS, type ConnectionKind } from '@/api/connections'
import styles from './KindIcon.module.css'

const ICONS: Record<ConnectionKind, string> = {
    clickhouse,
    starrocks,
    docker,
    kubernetes,
}

interface KindIconProps {
    kind: string
    size?: number
}

export function KindIcon({ kind, size = 20 }: KindIconProps) {
    const src = ICONS[kind as ConnectionKind]
    if (!src) {
        return null
    }
    return <img src={src} alt="" width={size} height={size} className={styles.icon} />
}

interface KindBadgeProps {
    kind: string
    size?: number
    /** Overrides the kind name — used when the logo labels a connection. */
    label?: string
}

/** Logo plus a label — the standard way a kind is shown. */
export function KindBadge({ kind, size = 20, label }: KindBadgeProps) {
    // gap 1: the logo and its name are one label, not two things side by side,
    // so they sit closer than the form's field spacing.
    return (
        <Flex gap="spacing-1" alignItems="center">
            <KindIcon kind={kind} size={size} />
            {label ?? KIND_LABELS[kind as ConnectionKind] ?? kind}
        </Flex>
    )
}
