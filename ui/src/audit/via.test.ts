import { describe, expect, it } from 'vitest'

import { apiClient } from './via'

describe('apiClient', () => {
    it('knows telescopectl, with and without an agent behind it', () => {
        expect(apiClient('api', 'telescopectl/1.2.0 telescope-go/v1.2.0 grpc-go/1.84.0')).toBe('cli')
        expect(apiClient('api', 'telescopectl/dev (agent: claude-code) telescope-go/v0.0.0 grpc-go/1.84.0')).toBe('cli')
    })

    it('knows the Terraform provider, with and without a Terraform version', () => {
        expect(
            apiClient(
                'api',
                'terraform-provider-telescope/1.0.0 (terraform 1.11.0) telescope-go/v1.2.0 grpc-go/1.84.0',
            ),
        ).toBe('terraform')
        expect(apiClient('api', 'terraform-provider-telescope/1.0.0 telescope-go/v1.2.0')).toBe('terraform')
    })

    it('leaves any other client of the API alone', () => {
        expect(apiClient('api', 'telescope-go/v1.2.0 grpc-go/1.84.0')).toBeNull()
        expect(apiClient('api', 'grpcurl/1.9 telescopectl/1.2.0')).toBeNull()
    })

    it('has nothing to say when the User-Agent is hidden or not kept', () => {
        expect(apiClient('api', null)).toBeNull()
        expect(apiClient('api', '')).toBeNull()
    })

    it('reads the User-Agent of an API call only', () => {
        expect(apiClient('ui', 'telescopectl/1.2.0')).toBeNull()
        expect(apiClient('mcp', 'telescopectl/1.2.0')).toBeNull()
    })
})
