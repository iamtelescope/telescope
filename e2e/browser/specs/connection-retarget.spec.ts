import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * A new destination needs the secrets again: the connection form says so
 * before the request, and the server refuses when the form is ignored.
 *
 * An editor (edit, no retarget) moves the connection and is stopped: a red
 * alert above the fields, "Enter again" on the password, a refused save and a
 * refused test. An admin (retarget through the global admin role) gets a yellow
 * alert instead, saves without the password, and both the test and the save
 * land in the connection's history as connection.retarget.
 *
 * The connection is made here, on hosts under .invalid: nothing needs to
 * answer, because the refusals come before any dial and the admin's test is
 * only looked at in the audit log. Serial, because the admin's tests build on
 * the address the editor saved last.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const run = Date.now().toString(36)
const connection = `rtg${run}`
const editor = `retarget-editor-${run}`
const editorPassword = 'p@ssword-retarget-1'
const docsAnchor = '/concepts/connection/#a-new-destination-needs-the-secrets-again'

type Api = (method: string, path: string, data?: unknown) => Promise<any>

async function apiFor(context: BrowserContext): Promise<Api> {
    const page = await context.newPage()
    await login(page)
    await page.close()
    const request: APIRequestContext = context.request
    const csrf = (await context.cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    return async (method, path, data) => {
        const response = await request.fetch(`${url}${path}`, {
            method,
            data,
            headers: { 'X-CSRFToken': csrf, 'Content-Type': 'application/json' },
        })
        expect(response.ok(), `${method} ${path}: HTTP ${response.status()}`).toBe(true)
        const body = await response.json()
        expect(body.result, `${method} ${path}: ${JSON.stringify(body.errors)}`).toBe(true)
        expect(body.validation?.result ?? true, `${method} ${path}: ${JSON.stringify(body.validation)}`).toBe(true)
        return body.data
    }
}

async function withApi<T>(browser: Browser, run: (api: Api) => Promise<T>): Promise<T> {
    const context = await browser.newContext()
    try {
        return await run(await apiFor(context))
    } finally {
        await context.close()
    }
}

async function signIn(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
}

async function storedHost(browser: Browser): Promise<string> {
    return withApi(browser, async (api) => (await api('GET', `/ui/v1/connections/${connection}`)).data.host)
}

const host = (page: Page) => page.getByLabel(/^Host\s*\*?$/)
const password = (page: Page) => page.getByLabel(/^Password\s*\*?$/)
const alert = (page: Page) => page.getByTestId('connection-retarget-alert')

async function save(page: Page) {
    await page.getByTestId('connection-wizard-next').click()
    await page.getByTestId('connection-wizard-next').click()
    await page.getByTestId('connection-wizard-submit').click()
}

test.beforeAll(async ({ browser }) => {
    const code = await withApi(browser, async (api) => {
        await api('POST', '/ui/v1/connections', {
            kind: 'clickhouse',
            slug: connection,
            name: `Retarget spec ${run}`,
            description: 'connection-retarget spec',
            data: {
                host: 'retarget-a.invalid',
                port: 8123,
                user: 'default',
                ssl: false,
                verify: true,
                ca_cert: '',
                client_cert: '',
                server_host_name: '',
            },
            secrets: { password: 'stored-secret' },
        })
        const created = await api('POST', '/ui/v1/rbac/users', { username: editor, first_name: '', last_name: '' })
        await api('POST', `/ui/v1/connections/${connection}/grant-role`, {
            subject: { kind: 'user', name: editor },
            role: 'tlsc-editor',
        })
        return created.invite_code as string
    })

    const context = await browser.newContext()
    try {
        const page = await context.newPage()
        await signIn(page, editor, code)
        await expect(page.getByTestId('set-password-form')).toBeVisible()
        await page.fill('input[name="new_password"]', editorPassword)
        await page.fill('input[name="confirm_password"]', editorPassword)
        await page.getByTestId('set-password-submit').click()
        await expect(page).not.toHaveURL(/\/(login|set-password)/)
    } finally {
        await context.close()
    }
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        await api('DELETE', `/ui/v1/connections/${connection}`)
        await api('POST', `/ui/v1/rbac/users/${editor}/set-active`, { is_active: false })
    })
})

