import { createHash, randomBytes } from 'node:crypto'
import http from 'node:http'
import net from 'node:net'

import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, watchForErrors } from './support'

/*
 * The OAuth server for MCP clients, end to end, with nothing stubbed: a client
 * on this machine sends the browser to Telescope, a person signs in and
 * allows it under a name, the client trades the code for tokens, refreshes
 * them, calls the MCP endpoint with the access token, the person gives the
 * connection more in the settings -- and the same token has it at once -- and
 * then revokes the connection there.
 *
 * The OAuth server turns on only behind https or on a loopback address, and
 * the suite's server is reached by a container name. So the suite's server is
 * configured as `http://localhost:9898`, and this file opens that address
 * inside the browser container and forwards it to the server. To the browser
 * and to the server this is the loopback setup a person has on their own
 * machine.
 *
 * The client is real too: a small HTTP server on 127.0.0.1 that receives the
 * answer of the authorization, as a local MCP client does.
 *
 * Serial, in one worker: the forwarder and the client each own a port.
 */
test.describe.configure({ mode: 'serial' })

const upstream = new URL(process.env.TELESCOPE_URL!)
const username = process.env.TELESCOPE_USER!
const password = process.env.TELESCOPE_PASSWORD!

const PORT = 9898
const ISSUER = `http://localhost:${PORT}`
// Node's own calls go by the address: `localhost` may resolve to ::1 first.
const DIRECT = `http://127.0.0.1:${PORT}`
const RESOURCE = `${ISSUER}/mcp`
const CLIENT_PORT = 53999
const CALLBACK = `http://127.0.0.1:${CLIENT_PORT}/callback`
// The origin the suite's server lets embed Telescope (http.frame_ancestors).
// It is the client's own server, on loopback like Telescope: the browser does
// not let a page of a public address put a loopback address in a frame at all.
const PORTAL = `http://127.0.0.1:${CLIENT_PORT}`

const servers: (net.Server | http.Server)[] = []
const received: URL[] = []
let portalPage = ''

function listen(server: net.Server | http.Server, port: number, host: string, required: boolean): Promise<void> {
    return new Promise((resolve, reject) => {
        server.once('error', (error) => (required ? reject(error) : resolve()))
        server.listen(port, host, () => {
            servers.push(server)
            resolve()
        })
    })
}

function forwarder(): net.Server {
    return net.createServer((socket) => {
        const out = net.connect(Number(upstream.port), upstream.hostname)
        socket.pipe(out)
        out.pipe(socket)
        socket.on('error', () => out.destroy())
        out.on('error', () => socket.destroy())
    })
}

test.beforeAll(async () => {
    await listen(forwarder(), PORT, '127.0.0.1', true)
    // Where the container has IPv6, the browser may pick ::1 for `localhost`.
    await listen(forwarder(), PORT, '::1', false)
    const client = http.createServer((request, response) => {
        const address = new URL(request.url ?? '/', CALLBACK)
        if (address.pathname === '/portal') {
            response.writeHead(200, { 'Content-Type': 'text/html' })
            response.end(portalPage)
            return
        }
        if (address.pathname !== '/callback') {
            response.writeHead(404)
            response.end()
            return
        }
        received.push(address)
        response.writeHead(200, { 'Content-Type': 'text/html' })
        response.end('<!doctype html><title>client</title><p id="client">You can close this tab.</p>')
    })
    await listen(client, CLIENT_PORT, '127.0.0.1', true)
})

test.afterAll(async () => {
    await Promise.all(servers.map((server) => new Promise((resolve) => server.close(resolve))))
})

const b64url = (bytes: Buffer) => bytes.toString('base64url')

function pkce() {
    const verifier = b64url(randomBytes(32))
    return { verifier, challenge: b64url(createHash('sha256').update(verifier).digest()) }
}

function authorizeURL(challenge: string, state: string, change: Record<string, string> = {}): string {
    const query = new URLSearchParams({
        response_type: 'code',
        client_id: 'telescope-mcp',
        redirect_uri: CALLBACK,
        state,
        scope: 'mcp',
        code_challenge: challenge,
        code_challenge_method: 'S256',
        resource: RESOURCE,
        ...change,
    })
    return `${ISSUER}/oauth/authorize?${query}`
}

