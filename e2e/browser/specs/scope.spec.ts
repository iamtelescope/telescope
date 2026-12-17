import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, pickRemoteOption, watchForErrors } from './support'

/*
 * Scope fields, from the form of the source to the rows: an admin adds them,
 * the explorer sends nothing until the required one has a value, the values
 * come from a generic source, and the rows are only those of the choice.
 *
 * On two copies of the seeded source, made here and deleted afterwards: a
 * generic one that gives the values, and one of logs that takes them. Serial,
 * because the form of the first test makes the scope of the others.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const from = Number(process.env.TELESCOPE_FROM_MS!)
const to = Number(process.env.TELESCOPE_TO_MS!)
const run = Date.now().toString(36)
const values = `scopeval${run}`
const logs = `scopelog${run}`
const service = 'nginx'
/** The same order as the default, written the way a table with a compound sorting key needs it. */
const order = 'toStartOfHour(Timestamp) DESC, Timestamp DESC'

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

async function withApi<T>(browser: Browser, work: (api: Api) => Promise<T>): Promise<T> {
    const context = await browser.newContext()
    try {
        return await work(await apiFor(context))
    } finally {
        await context.close()
    }
}

/** Rows of the chosen service, counted on the seeded source with a query. */
let serviceRows = 0

test.beforeAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        const s = await api('GET', `/ui/v1/sources/${seededSource}`)
        const copy = {
            kind: s.kind,
            description: 'scope spec',
            default_chosen_columns: s.default_chosen_columns,
            columns: s.columns,
            connection: s.connection.slug,
            data: s.data,
        }
        // The names have no spaces: the picker of sources is searched by them.
        await api('POST', '/ui/v1/sources', { ...copy, slug: values, name: values, type: 'generic' })
        await api('POST', '/ui/v1/sources', {
            ...copy,
            slug: logs,
            name: logs,
            time_column: s.time_column,
            date_column: s.date_column,
            severity_column: s.severity_column,
            severity_rules: s.severity_rules,
            execute_query_on_open: true,
        })
        await api('POST', `/ui/v1/sources/${logs}/saved-views`, {
            scope: 'personal',
            name: 'scope spec',
            description: '',
            shared: false,
            data: { from, to, query: `ServiceName = '${service}'` },
        })
        const graph = await api('POST', `/ui/v1/sources/${seededSource}/graph-data`, {
            from,
            to,
            group_by: '',
            context_columns: {},
            query: `ServiceName = '${service}'`,
        })
        serviceRows = graph.total
    })
    expect(serviceRows).toBeGreaterThan(0)
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        await api('DELETE', `/ui/v1/sources/${logs}`)
        await api('DELETE', `/ui/v1/sources/${values}`)
    })
})

const explorer = (params = '') => `${url}/explore/logs/${logs}?from=${from}&to=${to}${params}`
const field = (page: Page, column: string) => page.getByTestId(`scope-field-${column}`)
const choice = (page: Page, column: string, value: string) =>
    field(page, column).getByRole('checkbox', { name: value, exact: true })
const rows = (page: Page) => page.locator('[data-qa^="table-row-"]')

