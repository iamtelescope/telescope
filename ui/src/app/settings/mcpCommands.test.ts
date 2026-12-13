import { describe, expect, it } from 'vitest'

import { mcpCommands, mcpEndpoint } from './mcpCommands'

describe('mcpEndpoint', () => {
    it('is the origin and /mcp at the root', () => {
        expect(mcpEndpoint('http://localhost:9898', '')).toBe('http://localhost:9898/mcp')
    })

    it('keeps the subpath the server is under', () => {
        expect(mcpEndpoint('https://example.com', '/telescope')).toBe('https://example.com/telescope/mcp')
    })
})

describe('mcpCommands', () => {
    const endpoint = 'https://telescope.example.com/mcp'
    const texts = (...args: Parameters<typeof mcpCommands>) => mcpCommands(...args).map((c) => c.text)

    it('gives Claude Code one command with the built-in client', () => {
        expect(texts('claude-code', endpoint, true)).toEqual([
            'claude mcp add --transport http --client-id telescope-mcp telescope https://telescope.example.com/mcp',
        ])
    })

    it('gives Codex the add and the login', () => {
        expect(texts('codex', endpoint, true)).toEqual([
            'codex mcp add telescope --url https://telescope.example.com/mcp --oauth-client-id telescope-mcp',
            'codex mcp login telescope',
        ])
    })

    it('gives Claude Code a header when there is no sign-in', () => {
        expect(texts('claude-code', endpoint, false)).toEqual([
            'claude mcp add --transport http telescope https://telescope.example.com/mcp --header "Authorization: Bearer tlsc_…"',
        ])
    })

    it('gives Codex a variable and a config block when there is no sign-in', () => {
        expect(texts('codex', endpoint, false)).toEqual([
            'export TELESCOPE_TOKEN=tlsc_…',
            '[mcp_servers.telescope]\nurl = "https://telescope.example.com/mcp"\nbearer_token_env_var = "TELESCOPE_TOKEN"',
        ])
    })
})
