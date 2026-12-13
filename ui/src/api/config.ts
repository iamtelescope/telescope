import { http } from './http'
import { defaultConfig, isSafeExternalUrl, type AppConfig, type KubeconfigConfig } from './types'

function asUrl(value: unknown): string {
    return typeof value === 'string' && isSafeExternalUrl(value) ? value : ''
}

function asKubeconfig(value: unknown): KubeconfigConfig {
    if (typeof value !== 'object' || value === null) {
        return defaultConfig.kubeconfig
    }
    const v = value as Partial<KubeconfigConfig>
    return {
        enabled: v.enabled === true,
        allowed_paths: Array.isArray(v.allowed_paths)
            ? v.allowed_paths.filter((p): p is string => typeof p === 'string')
            : [],
    }
}

function asMcpLogs(value: unknown): AppConfig['mcp_logs'] {
    if (typeof value !== 'object' || value === null) {
        return defaultConfig.mcp_logs
    }
    const v = value as Partial<AppConfig['mcp_logs']>
    return {
        max_rows: typeof v.max_rows === 'number' ? v.max_rows : 0,
        max_bytes: typeof v.max_bytes === 'number' ? v.max_bytes : 0,
    }
}

function asMcp(value: unknown): AppConfig['mcp'] {
    if (typeof value !== 'object' || value === null) {
        return defaultConfig.mcp
    }
    const v = value as Partial<AppConfig['mcp']>
    return {
        enabled: v.enabled === true,
        oauth_resource: typeof v.oauth_resource === 'string' ? v.oauth_resource : '',
    }
}

// Config drives two optional footer links and the kubeconfig and in-cluster
// auth modes of the Kubernetes connection form. A failure here must not block
// the app, so it degrades to both links hidden and both modes off; the server
// checks the mode again on save. A link flag is only honoured when its URL is actually
// usable -- otherwise the link renders and goes nowhere.
export async function fetchConfig(signal?: AbortSignal): Promise<AppConfig> {
    const response = await http.get<Partial<AppConfig>>('/ui/v1/config', signal)
    if (!response.result || typeof response.data !== 'object' || response.data === null) {
        return defaultConfig
    }

    const githubUrl = asUrl(response.data.github_url)
    const docsUrl = asUrl(response.data.docs_url)

    return {
        github_url: githubUrl,
        docs_url: docsUrl,
        show_github_url: Boolean(response.data.show_github_url) && githubUrl !== '',
        show_docs_url: Boolean(response.data.show_docs_url) && docsUrl !== '',
        kubeconfig: asKubeconfig(response.data.kubeconfig),
        in_cluster: response.data.in_cluster === true,
        mcp_logs: asMcpLogs(response.data.mcp_logs),
        mcp: asMcp(response.data.mcp),
    }
}
