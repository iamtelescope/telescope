import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * A graph over a long range, counted window by window, and the diagnostics
 * that show how: the windows add up to what one query counts, the SQL is there
 * for a reader with view_request_diagnostics and for nobody else, and a window
 * that failed is counted again by Retry, with the ones it kept from starting.
 *
 * On a copy of the seeded source, made here and deleted afterwards, that sends
 * one graph query at a time: the windows then end in a known order. The
 * failure is a real one, a rate limit on that copy. Serial, because the limit
 * would stop the other tests.
 */
test.describe.configure({ mode: 'serial' })

const HOUR = 3_600_000
const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const to = Number(process.env.TELESCOPE_TO_MS!)
const from = to - 24 * HOUR
/** One hour first, then 3 h each: an eighth of the range is the longest window. */
const WINDOWS = 9
const run = Date.now().toString(36)
const source = `diag${run}`
const reader = `diagnostics-reader-${run}`
const readerPassword = 'p@ssword-diagnostics-1'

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

async function signIn(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
}

const panel = (page: Page) => page.getByTestId('query-diagnostics-panel')
const withStatus = (page: Page, status: string) => panel(page).getByTestId(`diagnosed-query-${status}`)

async function execute(page: Page) {
    await page.goto(`${url}/explore/logs/${source}?from=${from}&to=${to}`)
    await page.getByTestId('explorer-execute').click()
    await expect(page.getByTestId('explorer-table')).toBeVisible()
}

/** The answers of the explorer to one kind of request, as they came over the wire. */
function answersOf(page: Page, endpoint: string): Promise<any>[] {
    const answers: Promise<any>[] = []
    page.on('response', (response) => {
        if (new URL(response.url()).pathname === `/ui/v1/sources/${source}/${endpoint}`) {
            answers.push(response.json())
        }
    })
    return answers
}

/** What one query counts over the whole range: the windows have to add up to it. */
let total = 0

test.beforeAll(async ({ browser }) => {
    const code = await withApi(browser, async (api) => {
        const s = await api('GET', `/ui/v1/sources/${seededSource}`)
        await api('POST', '/ui/v1/sources', {
            kind: s.kind,
            slug: source,
            name: `${s.name} (diagnostics spec)`,
            description: 'diagnostics spec',
            time_column: s.time_column,
            date_column: s.date_column,
            severity_column: s.severity_column,
            severity_rules: s.severity_rules,
            default_chosen_columns: s.default_chosen_columns,
            execute_query_on_open: false,
            columns: s.columns,
            connection: s.connection.slug,
            data: { ...s.data, graph_window_seconds: 3600, graph_parallel_queries: 1 },
        })
        const graph = await api('POST', `/ui/v1/sources/${source}/graph-data`, {
            from,
            to,
            group_by: '',
            context_columns: {},
            query: '',
        })
        total = graph.total
        const created = await api('POST', '/ui/v1/rbac/users', { username: reader, first_name: '', last_name: '' })
        await api('POST', `/ui/v1/sources/${source}/grant-role`, {
            subject: { kind: 'user', name: reader },
            role: 'tlsc-user',
        })
        return created.invite_code as string
    })
    expect(total, 'the seeded rows are in the range').toBeGreaterThan(0)

    const context = await browser.newContext()
    try {
        const page = await context.newPage()
        await signIn(page, reader, code)
        await expect(page.getByTestId('set-password-form')).toBeVisible()
        await page.fill('input[name="new_password"]', readerPassword)
        await page.fill('input[name="confirm_password"]', readerPassword)
        await page.getByTestId('set-password-submit').click()
        await expect(page).not.toHaveURL(/\/(login|set-password)/)
    } finally {
        await context.close()
    }
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        await api('DELETE', `/ui/v1/sources/${source}`)
        await api('POST', `/ui/v1/rbac/users/${reader}/set-active`, { is_active: false })
    })
})

const summary = (done: number) => new RegExp(`^${done} of ${WINDOWS} queries, `)
const allRows = () => `${total.toLocaleString('en-US')} rows`

test('the windows of a long graph add up, and an owner sees their SQL', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await execute(page)

    await expect(page.getByTestId('graph-diagnostics')).toHaveText(
        new RegExp(`^${WINDOWS} queries, (\\d+ ms|\\d+\\.\\d s)$`),
    )
    await expect(page.getByTestId('logs-diagnostics')).toHaveText(/^\d+ quer(y|ies), (\d+ ms|\d+\.\d s)$/)

    await page.getByTestId('graph-diagnostics').click()
    await expect(withStatus(page, 'done')).toHaveCount(WINDOWS)
    await expect(panel(page).getByText(summary(WINDOWS))).toContainText(allRows())
    await expect(page.getByTestId('window-progress'), 'the blocks go when all is counted').toHaveCount(0)

    const first = await panel(page).getByTestId('diagnosed-query-id').first().textContent()
    expect(first).toBeTruthy()
    const sql = panel(page).getByTestId('diagnosed-query-sql').first()
    await expect(sql).toContainText(/SELECT/i)
    expect((await sql.textContent())?.trim().split('\n').length, 'the SQL is formatted').toBeGreaterThan(1)

    await withStatus(page, 'done').nth(1).click()
    await expect(panel(page).getByTestId('diagnosed-query-details')).toContainText('Query 2')
    await expect(panel(page).getByTestId('diagnosed-query-id').first()).not.toHaveText(first!)

    await panel(page).getByRole('tab', { name: 'Logs' }).click()
    await expect(panel(page).getByTestId('logs-diagnostics-details')).toBeVisible()
    // The SQL of one read of several is folded: in the page, but not visible.
    await expect(panel(page).getByTestId('diagnosed-query-sql').first()).toContainText(/SELECT/i)

    await page.keyboard.press('Escape')
    await expect(panel(page)).toHaveCount(0)

    assertNoErrors(errors)
})

