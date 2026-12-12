import { expect, test, type APIRequestContext, type Browser, type BrowserContext } from '@playwright/test'

import { assertNoErrors, login, watchForErrors, pickRemoteOption } from './support'

/*
 * System guardrails through the browser: the System tab of the Guardrails
 * page saves a rate, an override and who may use MCP, and someone over their
 * API rate sees one notice that says so.
 *
 * The limit for everyone is set on MCP only. A limit on the API applies to
 * the admin every other spec signs in as, and would refuse their requests.
 * The low API limit is an override on a user this spec makes, with a
 * run-unique name; the spec turns that user off at the end and puts the
 * system guardrails and the MCP setting back.
 *
 * Serial: the override is made for the user the first test creates, and the
 * last test signs in as that user.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const limited = `limited-${Date.now().toString(36)}`
const limitedPassword = 'p@ssword-limited-1'
let inviteCode = ''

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
        return body.data
    }
}

/** In a context of its own: the test's page is already signed in, and /login would redirect it away. */
async function withApi<T>(browser: Browser, run: (api: Api) => Promise<T>): Promise<T> {
    const context = await browser.newContext()
    try {
        return await run(await apiFor(context))
    } finally {
        await context.close()
    }
}

test.beforeAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        const created = await api('POST', '/ui/v1/rbac/users', { username: limited })
        inviteCode = created.invite_code
        expect(inviteCode, 'an invite code must be issued').not.toEqual('')
    })
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        await api('PATCH', '/ui/v1/guardrails/system', { api_rate_per_user: null, mcp_rate_per_user: null })
        await api('PATCH', '/ui/v1/system-settings', { mcp_access: 'everyone' })
        const overrides = await api('GET', `/ui/v1/guardrails/system/overrides?q=${limited}`)
        if (overrides.items.some((o: any) => o.subject.name === limited)) {
            await api('DELETE', `/ui/v1/guardrails/system/overrides/user/${limited}`)
        }
        await api('POST', `/ui/v1/rbac/users/${limited}/set-active`, { is_active: false })
    })
})

test('the System tab saves an MCP rate, and warns about a limit on the API', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/guardrails`)
    await page.getByTestId('guardrails-tab-system').click()
    await expect(page).toHaveURL(/[?&]tab=system/)

    await expect(page.getByTestId('system-guardrails-value-mcp_rate_per_user')).toHaveText('No limit')
    await expect(page.getByTestId('system-guardrails-save'), 'read-only until Edit').toHaveCount(0)
    await page.getByTestId('system-guardrails-edit').click()

    const api = page.getByTestId('system-guardrails-api_rate_per_user')
    await expect(page.getByTestId('system-guardrails-api-warning')).toHaveCount(0)
    await api.getByText('No limit').click()
    await expect(page.getByTestId('system-guardrails-api-warning')).toBeVisible()
    await api.getByText('No limit').click()
    await expect(page.getByTestId('system-guardrails-api-warning')).toHaveCount(0)

    const mcp = page.getByTestId('system-guardrails-mcp_rate_per_user')
    await mcp.getByText('No limit').click()
    const numbers = mcp.locator('input:not([type="checkbox"])')
    await numbers.nth(0).fill('30')
    await numbers.nth(1).fill('1')
    await page.getByTestId('system-guardrails-mcp_rate_per_user-period-unit').click()
    await page.getByRole('option', { name: 'hours' }).click()

    await page.getByTestId('system-guardrails-save').click()
    await expect(page.getByText('System guardrails saved')).toBeVisible()
    await expect(page.getByTestId('system-guardrails-form')).toHaveCount(0)

    await page.reload()
    await expect(page.getByTestId('system-guardrails-value-mcp_rate_per_user')).toHaveText('30 per 1 h')
    await expect(page.getByTestId('system-guardrails-value-api_rate_per_user')).toHaveText('No limit')

    const saved = await withApi(browser, (call) => call('GET', '/ui/v1/guardrails/system'))
    expect(saved.mcp_rate_per_user).toEqual({ requests: 30, period_ms: 3_600_000 })
    expect(saved.api_rate_per_user).toBeNull()

    assertNoErrors(errors)
})

test('a system override gives one user a low API rate', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/guardrails?tab=system`)

    await page.getByTestId('system-override-add').click()
    const dialog = page.getByTestId('system-override-dialog')
    await dialog.getByTestId('system-override-subject-select').click()
    await pickRemoteOption(page, limited)
    await dialog
        .getByTestId('system-override-api_rate_per_user-mode')
        .getByRole('radio', { name: 'Own', exact: true })
        .check()
    await dialog.getByTestId('system-override-api_rate_per_user-requests').locator('input').fill('3')
    await dialog.getByTestId('system-override-api_rate_per_user-period').locator('input').first().fill('1')
    await dialog.getByTestId('system-override-api_rate_per_user-period-unit').click()
    await page.getByRole('option', { name: 'hours' }).click()
    await dialog.getByTestId('system-override-save').click()
    await expect(page.getByText('Override added')).toBeVisible()

    await page.reload()
    const row = page.getByTestId('system-overrides').locator('tr', { hasText: limited })
    await expect(row).toContainText('3 per 1 h')
    await expect(row).toContainText('as for everyone')

    const saved = await withApi(browser, (call) => call('GET', `/ui/v1/guardrails/system/overrides/user/${limited}`))
    expect(saved.api_rate_per_user).toEqual({ requests: 3, period_ms: 3_600_000 })
    expect(saved.mcp_rate_per_user).toBeNull()

    await page.goto(`${url}/rbac/users/${limited}?tab=guardrails`)
    await expect(page.getByTestId('subject-system-override-api_rate_per_user')).toHaveText('3 per 1 h')
    await expect(page.getByTestId('subject-system-override-mcp_rate_per_user')).toHaveText('30 per 1 h')

    assertNoErrors(errors)
})

