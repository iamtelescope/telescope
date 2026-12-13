/**
 * The commands that connect an MCP client to this server. Kept apart from the
 * component so that the text of a command has a test.
 */

/** The client ID of a program on the user's computer; see setup/mcp-clients in the docs. */
export const BUILTIN_CLIENT_ID = 'telescope-mcp'

/** Stands in the command where the user puts their API token. */
export const TOKEN_PLACEHOLDER = 'tlsc_…'

export type McpClient = 'claude-code' | 'codex'

export interface McpCommand {
    /** What the command is for, shown above it. */
    title: string
    text: string
}

/** The address of the MCP endpoint, from the address the page was opened at. */
export function mcpEndpoint(origin: string, basePath: string): string {
    return `${origin}${basePath}/mcp`
}

/**
 * `oauth` says whether the server lets a client sign in through the browser.
 * Without it the only credential is an API token, which Claude Code takes in
 * a header and Codex from an environment variable named in its config file.
 */
export function mcpCommands(client: McpClient, endpoint: string, oauth: boolean): McpCommand[] {
    if (client === 'claude-code') {
        return oauth
            ? [
                  {
                      title: 'Add the server, then run /mcp in Claude Code and sign in',
                      text: `claude mcp add --transport http --client-id ${BUILTIN_CLIENT_ID} telescope ${endpoint}`,
                  },
              ]
            : [
                  {
                      title: 'Add the server with an API token',
                      text: `claude mcp add --transport http telescope ${endpoint} --header "Authorization: Bearer ${TOKEN_PLACEHOLDER}"`,
                  },
              ]
    }
    return oauth
        ? [
              {
                  title: 'Add the server',
                  text: `codex mcp add telescope --url ${endpoint} --oauth-client-id ${BUILTIN_CLIENT_ID}`,
              },
              { title: 'Sign in', text: 'codex mcp login telescope' },
          ]
        : [
              {
                  title: 'Put an API token in the environment of Codex',
                  text: `export TELESCOPE_TOKEN=${TOKEN_PLACEHOLDER}`,
              },
              {
                  title: 'Name the variable in ~/.codex/config.toml',
                  text: `[mcp_servers.telescope]\nurl = "${endpoint}"\nbearer_token_env_var = "TELESCOPE_TOKEN"`,
              },
          ]
}
