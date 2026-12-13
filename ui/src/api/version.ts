import { http, type UIResponse } from './http'

export interface BuildInfo {
    version: string
    commit: string
}

export function fetchVersion(signal?: AbortSignal): Promise<UIResponse<BuildInfo>> {
    return http.get<BuildInfo>('/ui/v1/version', signal)
}