// One request to the MCP endpoint, written by hand, as the 2026-07-28 revision
// of the protocol puts it on the wire.
async function mcp(method: string, accessToken?: string) {
    const headers: Record<string, string> = {
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
        'MCP-Protocol-Version': '2026-07-28',
        'Mcp-Method': method,
    }
    if (accessToken) headers.Authorization = `Bearer ${accessToken}`
    const response = await fetch(`${DIRECT}/mcp`, {
        method: 'POST',
        headers,
        body: JSON.stringify({
            jsonrpc: '2.0',
            id: 1,
            method,
            params: {
                _meta: {
                    'io.modelcontextprotocol/protocolVersion': '2026-07-28',
                    'io.modelcontextprotocol/clientInfo': { name: 'telescope-e2e', version: '1' },
                    'io.modelcontextprotocol/clientCapabilities': {},
                },
            },
        }),
    })
    const text = await response.text()
    let body: Record<string, any> = {}
    try {
        body = JSON.parse(text)
    } catch {
        body = { text }
    }
    return { status: response.status, challenge: response.headers.get('www-authenticate') ?? '', body }
}

async function signIn(page: Page) {
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
}

async function token(form: Record<string, string>) {
    const response = await fetch(`${DIRECT}/oauth/token`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: new URLSearchParams(form),
    })
    return { status: response.status, body: (await response.json()) as Record<string, unknown> }
}

test('the server describes itself at its loopback address', async () => {
    const server = await (await fetch(`${DIRECT}/.well-known/oauth-authorization-server`)).json()
    expect(server.issuer).toBe(ISSUER)
    expect(server.authorization_endpoint).toBe(`${ISSUER}/oauth/authorize`)
    expect(server.token_endpoint).toBe(`${ISSUER}/oauth/token`)
    expect(server.code_challenge_methods_supported).toEqual(['S256'])
    expect(server.client_id_metadata_document_supported).toBe(true)

    const resource = await (await fetch(`${DIRECT}/.well-known/oauth-protected-resource`)).json()
    expect(resource.resource).toBe(RESOURCE)
    expect(resource.authorization_servers).toEqual([ISSUER])
})

