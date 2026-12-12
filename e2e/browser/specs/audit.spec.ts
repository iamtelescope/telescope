import { expect, test, type APIRequestContext, type Browser, type BrowserContext } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The audit log through the browser: a source is copied and renamed over
 * /ui/v1, and the Audit log page, the source's History tab and the reader's
 * own Security log show what happened - who, to what, and what changed.
 *
 * On a copy of the seeded source, deleted afterwards, so its history holds
 * only what this spec did: the create, the owner role it gave, the rename.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const username = process.env.TELESCOPE_USER!
const source = `aud${Date.now().toString(36)}`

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
        // A validation failure still answers result: true.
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

const filter = (expr: string) => encodeURIComponent(expr)

test.beforeAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        const s = await api('GET', `/ui/v1/sources/${seededSource}`)
        const body = (name: string) => ({
            kind: s.kind,
            slug: source,
            name,
            description: 'audit spec',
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
        await api('POST', '/ui/v1/sources', body('Audit spec'))
        // The UI edits a source whole, so the rename sends the whole source.
        await api('PATCH', `/ui/v1/sources/${source}`, body('Audit spec renamed'))
    })
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, (api) => api('DELETE', `/ui/v1/sources/${source}`))
})

test('the audit log finds the changes and shows what changed', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources`)
    await page.getByTestId('nav-audit').click()
    await expect(page).toHaveURL(/\/audit/)

    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}"`)}`)
    const table = page.getByTestId('audit-log-table')
    await expect(table.getByText('source.update')).toBeVisible({ timeout: 30_000 })
    await expect(table.getByText('source.create')).toBeVisible()
    await expect(table.getByTestId('audit-log-table-range')).toHaveText('1–3 of 3')

    await table.getByText('source.update').click()
    const details = page.getByTestId('audit-event-details')
    await expect(details).toBeVisible()
    await expect(details).toContainText(username)
    const changes = page.getByTestId('audit-event-changes')
    await expect(changes).toContainText('name')
    await expect(changes).toContainText('Audit spec')
    await expect(changes).toContainText('Audit spec renamed')
    await page.getByTestId('audit-event-close').click()
    await expect(details).toHaveCount(0)

    assertNoErrors(errors)
})

test('a filter runs on Execute, and the URL follows it', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}" and action = "source.create"`)}`)

    const table = page.getByTestId('audit-log-table')
    await expect(table.getByText('source.create')).toBeVisible({ timeout: 30_000 })
    await expect(table.getByText('source.update'), 'the filter is applied on the server').toHaveCount(0)

    await page.getByTestId('audit-log-execute').click()
    await expect(page).toHaveURL(/filter=/)
    await expect(table.getByText('source.create')).toBeVisible()

    assertNoErrors(errors)
})

test("the source's History tab holds its record, and columns can be shown", async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}?tab=history`)

    const table = page.getByTestId('history-table')
    await expect(table.getByText('source.update')).toBeVisible({ timeout: 30_000 })
    await expect(table.getByText('source.create')).toBeVisible()

    await expect(table.getByText('Request id'), 'hidden until asked for').toHaveCount(0)
    await page.getByTestId('history-columns').click()
    // The list is a multiple Select: a choice applies at once.
    await page.getByRole('option', { name: 'Request id' }).click()
    await page.keyboard.press('Escape')
    await expect(table.getByText('Request id')).toBeVisible()

    assertNoErrors(errors)
})

test('the Security log shows the reader signing in', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources`)
    const before = page.url()

    await page.getByTestId('open-settings').click()
    await page.getByText('Security log', { exact: true }).first().click()
    const table = page.getByTestId('security-log-table')
    await expect(table.getByText('user.login').first()).toBeVisible({ timeout: 30_000 })
    expect(page.url(), 'the panel never touches the URL of the page behind it').toBe(before)

    assertNoErrors(errors)
})
