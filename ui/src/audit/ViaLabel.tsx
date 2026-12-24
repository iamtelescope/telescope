import { Flex, Icon, Tooltip, type IconData } from '@gravity-ui/uikit'
import { Code, Display, Gear, LogoMcp, Terminal } from '@gravity-ui/icons'

import type { AuditEvent } from '@/api/audit'
import { apiClient, type ApiClient } from './via'

const VIA: Record<string, { label: string; icon: IconData }> = {
    ui: { label: 'UI', icon: Display },
    api: { label: 'API', icon: Code },
    mcp: { label: 'MCP', icon: LogoMcp },
    system: { label: 'System', icon: Gear },
}

const CLIENTS: Record<ApiClient, { label: string; icon: IconData }> = {
    cli: { label: 'CLI', icon: Terminal },
    terraform: { label: 'Terraform', icon: Code },
}

/** The way a change came in; for a call to the API, the client when its User-Agent names one. */
export function ViaLabel({ event }: { event: Pick<AuditEvent, 'via' | 'user_agent'> }) {
    const client = apiClient(event.via, event.user_agent)
    const shown = client ? CLIENTS[client] : VIA[event.via]
    if (!shown) {
        return <>{event.via}</>
    }
    const label = (
        <Flex as="span" inline gap="spacing-2" alignItems="center" qa="audit-via">
            <Icon data={shown.icon} size={14} />
            {shown.label}
        </Flex>
    )
    return client ? <Tooltip content="based on User-Agent">{label}</Tooltip> : label
}
