export type ApiClient = 'cli' | 'terraform'

/**
 * The client behind a call to the public API, from the start of its
 * User-Agent: telescopectl and the Terraform provider name themselves there.
 * Null for any other client, and for a User-Agent the reader may not see.
 */
export function apiClient(via: string, userAgent: string | null): ApiClient | null {
    if (via !== 'api' || !userAgent) {
        return null
    }
    if (userAgent.startsWith('telescopectl/')) {
        return 'cli'
    }
    if (userAgent.startsWith('terraform-provider-telescope/')) {
        return 'terraform'
    }
    return null
}
