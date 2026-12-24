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

test('the open record stays marked in the table, and the mark goes with Execute', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}"`)}`)
    const table = page.getByTestId('audit-log-table')
    const row = (action: string) => table.locator('tr', { hasText: action })
    // Without the cursor: a row under it has the colour of the hover.
    const colour = async (action: string) => {
        await page.mouse.move(0, 0)
        return row(action).evaluate((tr) => getComputedStyle(tr).backgroundColor)
    }
    await expect(row('source.update')).toBeVisible({ timeout: 30_000 })
    const plain = await colour('source.create')

    await row('source.update').getByText('source.update').click()
    const details = page.getByTestId('audit-event-details')
    await expect(details).toContainText('source.update')
    const marked = await colour('source.update')
    expect(marked).not.toBe(plain)
    expect(await colour('source.create')).toBe(plain)
    const edge = await page
        .locator('.g-drawer__item', { has: details })
        .evaluate((item) => getComputedStyle(item).borderInlineStartWidth)
    expect(edge, 'the panel has an edge of its own').toBe('1px')

    await row('source.create').getByText('source.create').click()
    await expect(details, 'the panel follows the click').toContainText('source.create')
    await expect.poll(() => colour('source.create')).toBe(marked)
    expect(await colour('source.update')).toBe(plain)

    await page.getByTestId('audit-log-execute').click()
    await expect(details).toHaveCount(0)
    await expect.poll(() => colour('source.create')).toBe(plain)

    assertNoErrors(errors)
})

/*
 * This spec writes only through the UI, so the records of the other clients are
 * the same ones with the way in changed in the answer.
 */
test('Via names the client of an API call by its User-Agent', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}"`)}`)
    const table = page.getByTestId('audit-log-table')
    const via = (action: string) => table.locator('tr', { hasText: action }).getByTestId('audit-via')
    await expect(via('source.update')).toHaveText('UI', { timeout: 30_000 })

    const clients: Record<string, { via: string; user_agent: string }> = {
        'source.create': { via: 'api', user_agent: 'terraform-provider-telescope/1.0.0 grpc-go/1.76.0' },
        'source.update': { via: 'api', user_agent: 'telescopectl/1.2.0 grpc-go/1.76.0' },
        'source.role.grant': { via: 'api', user_agent: 'grpcurl/1.9.3' },
    }
    await page.route(/\/ui\/v1\/audit(\?|$)/, async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        for (const item of body.data.items) {
            Object.assign(item, clients[item.action])
        }
        await route.fulfill({ response, json: body })
    })
    await page.getByTestId('audit-log-execute').click()
    await expect(via('source.update')).toHaveText('CLI')
    await expect(via('source.create')).toHaveText('Terraform')
    await expect(via('source.role.grant')).toHaveText('API')
    await via('source.update').hover()
    await expect(page.getByText('based on User-Agent')).toBeVisible()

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

test('a table wider than the window scrolls inside itself, and the columns go back to the default set', async ({
    page,
}) => {
    const errors = watchForErrors(page)
    await login(page)
    const key = 'telescope-audit-columns'
    const saved = () => page.evaluate((k) => localStorage.getItem(k), key)
    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}"`)}`)
    const table = page.getByTestId('audit-log-table')
    await expect(table.getByText('source.update')).toBeVisible({ timeout: 30_000 })
    const headers = await table.locator('th').allInnerTexts()

    const button = page.getByTestId('audit-log-columns')
    const reset = page.getByTestId('audit-log-columns-reset')
    await button.click()
    await expect(reset, 'nothing to go back from').toBeDisabled()
    const options = page.getByRole('option')
    for (let i = 0; i < (await options.count()); i++) {
        if ((await options.nth(i).getAttribute('aria-selected')) !== 'true') {
            await options.nth(i).click()
        }
    }
    await page.keyboard.press('Escape')
    expect((await table.locator('th').count()) > headers.length).toBe(true)
    expect(await saved()).not.toBeNull()

    const width = await page.evaluate(() => [document.documentElement.scrollWidth, window.innerWidth])
    expect(width[0], 'the page itself does not scroll sideways').toBeLessThanOrEqual(width[1])
    await expect(button).toBeInViewport({ ratio: 1 })
    const frame = await table
        .locator('table')
        .evaluate((t) => [t.parentElement!.scrollWidth, t.parentElement!.clientWidth])
    expect(frame[0], 'the table has a scroll of its own').toBeGreaterThan(frame[1])

    await button.click()
    await reset.click()
    await expect(reset).toBeDisabled()
    await page.keyboard.press('Escape')
    await expect(table.locator('th')).toHaveText(headers)
    expect(await saved(), 'the choice is forgotten, not written over').toBeNull()

    assertNoErrors(errors)
})

