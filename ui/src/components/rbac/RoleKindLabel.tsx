import { Flex, Icon, type IconData } from '@gravity-ui/uikit'
import { Database, FaceRobot, Globe, PlugConnection } from '@gravity-ui/icons'

import { roleKindLabel, ROLE_KINDS, type RoleKind } from '@/api/roles'

/** The same icons as the menu sections the kinds are named after; global, which has none, is the globe. */
const ICONS: Record<RoleKind, IconData> = {
    global: Globe,
    source: Database,
    connection: PlugConnection,
    service_account: FaceRobot,
}

/** A kind of role -- Global, Source, Connection, Service account -- with its icon. */
export function RoleKindLabel({ kind }: { kind: string }) {
    const icon = ICONS[kind as RoleKind]
    return (
        <Flex gap="spacing-2" alignItems="center">
            {icon && <Icon data={icon} size={14} />}
            <span>{roleKindLabel(kind)}</span>
        </Flex>
    )
}

/** The kinds as Select options, each drawn with its icon. */
export const ROLE_KIND_OPTIONS = ROLE_KINDS.map((k) => ({
    value: k.value,
    text: k.content,
    content: <RoleKindLabel kind={k.value} />,
}))
