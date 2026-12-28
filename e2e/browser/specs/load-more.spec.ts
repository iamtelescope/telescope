import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * Load more reads the next, older rows of the query that ran and puts them under
 * the ones on screen, whatever was edited in the controls since.
 *
 * On a table of its own, made here beside the seeded one and dropped after,
 * because what matters is the times of the rows: apart, many at one time, and
 * more at one time than a page can hold.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const source = `more${Date.now().toString(36)}`
const table = `load_more_${source}`

const HOUR = 3_600_000
const base = Math.floor(Date.now() / HOUR) * HOUR - 24 * HOUR
/** A row each second, numbered from the newest. */
const SPREAD = 120
/** Ten rows apart, then thirty at one time, then five more apart. */
const groupsAt = base - 4 * HOUR
/** More rows at one time than a page holds, and two older ones. */
const hugeAt = base - 8 * HOUR
const PAGE_MAX = 10_000

type Api = (method: string, path: string, data?: unknown) => Promise<any>

async function apiFor(context: BrowserContext): Promise<Api> {
    const page = await context.newPage()
    await login(page)
    await page.close()
    const csrf = (await context.cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    return async (method, path, data) => {
        const response = await context.request.fetch(`${url}${path}`, {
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

/** Hands over the API and the ClickHouse of the seeded source, as the user who may write there. */
async function withDatabase(
    browser: Browser,
    run: (api: Api, sql: (query: string) => Promise<void>, seeded: any) => Promise<void>,
) {
    const context = await browser.newContext()
    try {
        const api = await apiFor(context)
        const seeded = await api('GET', `/ui/v1/sources/${seededSource}`)
        const { data } = await api('GET', `/ui/v1/connections/${seeded.connection.slug}`)
        const sql = async (query: string) => {
            const response = await context.request.post(`http://${data.host}:${data.port}/?user=default`, {
                data: query,
                headers: { 'Content-Type': 'text/plain' },
            })
            expect(response.ok(), `${query}: ${await response.text()}`).toBe(true)
        }
        await run(api, sql, seeded)
    } finally {
        await context.close()
    }
}

const at = (ms: string) => `fromUnixTimestamp64Milli(toInt64(${ms}))`

test.beforeAll(async ({ browser }) => {
    await withDatabase(browser, async (api, sql, seeded) => {
        const name = `${seeded.data.database}.${table}`
        const insert = (count: number, ms: string, body: string) =>
            sql(`INSERT INTO ${name} SELECT ${at(ms)}, ${body} FROM numbers(${count})`)
        await sql(`CREATE TABLE ${name} (Time DateTime64(3), Body String) ENGINE = MergeTree ORDER BY Time`)
        await insert(SPREAD, `${base} - (number + 1) * 1000`, `concat('spread ', toString(number + 1))`)
        await insert(10, `${groupsAt} - (number + 1) * 1000`, `concat('before ', toString(number + 1))`)
        await insert(30, `${groupsAt} - 60000`, `concat('together ', toString(number + 1))`)
        await insert(5, `${groupsAt} - 120000 - number * 1000`, `concat('after ', toString(number + 1))`)
        await insert(PAGE_MAX + 5, `${hugeAt} - 1000`, `concat('huge ', toString(number + 1))`)
        await insert(2, `${hugeAt} - 2000 - number * 1000`, `concat('older ', toString(number + 1))`)

        const column = seeded.columns.Body
        await api('POST', '/ui/v1/sources', {
            kind: seeded.kind,
            slug: source,
            name: source,
            description: 'load more spec',
            time_column: 'Time',
            date_column: '',
            severity_column: '',
            default_chosen_columns: ['Body'],
            execute_query_on_open: true,
            columns: {
                Time: { ...column, display_name: '', type: 'DateTime64(3)' },
                Body: { ...column, display_name: '', type: 'String' },
            },
            connection: seeded.connection.slug,
            data: { ...seeded.data, table },
        })
    })
})

test.afterAll(async ({ browser }) => {
    await withDatabase(browser, async (api, sql, seeded) => {
        await api('DELETE', `/ui/v1/sources/${source}`)
        await sql(`DROP TABLE IF EXISTS ${seeded.data.database}.${table}`)
    })
})

const rows = (page: Page) => page.locator('[data-qa^="table-row-"]')
const more = (page: Page) => page.getByTestId('explorer-load-more')
const shown = (page: Page) => page.getByTestId('explorer-load-more-count')
const end = (page: Page) => page.getByTestId('explorer-load-more-end')
const spreadBodies = (count: number) => Array.from({ length: count }, (_, i) => `spread ${i + 1}`)

async function bodies(page: Page): Promise<string[]> {
    return rows(page).evaluateAll((all) => all.map((row) => row.lastElementChild?.textContent ?? ''))
}

/** Opens the last ten minutes before a time and waits for all the reads of the run. */
async function open(page: Page, to: number, limit: number) {
    await page.goto(`${url}/explore/logs/${source}?from=${to - 600_000}&to=${to}&limit=${limit}`)
    await expect(rows(page).first()).toBeVisible()
    await page.waitForLoadState('networkidle')
}

/** The oldest time that the band on the histogram reaches, or null without a band. */
async function bandEnd(page: Page): Promise<number | null> {
    const span = await page.getByTestId('explorer-histogram').getAttribute('data-shown-span')
    return span === null ? null : Number(span.split(' ')[1])
}

async function chooseSize(page: Page, size: number) {
    await page.getByTestId('explorer-load-more-size').click()
    await page.getByRole('option', { name: String(size), exact: true }).click()
    await expect(more(page)).toHaveText(`Load ${size} more`)
}

test('older rows of the query that ran go under the ones on screen', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const asked: string[] = []
    const sent: any[] = []
    page.on('request', (request) => {
        const path = new URL(request.url()).pathname
        if (request.method() === 'POST' && path.startsWith(`/ui/v1/sources/${source}/`)) {
            asked.push(path.slice(`/ui/v1/sources/${source}/`.length))
            if (path.endsWith('/data/next')) {
                sent.push(request.postDataJSON())
            }
        }
    })

    await open(page, base, 50)
    expect(await bodies(page)).toEqual(spreadBodies(50))
    await expect(more(page), 'the size is the limit of the query').toHaveText('Load 50 more')
    await expect.poll(() => bandEnd(page)).toBe(base - 50_000)
    await expect(shown(page), 'the count is where the reader is').toHaveText('50 of 120 rows shown')
    const link = page.url()

    asked.length = 0
    await more(page).click()
    await expect(rows(page)).toHaveCount(100)
    expect(await bodies(page)).toEqual(spreadBodies(100))
    await expect(shown(page)).toHaveText('100 of 120 rows shown')
    await expect.poll(() => bandEnd(page), 'the band grows').toBe(base - 100_000)
    await page.waitForLoadState('networkidle')
    expect(asked, 'neither the graph nor the facets are read again').toEqual(['data/next'])

    // Edits without Execute: the query on screen goes on.
    const editor = page.getByTestId('explorer-controls').locator('.flyql-editor textarea').first()
    await editor.fill("Body = 'nothing'")
    await page.keyboard.press('Escape')
    await expect(editor).toHaveValue("Body = 'nothing'")
    await chooseSize(page, 10)
    await more(page).click()
    await expect(rows(page)).toHaveCount(110)
    expect(await bodies(page)).toEqual(spreadBodies(110))
    expect(sent[1].query ?? '').toBe('')
    expect(sent[1].page_size).toBe(10)
    expect(page.url(), 'the link stays the one of the query').toBe(link)

    await more(page).click()
    await expect(rows(page)).toHaveCount(SPREAD)
    expect(await bodies(page)).toEqual(spreadBodies(SPREAD))
    // The last page came full, so only the next one can say that nothing is left.
    await more(page).click()
    await expect(end(page)).toHaveText('These are all the rows of the time range')
    await expect(more(page)).toHaveCount(0)
    await expect(shown(page)).toHaveText('120 of 120 rows shown')
    await expect(rows(page)).toHaveCount(SPREAD)
    await expect.poll(() => bandEnd(page), 'nothing is left to tell apart').toBeNull()

    await page.reload()
    await expect(more(page)).toHaveText('Load 50 more')
    await expect(rows(page)).toHaveCount(50)

    assertNoErrors(errors)
})

test('Execute starts over, also while more rows are on their way', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await open(page, base, 25)
    await chooseSize(page, 100)
    await chooseSize(page, 25)
    await more(page).click()
    await expect(rows(page)).toHaveCount(50)
    await chooseSize(page, 10)

    let release = () => {}
    const held = new Promise<void>((resolve) => (release = resolve))
    await page.route('**/data/next', async (route) => {
        await held
        await route.continue().catch(() => {})
    })
    await more(page).click()
    await expect(more(page)).toBeDisabled()
    await page.getByTestId('explorer-execute').click()
    await expect(rows(page)).toHaveCount(25)
    await expect(more(page), 'the size is the limit again').toHaveText('Load 25 more')
    await expect(more(page)).toBeEnabled()
    release()
    await page.waitForLoadState('networkidle')
    await expect(rows(page), 'the cancelled page does not land').toHaveCount(25)

    assertNoErrors(errors)
})

test('a failed load keeps the rows and can be tried again', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await open(page, base, 50)

    await page.route('**/data/next', (route) =>
        route.fulfill({
            json: {
                result: false,
                data: null,
                messages: [],
                errors: ['too slow'],
                validation: { result: true, fields: {}, columns: {}, non_field: [] },
            },
        }),
    )
    await more(page).click()
    await expect(page.getByTestId('explorer-load-more-error')).toHaveText('too slow')
    await expect(rows(page)).toHaveCount(50)
    await page.unroute('**/data/next')
    await more(page).click()
    await expect(rows(page)).toHaveCount(100)
    await expect(page.getByTestId('explorer-load-more-error')).toHaveCount(0)

    assertNoErrors(errors)
})

test('the query that completes the last time is in Diagnostics', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await open(page, base, 50)
    await expect(page.getByTestId('logs-diagnostics')).toHaveText(/^2 queries, /)
    await page.getByTestId('logs-diagnostics').click()
    const details = page.getByTestId('logs-diagnostics-details')
    await expect(details).toContainText('Query 2')
    await expect(details.getByTestId('diagnosed-query-sql')).toHaveCount(2)

    assertNoErrors(errors)
})

test('a load that a limit cut short says so', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await open(page, base, 50)
    const short = page.getByTestId('explorer-load-more-short')
    await expect(short).toHaveCount(0)

    await page.route('**/data/next', async (route) => {
        const response = await route.fetch()
        const json = await response.json()
        json.data.rows = json.data.rows.slice(0, 3)
        json.data.stopped = 'the answer reached the size limit of 32 MB'
        await route.fulfill({ response, json })
    })
    await more(page).click()
    await expect(shown(page)).toHaveText('53 of 120 rows shown')
    await expect(short).toContainText(
        'Only 3 of the 50 rows asked for were loaded: the answer reached the size limit of 32 MB.',
    )
    await page.unroute('**/data/next')
    await more(page).click()
    await expect(short, 'a whole load has nothing to say').toHaveCount(0)

    assertNoErrors(errors)
})