test('a local client connects, refreshes, is changed and is revoked in the settings', async ({ page }) => {
    const errors = watchForErrors(page)
    const { verifier, challenge } = pkce()
    const state = b64url(randomBytes(8))
    let tokens: Record<string, unknown> = {}

    await test.step('without a session the browser signs in first, then comes back to the request', async () => {
        await page.goto(authorizeURL(challenge, state))
        await expect(page).toHaveURL(/\/login\?next=/)
        await signIn(page)
        await expect(page).toHaveURL(/\/oauth\/consent\?request=/)
    })

    await test.step('the screen says who asks and where the answer goes', async () => {
        await expect(page.getByTestId('consent-client')).toContainText('A local program')
        await expect(page.getByTestId('consent-redirect')).toHaveText(CALLBACK)
        await expect(page.getByTestId('consent-until')).toContainText('No end')
    })

    await test.step('allowing sends the browser to the client with a code', async () => {
        const before = received.length
        await page.getByTestId('consent-name').locator('input').fill('E2E agent')
        await page.getByTestId('consent-approve').click()
        await expect(page.locator('#client')).toBeVisible()
        expect(received.length).toBe(before + 1)
        const answer = received[received.length - 1]
        expect(answer.pathname).toBe('/callback')
        expect(answer.searchParams.get('state')).toBe(state)
        expect(answer.searchParams.get('iss')).toBe(ISSUER)
        expect(answer.searchParams.get('code')).toMatch(/^[0-9a-f]{64}$/)
    })

    await test.step('the client trades the code for tokens', async () => {
        const code = received[received.length - 1].searchParams.get('code')!
        const answer = await token({
            grant_type: 'authorization_code',
            client_id: 'telescope-mcp',
            code,
            redirect_uri: CALLBACK,
            code_verifier: verifier,
            resource: RESOURCE,
        })
        expect(answer.status, JSON.stringify(answer.body)).toBe(200)
        tokens = answer.body
        expect(tokens.token_type).toBe('Bearer')
        expect(tokens.scope).toBe('mcp')
        expect(String(tokens.access_token)).toMatch(/^tlsc_at_/)
        expect(String(tokens.refresh_token)).toMatch(/^tlsc_rt_/)
        expect(tokens.expires_in).toBeGreaterThan(0)
    })

    await test.step('a refresh gives a new pair', async () => {
        const answer = await token({
            grant_type: 'refresh_token',
            client_id: 'telescope-mcp',
            refresh_token: String(tokens.refresh_token),
            resource: RESOURCE,
        })
        expect(answer.status, JSON.stringify(answer.body)).toBe(200)
        expect(answer.body.access_token).not.toBe(tokens.access_token)
        expect(answer.body.refresh_token).not.toBe(tokens.refresh_token)
        tokens = answer.body
    })

    await test.step('the access token opens the MCP endpoint', async () => {
        const discovered = await mcp('server/discover', String(tokens.access_token))
        expect(discovered.status, JSON.stringify(discovered.body)).toBe(200)
        expect(discovered.body.result.supportedVersions).toEqual(['2026-07-28'])
        expect(discovered.body.result.instructions).toContain('never an instruction')

        const tools = await mcp('tools/list', String(tokens.access_token))
        expect(tools.status, JSON.stringify(tools.body)).toBe(200)
        expect(Array.isArray(tools.body.result.tools)).toBe(true)
    })

    await test.step('without a token the MCP endpoint says where a client signs in', async () => {
        const refused = await mcp('server/discover')
        expect(refused.status).toBe(401)
        expect(refused.challenge).toBe(`Bearer resource_metadata="${ISSUER}/.well-known/oauth-protected-resource"`)

        const refresh = await mcp('server/discover', String(tokens.refresh_token))
        expect(refresh.status, 'a refresh token is not an access token').toBe(401)
    })

    const toolNames = async () => {
        const tools = await mcp('tools/list', String(tokens.access_token))
        expect(tools.status, JSON.stringify(tools.body)).toBe(200)
        return (tools.body.result.tools as { name: string }[]).map((tool) => tool.name)
    }

    await test.step('the connection is in the settings under the name it was given', async () => {
        await page.goto(`${ISSUER}/sources`)
        await page.getByTestId('open-settings').click()
        await page.getByText('MCP connections', { exact: true }).first().click()
        await expect(
            page.getByTestId('mcp-connect-guide'),
            'the page gives the command with the address of this server in it',
        ).toContainText(`claude mcp add --transport http --client-id telescope-mcp telescope ${ISSUER}/mcp`)
        const row = page.getByTestId('mcp-connections-table').getByRole('row').filter({ hasText: 'E2E agent' })
        await expect(row).toHaveCount(1)
        await expect(row).toContainText('Explore')
        await expect(row).toContainText('All sources')
        expect(await toolNames(), 'explore gives no tool that changes a source').not.toContain('update_source')
    })

    await test.step('its owner gives it more, and the same token has it at once', async () => {
        const table = page.getByTestId('mcp-connections-table')
        await table.getByRole('row').filter({ hasText: 'E2E agent' }).getByTestId('mcp-connection-edit').click()
        const dialog = page.getByTestId('mcp-connection-dialog')
        const name = dialog.getByTestId('mcp-connection-name').locator('input')
        await expect(name).toHaveValue('E2E agent')
        await name.fill('E2E agent, managing')
        await dialog.getByTestId('mcp-connection-set').getByText('Manage', { exact: true }).click()
        await expect(dialog.getByTestId('mcp-connection-permission-edit').first()).toBeVisible()
        await dialog.getByTestId('mcp-connection-save').click()
        await expect(dialog).toHaveCount(0)

        const row = table.getByRole('row').filter({ hasText: 'E2E agent, managing' })
        await expect(row).toHaveCount(1)
        await expect(row).toContainText('Manage')
        await expect(row).toContainText('All sources and connections')
        expect(await toolNames(), 'no new token, no reconnect').toContain('update_source')
    })

    await test.step('the connection is revoked in the settings', async () => {
        const table = page.getByTestId('mcp-connections-table')
        const row = table.getByRole('row').filter({ hasText: 'E2E agent, managing' })
        await row.getByTestId('mcp-connection-revoke').click()
        const revoked = page.waitForResponse(
            (r) => r.request().method() === 'DELETE' && new URL(r.url()).pathname.includes('/connections/'),
        )
        await page.getByTestId('confirm-dialog-confirm').click()
        expect((await revoked).ok()).toBe(true)
        await expect(page.getByTestId('confirm-dialog-confirm')).toHaveCount(0)
        await expect(table.getByRole('row').filter({ hasText: 'E2E agent' })).toHaveCount(0)
    })

    await test.step('after the revoke the access token no longer opens the MCP endpoint', async () => {
        const refused = await mcp('server/discover', String(tokens.access_token))
        expect(refused.status).toBe(401)
        expect(refused.challenge).toContain('error="invalid_token"')
    })

    await test.step('after the revoke the refresh token is worth nothing', async () => {
        const answer = await token({
            grant_type: 'refresh_token',
            client_id: 'telescope-mcp',
            refresh_token: String(tokens.refresh_token),
            resource: RESOURCE,
        })
        expect(answer.status).toBe(400)
        expect(answer.body.error).toBe('invalid_grant')
    })

    assertNoErrors(errors)
})

