import { useState } from 'react'
import { Alert, Card, ClipboardButton, Flex, Link, SegmentedRadioGroup, Text } from '@gravity-ui/uikit'

import { useAppConfig } from '@/app/BootstrapProvider'
import { BASE_PATH } from '@/app/basePath'
import { mcpCommands, mcpEndpoint, type McpClient } from './mcpCommands'
import styles from './McpConnectGuide.module.css'

const CLIENTS: { value: McpClient; content: string }[] = [
    { value: 'claude-code', content: 'Claude Code' },
    { value: 'codex', content: 'Codex' },
]

/**
 * How to connect a client, with the address of this server already in the
 * commands. A connection is made from the client, so without this the page
 * could only show an empty table and send the user to look for the docs.
 */
export function McpConnectGuide() {
    const config = useAppConfig()
    const [client, setClient] = useState<McpClient>('claude-code')
    const oauth = config.mcp.oauth_resource !== ''
    // The address the server config names is the one a token is bound to, so it
    // wins over the address this page happens to be open at.
    const endpoint = config.mcp.oauth_resource || mcpEndpoint(window.location.origin, BASE_PATH)
    const docs = config.docs_url ? `${config.docs_url.replace(/\/+$/, '')}/setup/mcp-clients/` : ''

    if (!config.mcp.enabled) {
        return (
            <Alert
                theme="info"
                qa="mcp-connect-guide"
                title="The MCP server is off"
                message="An administrator turns it on with mcp.enabled in the server config."
            />
        )
    }

    return (
        <Card view="outlined" className={styles.card} qa="mcp-connect-guide">
            <Flex direction="column" gap="spacing-3">
                <Flex alignItems="center" justifyContent="space-between" gap="spacing-3" wrap>
                    <Text variant="subheader-2">Connect a client</Text>
                    <SegmentedRadioGroup
                        size="s"
                        value={client}
                        onUpdate={(value) => setClient(value as McpClient)}
                        options={CLIENTS}
                    />
                </Flex>
                {mcpCommands(client, endpoint, oauth).map((command) => (
                    <Flex key={command.text} direction="column" gap="spacing-1">
                        <Text variant="body-1" color="secondary">
                            {command.title}
                        </Text>
                        <Flex
                            className={styles.command}
                            alignItems="center"
                            justifyContent="space-between"
                            gap="spacing-2"
                        >
                            <span className={styles.text}>{command.text}</span>
                            <ClipboardButton text={command.text} size="s" />
                        </Flex>
                    </Flex>
                ))}
                <Text variant="body-1" color="secondary">
                    {oauth
                        ? 'The browser then opens the consent screen of Telescope, where you pick what the client may do. A client with no browser uses an API token instead.'
                        : 'Sign-in through the browser is off on this server: it needs http.public_base_url in the server config, as an https:// address or http:// on localhost. Until then a client uses an API token, which you make on the API tokens page; it does not show in the table below.'}
                    {docs && (
                        <>
                            {' '}
                            <Link href={docs} target="_blank" rel="noreferrer">
                                Other clients and API tokens
                            </Link>
                        </>
                    )}
                </Text>
            </Flex>
        </Card>
    )
}