test('the rows of one time come together', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await open(page, groupsAt, 20)

    const first = await bodies(page)
    expect(first).toHaveLength(40)
    expect(
        first.filter((body) => body.startsWith('together ')),
        'more than the limit, and whole',
    ).toHaveLength(30)
    await more(page).click()
    await expect(rows(page)).toHaveCount(45)
    expect((await bodies(page)).slice(40)).toEqual([1, 2, 3, 4, 5].map((n) => `after ${n}`))
    await expect(end(page)).toBeVisible()

    assertNoErrors(errors)
})

test('more rows at one time than a page holds are said to be missing, and many rows to be slow', async ({ page }) => {
    test.setTimeout(120_000)
    const errors = watchForErrors(page)
    await login(page)
    await open(page, hugeAt, 10)

    await expect(rows(page)).toHaveCount(PAGE_MAX)
    const results = page.getByTestId('explorer-results')
    await expect(results).toContainText('More rows share one timestamp than fit in a page')
    await expect(page.getByTestId('explorer-load-more-slow')).toContainText('10,000 rows or more are on screen')
    await more(page).click()
    await expect(rows(page)).toHaveCount(PAGE_MAX + 2)
    await expect(results, 'the warning stays').toContainText('More rows share one timestamp than fit in a page')
    await expect(end(page), 'not all of them').toHaveText('No more rows to load')

    assertNoErrors(errors)
})