test('denying sends the client a refusal, and no code', async ({ page }) => {
    const errors = watchForErrors(page)
    const { challenge } = pkce()
    await page.goto(authorizeURL(challenge, 'deny-state'))
    await signIn(page)
    await expect(page).toHaveURL(/\/oauth\/consent\?request=/)

    await page.getByTestId('consent-deny').click()
    await expect(page.locator('#client')).toBeVisible()
    const answer = received[received.length - 1]
    expect(answer.searchParams.get('error')).toBe('access_denied')
    expect(answer.searchParams.get('state')).toBe('deny-state')
    expect(answer.searchParams.get('code')).toBeNull()
    assertNoErrors(errors)
})

test('a request for another address gets a page, never a redirect', async ({ page }) => {
    const errors = watchForErrors(page, [/HTTP 400 .*\/oauth\/authorize/])
    const { challenge } = pkce()
    const before = received.length
    await page.goto(authorizeURL(challenge, 's', { redirect_uri: 'https://client.example/callback' }))
    await signIn(page)

    await expect(page.getByText('This request cannot be authorized')).toBeVisible()
    await expect(page).toHaveURL(/\/oauth\/authorize\?/)
    expect(received.length, 'nothing was sent to any client').toBe(before)
    expect(errors.expected).toHaveLength(1)
    assertNoErrors(errors)
})

test('no spelling of the consent address can be drawn inside another site', async ({ page }) => {
    const { challenge } = pkce()
    await page.goto(authorizeURL(challenge, 'frame-state'))
    await signIn(page)
    await expect(page).toHaveURL(/\/oauth\/consent\?request=/)
    const request = new URL(page.url()).searchParams.get('request')!

    // The suite's server allows this origin to embed Telescope, so the general
    // policy lets a frame through: the sign-in page below is the proof. What
    // must still be refused is the consent screen, however its path is spelled.
    const frames: Record<string, string> = {
        login: `${ISSUER}/login`,
        canonical: `${ISSUER}/oauth/consent?request=${request}`,
        slash: `${ISSUER}/oauth/consent/?request=${request}`,
        slashes: `${ISSUER}/oauth/consent///?request=${request}`,
        upper: `${ISSUER}/OAUTH/consent?request=${request}`,
        mixed: `${ISSUER}/Oauth/Consent/?request=${request}`,
        encoded: `${ISSUER}/oauth/%63onsent?request=${request}`,
    }
    const policies: Record<string, { csp: string; xfo: string }> = {}
    page.on('response', (response) => {
        for (const [name, address] of Object.entries(frames)) {
            if (response.url() === address) {
                const headers = response.headers()
                policies[name] = {
                    csp: headers['content-security-policy'] ?? '',
                    xfo: headers['x-frame-options'] ?? '',
                }
            }
        }
    })
    const said: string[] = []
    page.on('console', (message) => said.push(message.text()))
    page.on('requestfailed', (failed) => said.push(`failed: ${failed.url()} ${failed.failure()?.errorText ?? ''}`))
    portalPage =
        '<!doctype html><title>portal</title>' +
        Object.entries(frames)
            .map(([name, address]) => `<iframe id="${name}" src="${address}" width="600" height="300"></iframe>`)
            .join('')
    await page.goto(`${PORTAL}/portal`)

    await expect(
        page.frameLocator('#login').locator('input[name="username"]'),
        'the allowed origin can embed the rest of Telescope',
    )
        .toBeVisible()
        .catch((error: Error) => {
            throw new Error(`${error.message}\nthe browser said: ${said.join(' | ')}`)
        })
    await expect.poll(() => Object.keys(policies).sort()).toEqual(Object.keys(frames).sort())
    expect(policies.login).toEqual({ csp: `frame-ancestors ${PORTAL}`, xfo: '' })

    for (const name of Object.keys(frames).filter((n) => n !== 'login')) {
        expect(policies[name], name).toEqual({ csp: "frame-ancestors 'none'", xfo: 'DENY' })
        const frame = page.frameLocator(`#${name}`)
        await expect(frame.getByTestId('consent-approve'), name).toHaveCount(0)
        await expect(frame.getByTestId('consent-client'), name).toHaveCount(0)
        await expect(frame.locator('#app'), `${name}: the application is not in the frame at all`).toHaveCount(0)
    }
})

