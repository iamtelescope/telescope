import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * A link that carries raw SQL - in the URL, or in the shared view it opens -
 * does not run it on open.
 *
 * The link may come from someone else, and the explorer would otherwise execute
 * their SQL with the reader's grants the moment the page loaded. On a copy of
 * the seeded source with execute_query_on_open switched on, so the hold is the
 * only thing standing between the link and a query: without raw SQL in the URL
 * the same page runs by itself.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!
const source = `raw${Date.now().toString(36)}`

const READS = /\/ui\/v1\/sources\/[^/]+\/(data|graph-data|data-and-graph)$/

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

async function withApi<T>(browser: Browser, run: (api: Api) => Promise<T>): Promise<T> {
    const context = await browser.newContext()
    try {
        return await run(await apiFor(context))
    } finally {
        await context.close()
    }
}

function recordReads(page: Page): { url: string; body: string }[] {
    const reads: { url: string; body: string }[] = []
    page.on('request', (request) => {
        if (request.method() === 'POST' && READS.test(new URL(request.url()).pathname)) {
            reads.push({ url: request.url(), body: request.postData() ?? '' })
        }
    })
    return reads
}

test.beforeAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        const s = await api('GET', `/ui/v1/sources/${seededSource}`)
        await api('POST', '/ui/v1/sources', {
            kind: s.kind,
            slug: source,
            name: `${s.name} (raw query link spec)`,
            description: 'raw query link spec',
            time_column: s.time_column,
            date_column: s.date_column,
            severity_column: s.severity_column,
            severity_rules: s.severity_rules,
            default_chosen_columns: s.default_chosen_columns,
            execute_query_on_open: true,
            columns: s.columns,
            connection: s.connection.slug,
            data: s.data,
        })
    })
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, (api) => api('DELETE', `/ui/v1/sources/${source}`))
})

test('a link with raw SQL waits for Execute', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const reads = recordReads(page)

    const rawQuery = '1=1'
    await page.goto(`${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}&raw_query=${encodeURIComponent(rawQuery)}`)
    await expect(page.getByTestId('raw-query-editor')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('raw-query-editor')).toContainText(rawQuery)
    await page.waitForLoadState('networkidle')
    expect(reads, 'no read may leave before Execute').toEqual([])
    await expect(page.getByTestId('explorer-table')).toHaveCount(0)

    await page.getByTestId('explorer-ready').getByRole('button', { name: 'Execute' }).click()
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    expect(reads.length).toBeGreaterThan(0)
    expect(reads.every((read) => JSON.parse(read.body).raw_query === rawQuery)).toBe(true)

    assertNoErrors(errors)
})

test('a link to a shared view with raw SQL waits for Execute', async ({ page, browser }) => {
    const rawQuery = '2=2'
    const view = await withApi(browser, (api) =>
        api('POST', `/ui/v1/sources/${source}/saved-views`, {
            scope: 'personal',
            name: 'raw query link spec',
            description: '',
            shared: true,
            data: { from: Number(fromMs), to: Number(toMs), raw_query: rawQuery },
        }),
    )

    const errors = watchForErrors(page)
    await login(page)
    const reads = recordReads(page)

    await page.goto(`${url}/explore/logs/${source}?view=${encodeURIComponent(view.slug)}`)
    await expect(page.getByTestId('raw-query-editor')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('raw-query-editor')).toContainText(rawQuery)
    await page.waitForLoadState('networkidle')
    expect(reads, 'no read may leave before Execute').toEqual([])
    await expect(page.getByTestId('explorer-table')).toHaveCount(0)

    await page.getByTestId('explorer-execute').click()
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    expect(reads.every((read) => JSON.parse(read.body).raw_query === rawQuery)).toBe(true)

    assertNoErrors(errors)
})

test('a link without raw SQL still runs on open', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const reads = recordReads(page)

    await page.goto(`${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}`)
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    expect(reads.length).toBeGreaterThan(0)

    assertNoErrors(errors)
})

for (const theme of ['light', 'dark'] as const) {
    test.describe(`${theme} theme`, () => {
        test.use({ colorScheme: theme })

        test('Execute is orange while the query waits', async ({ page }) => {
            const orange = 'rgb(234, 88, 12)'
            // The library paints the button on ::before.
            const fill = () =>
                page
                    .getByTestId('explorer-execute')
                    .evaluate((button) => window.getComputedStyle(button, '::before').backgroundColor)
            await login(page)

            await page.goto(`${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}&raw_query=1%3D1`)
            await expect(page.locator(`.g-root_theme_${theme}`).first()).toBeVisible()
            await expect(page.getByTestId('explorer-ready')).toBeVisible({ timeout: 30_000 })
            await expect.poll(fill).toBe(orange)

            await page.getByTestId('explorer-ready').getByRole('button', { name: 'Execute' }).click()
            await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
            await page.mouse.move(0, 0)
            await expect.poll(fill).not.toBe(orange)
        })
    })
}