test('a reader without the permission sees the numbers and no SQL', async ({ page }) => {
    const errors = watchForErrors(page)
    const graphs = answersOf(page, 'graph-data')
    const reads = answersOf(page, 'data')
    const facetAnswers = answersOf(page, 'facets')
    await signIn(page, reader, readerPassword)
    await expect(page).not.toHaveURL(/\/login/)
    await execute(page)

    await page.getByTestId('graph-diagnostics').click()
    await expect(withStatus(page, 'done')).toHaveCount(WINDOWS)
    await expect(panel(page).getByText(summary(WINDOWS))).toContainText(allRows())
    await expect(panel(page).getByTestId('diagnosed-query-details')).toHaveCount(0)

    await panel(page).getByRole('tab', { name: 'Logs' }).click()
    await expect(panel(page).getByTestId('logs-diagnostics-details')).toBeVisible()
    await expect(panel(page).getByTestId('diagnosed-query-id')).toHaveCount(0)
    await expect(panel(page).getByTestId('diagnosed-query-sql')).toHaveCount(0)

    // Not only hidden on the page: the server did not send it.
    const counted = await Promise.all(graphs)
    expect(counted).toHaveLength(WINDOWS)
    for (const { result, data } of counted) {
        expect(result).toBe(true)
        expect(data).not.toHaveProperty('queries')
    }
    const [read] = await Promise.all(reads)
    expect(read.data.windows.length).toBeGreaterThan(0)
    for (const window of read.data.windows) {
        expect(window).not.toHaveProperty('queries')
    }
    await panel(page).getByRole('tab', { name: 'Facets' }).click()
    await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
    await expect(withStatus(page, 'done').first()).toBeVisible()
    await expect(panel(page).getByTestId('diagnosed-query-sql')).toHaveCount(0)
    const facetCounts = await Promise.all(facetAnswers)
    expect(facetCounts.length).toBeGreaterThan(0)
    for (const { result, data } of facetCounts) {
        expect(result).toBe(true)
        expect(data).not.toHaveProperty('queries')
        expect(data.windows.length).toBeGreaterThan(0)
        for (const window of data.windows) {
            expect(window).not.toHaveProperty('queries')
        }
    }

    assertNoErrors(errors)
})