test('the System tab saves who may use MCP', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/guardrails?tab=system`)

    const card = page.getByTestId('mcp-access')
    await expect(card.getByRole('radio', { name: /^Everyone/ })).toBeChecked()
    await expect(page.getByTestId('mcp-access-save')).toBeDisabled()
    await card.getByRole('radio', { name: /^With the permission/ }).check()
    await page.getByTestId('mcp-access-save').click()
    await expect(page.getByText('MCP access saved')).toBeVisible()

    await page.reload()
    await expect(page.getByTestId('mcp-access').getByRole('radio', { name: /^With the permission/ })).toBeChecked()

    const saved = await withApi(browser, (call) => call('GET', '/ui/v1/system-settings'))
    expect(saved.mcp_access).toBe('permission')

    assertNoErrors(errors)
})

test('a user over the API rate sees one notice that says so', async ({ browser }) => {
    const context = await browser.newContext()
    const page = await context.newPage()
    const errors = watchForErrors(page)
    try {
        await page.goto(`${url}/login`)
        await page.fill('input[name="username"]', limited)
        await page.fill('input[name="password"]', inviteCode)
        await page.getByTestId('login-submit').click()
        await expect(page.getByTestId('set-password-form')).toBeVisible()
        await page.fill('input[name="new_password"]', limitedPassword)
        await page.fill('input[name="confirm_password"]', limitedPassword)
        await page.getByTestId('set-password-submit').click()
        await expect(page).not.toHaveURL(/\/(login|set-password)/)

        // Three calls per hour: the first page spends them, the next one is refused.
        // The title is on the notice, and on the start screen when the first request was the one refused.
        const said = page.getByText('Too many requests')
        for (let attempt = 0; attempt < 4 && (await said.count()) === 0; attempt++) {
            await page.reload()
            await page.waitForLoadState('networkidle')
        }
        await expect(said.first()).toBeVisible()
        const notices = page.locator('.g-toast').filter({ hasText: 'Too many requests' })
        expect(await notices.count(), 'one notice, not one per refused request').toBeLessThanOrEqual(1)
        await expect(page.getByText(/API rate limit reached: 3 calls per 1h per user/).first()).toBeVisible()
        await expect(page, 'a refusal is not a sign-out').not.toHaveURL(/\/login/)
    } finally {
        await context.close()
    }
    assertNoErrors(errors)
})