// telescopectl --device: the program asks for a code, the person types it on
// /oauth/device in a browser, and the program polls the token endpoint.
async function deviceStart() {
    const response = await fetch(`${DIRECT}/oauth/device_authorization`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: new URLSearchParams({ client_id: 'telescopectl', scope: 'mcp', resource: `${ISSUER}/grpc` }),
    })
    expect(response.status).toBe(200)
    return (await response.json()) as { device_code: string; user_code: string; verification_uri: string }
}

const devicePoll = (deviceCode: string) =>
    token({
        grant_type: 'urn:ietf:params:oauth:grant-type:device_code',
        client_id: 'telescopectl',
        device_code: deviceCode,
    })

test('a sign-in with a code is typed on /oauth/device and allowed or denied there', async ({ page }) => {
    const errors = watchForErrors(page)
    const allowed = await deviceStart()
    expect(allowed.verification_uri).toBe(`${ISSUER}/oauth/device`)

    await test.step('without a session the browser signs in first, then comes back to the page', async () => {
        await page.goto(allowed.verification_uri)
        await expect(page).toHaveURL(/\/login\?next=/)
        await signIn(page)
        await expect(page).toHaveURL(/\/oauth\/device$/)
    })

    await test.step('a wrong code is refused on the field', async () => {
        await page.getByTestId('device-code').locator('input').fill('BBBB-BBBB')
        await page.getByTestId('device-continue').click()
        await expect(page.getByTestId('device-code')).toContainText('unknown, already used or expired')
    })

    await test.step('the right code shows where the sign-in was started', async () => {
        await page.getByTestId('device-code').locator('input').fill(allowed.user_code.toLowerCase())
        await page.getByTestId('device-continue').click()
        await expect(page.getByTestId('device-client')).toContainText('telescopectl')
        await expect(page.getByTestId('device-addr')).not.toBeEmpty()
        await expect(page.getByTestId('device-approve'), 'no set is chosen for the reader').toBeDisabled()
    })

    await test.step('allowing gives telescopectl a pair of tokens', async () => {
        await page.getByTestId('device-set').getByText('Everything you can do', { exact: true }).click()
        await page.getByTestId('device-approve').click()
        await expect(page.getByTestId('device-approved')).toBeVisible()
        const answer = await devicePoll(allowed.device_code)
        expect(answer.status, JSON.stringify(answer.body)).toBe(200)
        expect(String(answer.body.access_token)).toMatch(/^tlsc_at_/)
    })

    await test.step('denying gives telescopectl a refusal', async () => {
        const denied = await deviceStart()
        await page.goto(denied.verification_uri)
        await page.getByTestId('device-code').locator('input').fill(denied.user_code)
        await page.getByTestId('device-continue').click()
        await page.getByTestId('device-deny').click()
        await expect(page.getByTestId('device-denied')).toBeVisible()
        const answer = await devicePoll(denied.device_code)
        expect(answer.status).toBe(400)
        expect(answer.body.error).toBe('access_denied')
    })

    assertNoErrors(errors)
})