test('an admin adds scope fields in the form of the source', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${logs}/edit`)
    await page.getByTestId('source-wizard-next').click()
    await page.getByTestId('source-wizard-next').click()

    const card = (index: number) => page.getByTestId(`source-scope-field-${index}`)
    const pick = async (index: number, select: string, option: string, filterable = true) => {
        await card(index).getByTestId(select).click()
        if (filterable) {
            await page.locator('.g-select-filter input[aria-expanded="true"]').fill(option)
        }
        await page.getByRole('option', { name: option, exact: true }).click()
    }
    const add = async (index: number, column: string) => {
        await page.getByTestId('source-scope-add').click()
        await pick(index, 'scope-column', column)
    }
    const fromValues = async (index: number, column: string) => {
        await card(index).getByTestId('scope-source').click()
        await pickRemoteOption(page, values)
        await pick(index, 'scope-source-column', column)
    }

    await add(0, 'ServiceName')
    await page.getByTestId('source-wizard-next').click()
    await expect(page.getByText('ServiceName: fill in the required settings')).toBeVisible()
    await fromValues(0, 'ServiceName')

    await add(1, 'SeverityText')
    await fromValues(1, 'SeverityText')
    await pick(1, 'scope-source-case', 'Upper case', false)
    await pick(1, 'scope-depends-on', 'ServiceName', false)
    await card(1).getByTestId('scope-required').click()
    await card(1).getByTestId('scope-allow-other').click()

    await add(2, 'Body')
    await pick(2, 'scope-values', 'Typed by hand', false)
    await card(2).getByTestId('scope-required').click()

    const orderBy = page.getByTestId('source-order-by').locator('input')
    await orderBy.fill(order)

    await page.getByTestId('source-wizard-next').click()
    await page.getByTestId('source-wizard-next').click()
    await page.getByTestId('source-wizard-submit').click()
    await expect(page).toHaveURL(new RegExp(`/sources/${logs}$`))
    await expect(page.getByText('1 saved view of this source uses ServiceName')).toBeVisible()

    const saved = await withApi(browser, (api) => api('GET', `/ui/v1/sources/${logs}`))
    expect(saved.scope).toEqual([
        { column: 'ServiceName', required: true, values: 'source', source: values, source_column: 'ServiceName' },
        {
            column: 'SeverityText',
            required: false,
            values: 'source',
            source: values,
            source_column: 'SeverityText',
            source_case: 'upper',
            depends_on: 'ServiceName',
            allow_other: true,
        },
        { column: 'Body', required: false, values: 'any' },
    ])
    expect(saved.data.order_by).toBe(order)

    assertNoErrors(errors)
})

test('the explorer waits for the required field, then reads only the choice', async ({ page }) => {
    const errors = watchForErrors(page)
    const reads: string[] = []
    page.on('request', (request) => {
        if (/\/(data|graph-data)$/.test(new URL(request.url()).pathname)) {
            reads.push(request.url())
        }
    })
    await login(page)
    await page.goto(explorer())

    await expect(page.getByTestId('explorer-scope-required')).toBeVisible()
    await expect(page.getByTestId('scope-missing')).toContainText('ServiceName')
    await expect(page.getByTestId('explorer-execute')).toBeDisabled()
    expect(reads, 'the source runs on open, but not without its scope').toEqual([])

    await page.getByRole('button', { name: 'Define scope' }).click()
    await expect(choice(page, 'SeverityText', 'FATAL')).toBeVisible()
    await choice(page, 'ServiceName', service).check()
    await expect(choice(page, 'SeverityText', 'ERROR')).toBeVisible()
    await expect(choice(page, 'SeverityText', 'FATAL'), 'no row of this service has it').toHaveCount(0)
    await page.getByTestId('scope-field-SeverityText-filtered').click()
    await expect(choice(page, 'SeverityText', 'FATAL'), 'all values without the dependency').toBeVisible()

    await page.keyboard.press('Escape')
    await expect(page.getByTestId('scope-popup')).toHaveCount(0)
    await expect(page.getByTestId('scope-missing')).toHaveCount(0)
    const read = page.waitForResponse((response) => new URL(response.url()).pathname === `/ui/v1/sources/${logs}/data`)
    await page.getByTestId('explorer-execute').click()
    await expect(rows(page)).toHaveCount(serviceRows)
    expect(new URL(page.url()).searchParams.get('ctx_ServiceName')).toBe(service)
    const windows: { queries?: { sql: string }[] }[] = (await (await read).json()).data.windows
    const sql = windows.flatMap((window) => window.queries ?? []).map((query) => query.sql)
    expect(sql.join('\n'), 'the rows are read in the order of the source').toMatch(
        /ORDER BY\s+toStartOfHour\(\s*Timestamp\s*\)\s+DESC,\s+Timestamp\s+DESC/i,
    )

    await page.reload()
    await expect(rows(page), 'a link with a scope runs on open').toHaveCount(serviceRows)

    assertNoErrors(errors)
})

test('a value with a comma stays one value', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer(`&ctx_ServiceName=${service}`))
    await expect(rows(page)).toHaveCount(serviceRows)

    await page.getByTestId('open-scope').click()
    const typed = field(page, 'Body').getByPlaceholder('Type a value and press Enter')
    await typed.fill('first, second')
    await typed.press('Enter')
    await expect(choice(page, 'Body', 'first, second')).toBeChecked()
    await page.keyboard.press('Escape')

    const read = page.waitForRequest((request) => new URL(request.url()).pathname === `/ui/v1/sources/${logs}/data`)
    await page.getByTestId('explorer-execute').click()
    expect((await read).postDataJSON().context_columns).toEqual({ ServiceName: [service], Body: ['first, second'] })
    await expect(page.getByTestId('explorer-no-rows')).toBeVisible()

    await page.reload()
    await page.getByTestId('open-scope').click()
    await expect(choice(page, 'Body', 'first, second')).toBeChecked()

    assertNoErrors(errors)
})

test('a value that is not in the list is added where the field allows it', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer(`&ctx_ServiceName=${service}`))
    await expect(rows(page)).toHaveCount(serviceRows)
    await page.getByTestId('open-scope').click()

    const services = field(page, 'ServiceName').getByPlaceholder('Search')
    await services.fill('no-such-service')
    await expect(field(page, 'ServiceName').getByText('No value matches the search.')).toBeVisible()
    await expect(page.getByTestId('scope-field-ServiceName-add'), 'this field takes only its values').toHaveCount(0)
    await services.press('Enter')
    await expect(choice(page, 'ServiceName', 'no-such-service')).toHaveCount(0)
    await services.fill('')

    const severities = field(page, 'SeverityText').getByPlaceholder('Search')
    await severities.fill('ERR')
    await expect(choice(page, 'SeverityText', 'ERROR')).toBeVisible()
    await expect(page.getByTestId('scope-field-SeverityText-add'), 'not a value yet, so it can be added').toBeVisible()
    await severities.fill('CUSTOM')
    await expect(field(page, 'SeverityText').getByText('Press Enter to add it.')).toBeVisible()
    await severities.press('Enter')
    await expect(choice(page, 'SeverityText', 'CUSTOM'), 'in the list, and chosen').toBeChecked()
    await expect(severities).toHaveValue('')

    await severities.fill('OTHER')
    await page.getByTestId('scope-field-SeverityText-add').click()
    await expect(choice(page, 'SeverityText', 'OTHER')).toBeChecked()
    await page.keyboard.press('Escape')

    const read = page.waitForRequest((request) => new URL(request.url()).pathname === `/ui/v1/sources/${logs}/data`)
    await page.getByTestId('explorer-execute').click()
    expect((await read).postDataJSON().context_columns).toEqual({
        ServiceName: [service],
        SeverityText: ['CUSTOM', 'OTHER'],
    })
    await expect(page.getByTestId('explorer-no-rows')).toBeVisible()

    assertNoErrors(errors)
})

test('the scope is chosen and run with the keyboard alone', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer())
    await page.getByRole('button', { name: 'Define scope' }).click()

    const services = field(page, 'ServiceName').getByPlaceholder('Search')
    const severities = field(page, 'SeverityText').getByPlaceholder('Search')
    const typed = field(page, 'Body').getByPlaceholder('Type a value and press Enter')
    await expect(services, 'the required field has the focus').toBeFocused()
    await expect(severities, 'a short list has a search too').toBeVisible()

    await page.keyboard.press('Tab')
    await expect(severities).toBeFocused()
    await page.keyboard.press('Tab')
    await expect(typed).toBeFocused()
    await page.keyboard.press('Tab')
    await expect(services, 'Tab goes round').toBeFocused()
    await page.keyboard.press('Shift+Tab')
    await expect(typed).toBeFocused()

    await page.keyboard.press('Enter')
    await expect(services, 'nothing runs without the required field').toBeFocused()
    await expect(page.getByTestId('scope-popup')).toBeVisible()

    await services.fill(service)
    await expect(field(page, 'ServiceName').getByRole('checkbox')).toHaveCount(1)
    await page.keyboard.press('ArrowDown')
    await expect(choice(page, 'ServiceName', service)).toBeFocused()
    await page.keyboard.press('Space')
    await expect(choice(page, 'ServiceName', service)).toBeChecked()
    await page.keyboard.press('ArrowUp')
    await expect(services).toBeFocused()
    await page.keyboard.press('ArrowDown')

    await page.keyboard.press('Enter')
    await expect(page.getByTestId('scope-popup')).toHaveCount(0)
    await expect(rows(page)).toHaveCount(serviceRows)

    assertNoErrors(errors)
})

test('a query on a scope column is refused', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer(`&ctx_ServiceName=${service}&query=${encodeURIComponent("ServiceName = 'apache'")}`))

    await expect(page.getByText('The column ServiceName is a scope field of this source').first()).toBeVisible()
    await expect(rows(page)).toHaveCount(0)

    assertNoErrors(errors)
})

test('a generic source does not open in the explorer', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${values}`)
    await expect(page.getByTestId('source-explore')).toBeDisabled()

    await page.goto(`${url}/explore/logs/${values}`)
    await expect(page.getByTestId('explore-not-logs')).toBeVisible()
    await expect(page.getByTestId('explorer')).toHaveCount(0)

    assertNoErrors(errors)
})
