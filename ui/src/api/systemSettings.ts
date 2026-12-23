import { http, type UIResponse } from './http'

/** Who may use MCP: everyone, only holders of the global use_mcp permission, or nobody. */
export type McpAccess = 'everyone' | 'permission' | 'off'

/** server/internal/web/handlers/settings settingsJSON. */
export interface SystemSettings {
    mcp_access: McpAccess
    update_time?: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

const PATH = '/ui/v1/system-settings'

export function getSystemSettings(signal?: AbortSignal): Promise<UIResponse<SystemSettings>> {
    return http.get<SystemSettings>(PATH, signal)
}

export function updateSystemSettings(settings: SystemSettings): Promise<UIResponse<SystemSettings>> {
    return http.patch<SystemSettings>(PATH, { mcp_access: settings.mcp_access })
}