test('the server counts the facets back from the rows on screen, stops at its budget and goes on when asked', async ({
    page,
}) => {
    test.setTimeout(90_000)
    const errors = watchForErrors(page)
    // The first count is slow enough that the next part would not fit the budget.
    const asked: any[] = []
    await page.route(`**/ui/v1/sources/${source}/facets`, async (route) => {
        const body = route.request().postDataJSON()
        asked.push(body)
        if (asked.length === 1) {
            await route.continue({ postData: JSON.stringify({ ...body, raw_query: 'sleep(3) = 0' }) })
        } else {
            await route.continue()
        }
    })
    const answers = answersOf(page, 'facets')
    await login(page)
    await page.goto(`${url}/explore/logs/${source}?from=${from}&to=${to}&limit=10`)
    await page.getByTestId('explorer-execute').click()
    await expect(page.getByTestId('table-row-9')).toBeVisible()

    const values = page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value')
    const sum = async () =>
        (await values.getByTestId('explorer-facet-count').allTextContents())
            .map((text) => Number(text.replace(/\D/g, '')))
            .reduce((a, b) => a + b, 0)
    const ofRows = page.getByTestId('explorer-facets-of-rows')
    await expect(ofRows, 'the facets of the rows on the page come with the rows').toContainText(
        'Of the 10 rows on the page',
    )
    expect(await sum()).toBe(10)

    const span = page.getByTestId('explorer-facets-span')
    await expect(span).toContainText(/^Counted: the newest .+ of 1 d/, { timeout: 30_000 })
    await expect(ofRows, 'the count of the range replaced them').toHaveCount(0)
    const ordered = (await values.getByTestId('explorer-facet-count').allTextContents()).map((text) =>
        Number(text.replace(/\D/g, '')),
    )
    expect(
        [...ordered].sort((a, b) => b - a),
        'most rows first',
    ).toEqual(ordered)
    const more = page.getByTestId('explorer-facets-count-more')
    await expect(more).toBeVisible()
    expect(asked, 'one request, the server went through the parts itself').toHaveLength(1)
    expect(asked[0]).toMatchObject({ from, to, facet_windows: true })
    expect(asked[0].facet_anchor, 'the time of the oldest row on screen').toBeGreaterThan(from)
    const first = (await answers[0]).data
    expect(first.windows, 'the budget stopped the count after the first part').toHaveLength(1)
    expect([first.windows[0].from, first.windows[0].to]).toEqual([asked[0].facet_anchor, to])
    expect(first.from).toBe(asked[0].facet_anchor)
    expect(first.range_from).toBe(from)

    await more.click()
    await expect(span, 'the whole range is counted').toHaveCount(0, { timeout: 30_000 })
    expect(asked).toHaveLength(2)
    expect([asked[1].from, asked[1].to], 'from where the server stopped').toEqual([from, first.from])
    expect(asked[1]).not.toHaveProperty('facet_anchor')
    const second = (await answers[1]).data
    expect(second.from).toBe(from)
    expect(second.windows[0].to).toBe(first.from)
    second.windows.slice(1).forEach((window: any, i: number) => expect(window.to).toBe(second.windows[i].from))
    expect(await sum()).toBe(total)

    // The list of facets scrolls under the top row of the panel.
    const facetsPanel = page.getByTestId('explorer-facets')
    await page.getByTestId('explorer-facets-list').evaluate((list) => list.scrollTo(0, list.scrollHeight))
    await expect(facetsPanel.getByTestId('explorer-facets-toggle')).toBeInViewport()

    const queries = 1 + second.windows.length
    await facetsPanel.getByTestId('facets-diagnostics').click()
    await expect(panel(page).getByText(new RegExp(`^${queries} of ${queries} queries, `))).toContainText(
        `${total.toLocaleString('en-US')} rows`,
    )
    await expect(withStatus(page, 'done')).toHaveCount(queries)
    await expect(panel(page).getByTestId('diagnosed-query-sql').first(), 'an owner sees the SQL').toContainText(
        'GROUP BY',
    )

    assertNoErrors(errors)
})

test('Retry counts a failed window and the ones after it', async ({ page, browser }) => {
    const limit = (rate: { requests: number; period_ms: number } | null) =>
        withApi(browser, async (api) => {
            const current = await api('GET', `/ui/v1/sources/${source}/guardrails`)
            await api('PATCH', `/ui/v1/sources/${source}/guardrails`, { ...current.guardrails, rate_per_user: rate })
        })
    // The rows take one of the four, the graph the other three. With the facets
    // panel open its count would take one of them, before or after a window.
    await limit({ requests: 4, period_ms: 24 * HOUR })
    await page.addInitScript(
        (key) => localStorage.setItem(key, JSON.stringify({ open: false, width: 20 })),
        `telescope-facets:${source}`,
    )

    const errors = watchForErrors(page)
    const graphs = answersOf(page, 'graph-data')
    await login(page)
    await execute(page)

    await expect(page.getByText('The rest is not counted')).toBeVisible()
    await expect(page.getByTestId('explorer-graph'), 'the counted part stays').toBeVisible()
    await expect(page.getByTestId('window-progress')).toHaveAttribute('aria-label', `Counted windows: 3 of ${WINDOWS}`)

    await expect(page.getByTestId('graph-diagnostics')).toHaveText('4 queries, 1 failed')
    await page.getByTestId('graph-diagnostics').click()
    await expect(withStatus(page, 'done')).toHaveCount(3)
    await expect(withStatus(page, 'failed')).toHaveCount(1)
    await expect(withStatus(page, 'pending')).toHaveCount(WINDOWS - 4)
    await expect(withStatus(page, 'pending').first()).toHaveText('Not run')
    expect(graphs, 'a failure starts no more windows').toHaveLength(4)

    const retry = panel(page).getByTestId('diagnosed-query-retry')
    await expect(retry).toHaveCount(1)
    await retry.click()
    await expect.poll(() => graphs.length).toBe(5)
    await expect(retry, 'the limit still holds').toBeEnabled()
    await expect(withStatus(page, 'failed')).toHaveCount(1)
    await expect(withStatus(page, 'pending')).toHaveCount(WINDOWS - 4)
    expect(graphs, 'a retry that fails sends nothing else').toHaveLength(5)

    await limit(null)
    await retry.click()
    await expect(withStatus(page, 'done')).toHaveCount(WINDOWS)
    await expect(panel(page).getByText(summary(WINDOWS))).toContainText(allRows())
    await expect(retry).toHaveCount(0)
    await expect(page.getByTestId('graph-diagnostics')).toHaveText(
        new RegExp(`^${WINDOWS} queries, (\\d+ ms|\\d+\\.\\d s)$`),
    )
    await expect(page.getByText('The rest is not counted')).toHaveCount(0)
    expect(graphs, 'the counted windows are not read again').toHaveLength(5 + WINDOWS - 3)

    assertNoErrors(errors)
})