test('a name leads to the page of its object, and the row still opens the record', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const audit = `${url}/audit?filter=${filter(`target_slug = "${source}"`)}`
    await page.goto(audit)
    const table = page.getByTestId('audit-log-table')
    const row = table.locator('tr', { hasText: 'source.update' })
    await expect(row).toBeVisible({ timeout: 30_000 })

    await row.getByTestId('audit-target-link').click()
    await expect(page).toHaveURL(new RegExp(`/sources/${source}$`))
    await expect(page.getByTestId('audit-event-details')).toHaveCount(0)

    await page.goto(audit)
    await row.getByTestId('audit-actor-link').click()
    await expect(page).toHaveURL(new RegExp(`/rbac/users/${username}$`))

    await page.goto(audit)
    await row.getByText('source.update').click()
    await expect(page.getByTestId('audit-event-details')).toBeVisible()

    assertNoErrors(errors)
})

test('a click on a header orders the records on the server, and the URL keeps the order', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}"`)}`)
    const table = page.getByTestId('audit-log-table')
    const actions = async () =>
        (await table.locator('tbody tr').allInnerTexts()).map((text) => text.match(/source\.[a-z.]+/)?.[0])
    await expect(table.getByText('source.update')).toBeVisible({ timeout: 30_000 })

    await table.getByRole('columnheader', { name: 'Action' }).getByText('Action').click()
    await expect(page).toHaveURL(/sort=action&order=asc/)
    await expect.poll(actions).toEqual(['source.create', 'source.role.grant', 'source.update'])
    await table.getByRole('columnheader', { name: 'Action' }).getByText('Action').click()
    await expect(page).toHaveURL(/sort=action&order=desc/)
    await expect.poll(actions).toEqual(['source.update', 'source.role.grant', 'source.create'])

    await page.reload()
    await expect.poll(actions).toEqual(['source.update', 'source.role.grant', 'source.create'])

    assertNoErrors(errors)
})

test('a click on Time turns the order around, and never takes it away', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/audit?filter=${filter(`target_slug = "${source}"`)}`)
    const table = page.getByTestId('audit-log-table')
    const first = table.locator('tbody tr').first()
    const time = table.getByRole('columnheader', { name: 'Time' }).getByText('Time', { exact: true })
    await expect(first).toContainText('source.update', { timeout: 30_000 })

    await time.click()
    await expect(page).toHaveURL(/sort=time&order=asc/)
    await expect(first, 'the oldest record is the first').toContainText('source.create')
    await time.click()
    await expect(page).not.toHaveURL(/sort=/)
    await expect(first).toContainText('source.update')
    await time.click()
    await expect(first).toContainText('source.create')

    assertNoErrors(errors)
})

test('a link in an open record leads away and closes the record', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    // The history of the reader's own page: the link leads to the same page.
    await page.goto(`${url}/rbac/users/${username}?tab=history`)
    const table = page.getByTestId('history-table')
    const row = table.locator('tbody tr').filter({ has: page.getByTestId('audit-actor-link') })
    await expect(row.first()).toBeVisible({ timeout: 30_000 })
    await row.first().locator('td').nth(1).click()
    const details = page.getByTestId('audit-event-details')
    await expect(details).toBeVisible()
    await details.getByTestId('audit-actor-link').click()
    await expect(details).toHaveCount(0)

    assertNoErrors(errors)
})

test('a link that orders by the address does not break the history of a reader who may not see it', async ({
    page,
}) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.route('**/ui/v1/auth/whoami', async (route) => {
        const response = await route.fetch()
        const body = await response.text()
        await route.fulfill({ response, body: body.replace('"view_audit_log"', '"not_a_permission"') })
    })
    const asked = page.waitForRequest((request) => request.url().includes('/ui/v1/audit/history/'))
    await page.goto(`${url}/sources/${source}?tab=history&hsort=ip&horder=asc`)
    expect(new URL((await asked).url()).searchParams.get('sort')).toBe('create_time')
    await expect(page.getByTestId('history-table').getByText('source.update')).toBeVisible()
    await expect(page.getByTestId('history-error')).toHaveCount(0)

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
