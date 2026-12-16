import { Flex, Icon } from '@gravity-ui/uikit'
import { FileText, LayoutCells } from '@gravity-ui/icons'

import type { SourceType } from '@/api/sources'

const TYPES = {
    logs: { label: 'Logs', icon: FileText },
    generic: { label: 'Generic', icon: LayoutCells },
}

export function SourceTypeBadge({ type }: { type: SourceType }) {
    const { label, icon } = TYPES[type] ?? TYPES.logs
    return (
        <Flex gap="spacing-1" alignItems="center">
            <Icon data={icon} size={16} />
            {label}
        </Flex>
    )
}
