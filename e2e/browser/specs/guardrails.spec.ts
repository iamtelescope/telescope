import { expect, test, type APIRequestContext, type Browser, type BrowserContext } from '@playwright/test'

import { assertNoErrors, login, watchForErrors, pickRemoteOption } from './support'

/*
 * Query limits through the browser: the Limits tab saves what is typed, the
 * explorer refuses a query over the limit and its quota button says so, a
 * window longer than the limit is stopped at the picker, and the admin's
 * limits page lists the counter.
 *
 * On a copy of the seeded source, made here and deleted afterwards: a limit on
 * the seeded one would refuse the other specs reading it. Serial, because each
 * test builds on the counters the one before it spent.
 *
 * One Execute on a ClickHouse source is three queries - the rows, the histogram
 * and the facets - so the per-user rate below is 3, spent by one run.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!
const username = process.env.TELESCOPE_USER!
const connection = process.env.TELESCOPE_CONNECTION
const source = `lim${Date.now().toString(36)}`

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
        const s = await api('GET', `/ui/v1/sources/${seededSource}`)
        await api('POST', '/ui/v1/sources', {
            kind: s.kind,
            slug: source,
            name: `${s.name} (limits spec)`,
            description: 'limits spec',
            time_column: s.time_column,
            date_column: s.date_column,
            severity_column: s.severity_column,
            severity_rules: s.severity_rules,
            default_chosen_columns: s.default_chosen_columns,
            execute_query_on_open: false,
            columns: s.columns,
            connection: s.connection.slug,
            data: s.data,
        })
    })
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, (api) => api('DELETE', `/ui/v1/sources/${source}`))
})

test('the Limits tab saves a per-user rate', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}?tab=guardrails`)

    await expect(page.getByTestId('guardrails-value-rate_per_user')).toHaveText('No limit')
    await expect(page.getByTestId('guardrails-save'), 'read-only until Edit').toHaveCount(0)
    await page.getByTestId('guardrails-edit').click()

    const rate = page.getByTestId('guardrails-rate_per_user')
    await expect(rate).toBeVisible()
    await rate.getByText('No limit').click()

    const numbers = rate.locator('input:not([type="checkbox"])')
    await numbers.nth(0).fill('3')
    await numbers.nth(1).fill('1')
    await page.getByTestId('guardrails-rate_per_user-period-unit').click()
    await page.getByRole('option', { name: 'hours' }).click()

    await page.getByTestId('guardrails-save').click()
    await expect(page.getByText('Guardrails saved')).toBeVisible()
    await expect(page.getByTestId('guardrails-form')).toHaveCount(0)
    await expect(page.getByTestId('guardrails-value-rate_per_user')).toHaveText('3 per 1 h')

    const saved = await withApi(browser, (api) => api('GET', `/ui/v1/sources/${source}/guardrails`))
    expect(saved.guardrails.rate_per_user).toEqual({ requests: 3, period_ms: 3_600_000 })
    expect(saved.guardrails.max_concurrent_per_user, 'the default is kept').toBe(15)

    assertNoErrors(errors)
})

test('the explorer refuses a query over the limit and the quota says so', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}`)

    await expect(page.getByText('Ready to explore')).toBeVisible()
    await expect(page.getByTestId('explorer-facets'), 'no facets before the first run').toBeHidden()

    await page.getByTestId('explorer-execute').click()
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('explorer-facets')).toBeVisible()
    // All three queries of the run are over: until then the button is Cancel.
    await expect(page.getByTestId('explorer-execute')).toHaveText('Execute')
    await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0)

    await page.getByTestId('explorer-execute').click()
    await expect(page.getByText(`Limit reached on source ${source}`).first()).toBeVisible({ timeout: 30_000 })

    await page.getByTestId('explorer-quota').click()
    const popup = page.getByTestId('explorer-quota-popup')
    await expect(popup).toBeVisible()
    await expect(popup.getByText('3 / 3')).toBeVisible()

    assertNoErrors(errors)
})

test('a time range longer than the limit is stopped at the picker', async ({ page, browser }) => {
    await withApi(browser, async (api) => {
        const current = await api('GET', `/ui/v1/sources/${source}/guardrails`)
        await api('PATCH', `/ui/v1/sources/${source}/guardrails`, {
            ...current.guardrails,
            max_time_range_ms: 3_600_000,
        })
    })
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/explore/logs/${source}?from=now-2h&to=now`)

    await expect(page.getByTestId('explorer-range-error')).toContainText('longer than the 1 h allowed')
    await expect(page.getByTestId('explorer-execute')).toBeDisabled()

    assertNoErrors(errors)
})

test('the limits page lists the limits set and the counter in use', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/guardrails?kind=source&q=${source}`)

    const configured = page.getByTestId('guardrails-configured-table')
    await expect(configured.getByTestId(`guardrails-configured-${source}`)).toBeVisible({ timeout: 30_000 })
    await expect(configured.getByText('3 per 1 h')).toBeVisible()

    await page.getByRole('tab', { name: 'In use now' }).click()
    await expect(page).toHaveURL(/[?&]tab=usage/)
    const usage = page.getByTestId('guardrail-usage-table')
    await expect(usage.getByText(source).first()).toBeVisible()
    await expect(usage.getByText('3 / 3').first()).toBeVisible()
    await expect(usage.getByTestId(`guardrail-usage-subject-${username}`).first()).toHaveAttribute(
        'href',
        `/rbac/users/${username}`,
    )

    await page.getByRole('tab', { name: 'Guardrails' }).click()
    await expect(page, 'the table keeps its filter across tabs').toHaveURL(new RegExp(`[?&]q=${source}`))
    await configured.getByTestId(`guardrails-configured-${source}`).click()
    await expect(page).toHaveURL(new RegExp(`/sources/${source}\\?tab=guardrails`))
    await expect(page.getByTestId('guardrails-summary')).toBeVisible()

    assertNoErrors(errors)
})

test('an override gives the reader a fresh, larger allowance', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}?tab=guardrails`)

    await page.getByTestId('override-add').click()
    const dialog = page.getByTestId('override-dialog')
    await dialog.getByTestId('override-subject-select').click()
    await pickRemoteOption(page, username)
    await dialog.getByTestId('override-rate_per_user-mode').getByRole('radio', { name: 'Own', exact: true }).check()
    await dialog.getByTestId('override-rate_per_user-requests').locator('input').fill('6')
    // The window limit an earlier test set would otherwise stop the seeded range at the picker.
    await dialog
        .getByTestId('override-max_time_range-mode')
        .getByRole('radio', { name: 'No limit', exact: true })
        .check()
    await dialog.getByTestId('override-save').click()
    await expect(page.getByText('Override added')).toBeVisible()
    await expect(page.getByTestId(`override-row-${username}`)).toBeVisible()

    await page.goto(`${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}`)
    await page.getByTestId('explorer-execute').click()
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByText(`Limit reached on source ${source}`)).toHaveCount(0)

    await page.getByTestId('explorer-quota').click()
    await expect(page.getByTestId('explorer-quota-personal')).toBeVisible()

    assertNoErrors(errors)
})

test('the Limits tab saves the MCP log limits, the answer size in KiB', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}?tab=guardrails`)

    await expect(page.getByTestId('guardrails-value-mcp_logs_max_rows')).toContainText('Server maximum')
    await page.getByTestId('guardrails-edit').click()
    await page.getByTestId('guardrails-mcp_logs_max_rows').locator('input').fill('20')
    await page.getByTestId('guardrails-mcp_logs_max_bytes').locator('input').fill('16')
    await page.getByTestId('guardrails-save').click()
    await expect(page.getByText('Guardrails saved')).toBeVisible()
    await expect(page.getByTestId('guardrails-value-mcp_logs_max_rows')).toHaveText('20')
    await expect(page.getByTestId('guardrails-value-mcp_logs_max_bytes')).toHaveText('16 KiB')

    const saved = await withApi(browser, (api) => api('GET', `/ui/v1/sources/${source}/guardrails`))
    expect(saved.guardrails.mcp_logs_max_rows).toBe(20)
    expect(saved.guardrails.mcp_logs_max_bytes).toBe(16_384)

    // Emptied, a limit is the maximum of the server again.
    await page.getByTestId('guardrails-edit').click()
    await page.getByTestId('guardrails-mcp_logs_max_rows').locator('input').fill('')
    await page.getByTestId('guardrails-save').click()
    await expect(page.getByText('Guardrails saved').first()).toBeVisible()
    await expect(page.getByTestId('guardrails-value-mcp_logs_max_rows')).toContainText('Server maximum')

    assertNoErrors(errors)
})

test('a connection lowers the MCP log limit of its sources, and the source says so', async ({ page, browser }) => {
    const conn = connection ?? (await withApi(browser, (api) => api('GET', `/ui/v1/sources/${source}`))).connection.slug
    const errors = watchForErrors(page)
    await login(page)
    try {
        // Only MCP reads this limit: the other specs on the seeded connection do not meet it.
        await page.goto(`${url}/connections/${conn}?tab=guardrails`)
        await page.getByTestId('guardrails-edit').click()
        await page.getByTestId('guardrails-mcp_logs_max_bytes').locator('input').fill('8')
        await page.getByTestId('guardrails-save').click()
        await expect(page.getByText('Guardrails saved')).toBeVisible()
        await expect(page.getByTestId('guardrails-value-mcp_logs_max_bytes')).toHaveText('8 KiB')

        await page.goto(`${url}/sources/${source}?tab=guardrails`)
        await expect(page.getByTestId('guardrails-in-effect-mcp_logs_max_bytes')).toContainText('In effect: 8 KiB')
    } finally {
        await withApi(browser, async (api) => {
            const current = await api('GET', `/ui/v1/connections/${conn}/guardrails`)
            await api('PATCH', `/ui/v1/connections/${conn}/guardrails`, { ...current, mcp_logs_max_bytes: null })
        })
    }

    assertNoErrors(errors)
})