// The text as a regular expression that matches it and nothing else.
const literal = (text: string) => text.replace(/[.*+?^${}()|[\]\\/#-]/g, '\\$&')

test('typing into a secret and erasing it keeps the stored value', async ({ page }) => {
    const errors = watchForErrors(page)
    await signIn(page, editor, editorPassword)
    await page.goto(`${url}/connections/${connection}/edit`)

    await expect(page.getByText('Configured', { exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Clear', exact: true })).toBeVisible()
    await expect(alert(page), 'no alert while the address is the same').toHaveCount(0)

    await password(page).fill('typo')
    await expect(page.getByText('Will be replaced', { exact: true })).toBeVisible()
    await password(page).fill('')
    await expect(
        page.getByText('Configured', { exact: true }),
        'an emptied input means keep, never clear',
    ).toBeVisible()

    await page.getByRole('button', { name: 'Clear', exact: true }).click()
    await expect(page.getByText('Will be cleared', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Keep stored value', exact: true }).click()
    await expect(page.getByText('Configured', { exact: true })).toBeVisible()

    assertNoErrors(errors)
})

test('an editor who moves the connection is told to enter the password again', async ({ page }) => {
    const errors = watchForErrors(page)
    await signIn(page, editor, editorPassword)
    await page.goto(`${url}/connections/${connection}/edit`)

    await host(page).fill('retarget-b.invalid')
    await expect(alert(page)).toBeVisible()
    await expect(alert(page)).toHaveClass(/g-card_theme_danger/)
    await expect(alert(page)).toContainText('The address changed: host')
    await expect(alert(page)).toContainText('will not be sent to the new address')
    await expect(alert(page)).toContainText('retarget permission')
    await expect(alert(page).getByRole('link', { name: 'How this works' })).toHaveAttribute(
        'href',
        new RegExp(`${literal(docsAnchor)}$`),
    )
    await expect(page.getByText('Enter again', { exact: true })).toBeVisible()

    await alert(page).getByRole('button', { name: 'Restore the address' }).click()
    await expect(host(page)).toHaveValue('retarget-a.invalid')
    await expect(alert(page)).toHaveCount(0)

    await host(page).fill('retarget-b.invalid')
    await alert(page).getByRole('button', { name: 'Clear the password' }).click()
    await expect(alert(page), 'a cleared secret is not carried anywhere').toHaveCount(0)
    await expect(page.getByText('Will be cleared', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Keep stored value', exact: true }).click()
    await expect(alert(page)).toBeVisible()

    assertNoErrors(errors)
})

test("the server refuses the editor's save and test without the password", async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await signIn(page, editor, editorPassword)
    await page.goto(`${url}/connections/${connection}/edit`)
    await host(page).fill('retarget-b.invalid')

    await page.getByTestId('connection-test').click()
    const verdict = page.getByTestId('connection-test-verdict')
    await expect(verdict).toBeVisible({ timeout: 30_000 })
    await expect(verdict).toContainText('password must be supplied again')

    await page.getByTestId('connection-wizard-next').click()
    await expect(page.getByText('The address changed: enter it again or clear it')).toBeVisible()
    await expect(host(page), 'the form does not leave the step').toBeVisible()

    const csrf = (await page.context().cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    const response = await page.request.patch(`${url}/ui/v1/connections/${connection}`, {
        headers: { 'X-CSRFToken': csrf },
        data: {
            kind: 'clickhouse',
            slug: connection,
            name: `Retarget spec ${run}`,
            description: '',
            data: { host: 'retarget-b.invalid', port: 8123, user: 'default', ssl: false, verify: true },
        },
    })
    const body = await response.json()
    expect(body.validation.result, 'the server refuses without the form').toBe(false)
    expect(body.validation.fields.password).toContain('password must be supplied again')
    expect(await storedHost(browser), 'nothing was saved').toBe('retarget-a.invalid')

    assertNoErrors(errors)
})

test('with the password typed again the editor saves the new address', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await signIn(page, editor, editorPassword)
    await page.goto(`${url}/connections/${connection}/edit`)
    await host(page).fill('retarget-b.invalid')
    await password(page).fill('typed-again')
    await expect(alert(page)).toHaveCount(0)

    await save(page)
    await expect(page).toHaveURL(new RegExp(`/connections/${connection}$`))
    expect(await storedHost(browser)).toBe('retarget-b.invalid')

    assertNoErrors(errors)
})

test('an admin moves it with the stored password, and history records it', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/connections/${connection}/edit`)

    await host(page).fill('retarget-c.invalid')
    await expect(alert(page)).toBeVisible()
    await expect(alert(page)).toHaveClass(/g-card_theme_warning/)
    await expect(alert(page)).toContainText('will be sent to the new address')
    await expect(alert(page)).toContainText('recorded in the audit log')
    await expect(alert(page).getByRole('button', { name: 'Clear the password' })).toHaveCount(0)
    await expect(page.getByText('Enter again', { exact: true })).toHaveCount(0)

    await page.getByTestId('connection-test').click()
    const verdict = page.getByTestId('connection-test-verdict')
    await expect(verdict).toBeVisible({ timeout: 30_000 })
    await expect(verdict, 'the rule let the test through to the dial').not.toContainText('must be supplied again')

    await save(page)
    await expect(page).toHaveURL(new RegExp(`/connections/${connection}$`))
    expect(await storedHost(browser)).toBe('retarget-c.invalid')

    await page.goto(`${url}/connections/${connection}?tab=history`)
    const table = page.getByTestId('history-table')
    await expect(table.getByText('connection.retarget', { exact: true })).toHaveCount(2, { timeout: 30_000 })

    assertNoErrors(errors)
})
