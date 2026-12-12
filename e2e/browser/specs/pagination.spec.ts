import { expect, test, type APIRequestContext, type BrowserContext, type Locator, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * Server-side paging, through the browser: the pager, the page-size selector,
 * the state in the URL, the debounced search, the scroll-to-load lists, and
 * the lists that keep their state out of the URL.
 *
 * The data is made here, through the API, under a prefix unique to the run, and
 * removed again afterwards -- whatever happened in between. The screenshot task
 * runs after this spec against the same server and counts rows (the sources
 * shot expects exactly the demo fleet), so a leftover row is a broken shot.
 *
 * Serial: every test reads the same seeded set, and seeding it once per worker
 * would multiply it.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const exploreSource = process.env.TELESCOPE_SOURCE!
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!

/** More than one page at the default size of 25, fewer than two. */
const COUNT = 30
const prefix = `pg${Date.now().toString(36)}`
const pad = (n: number) => String(n).padStart(2, '0')
const seq = Array.from({ length: COUNT }, (_, i) => pad(i + 1))

const connSlug = (n: string) => `${prefix}-conn-${n}`
const srcSlug = (n: string) => `${prefix}-src-${n}`
/** Groups are created with slug = name, so either names the group. */
const groupName = (n: string) => `${prefix}-grp-${n}`
const viewName = (n: string) => `${prefix}-view-${n}`
const tokenName = (n: string) => `${prefix}-tok-${n}`
const accountName = (n: string) => `${prefix}-sa-${n}`
/** The one source the group bindings are made on. */
const boundSource = srcSlug('01')

interface Seeded {
    groupSlugs: string[]
    viewSlugs: string[]
    tokenSlugs: string[]
}
const seeded: Seeded = { groupSlugs: [], viewSlugs: [], tokenSlugs: [] }

/*
 * A signed-in API client. Through the real login form, like every other spec,
 * then the context's own request object -- which carries the session cookie --
 * plus the CSRF header the server wants on every write.
 */
async function apiFor(
    context: BrowserContext,
): Promise<(method: string, path: string, data?: unknown) => Promise<any>> {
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
        expect(body.validation?.result, `${method} ${path}: ${JSON.stringify(body.validation)}`).not.toBe(false)
        return body.data
    }
}

/** Fires the calls a few at a time: fast enough, without hammering a shared server. */
async function inBatches<T>(items: T[], run: (item: T) => Promise<void>, size = 6) {
    for (let i = 0; i < items.length; i += size) {
        await Promise.all(items.slice(i, i + size).map(run))
    }
}

function stubColumns() {
    const column = (type: string) => ({
        display_name: '',
        type,
        autocomplete: false,
        suggest: true,
        jsonstring: false,
        group_by: false,
        values: [],
    })
    return {
        time: column('datetime'),
        severity: column('string'),
        body: column('json'),
    }
}

test.beforeAll(async ({ browser }) => {
    test.setTimeout(180_000)
    const context = await browser.newContext()
    const api = await apiFor(context)
    try {
        await inBatches(seq, async (n) => {
            await api('POST', '/ui/v1/connections', {
                kind: 'docker',
                slug: connSlug(n),
                name: connSlug(n),
                description: 'pagination spec',
                data: { address: 'unix:///var/run/docker.sock' },
            })
            await api('POST', '/ui/v1/sources', {
                kind: 'docker',
                slug: srcSlug(n),
                name: srcSlug(n),
                description: 'pagination spec',
                time_column: 'time',
                date_column: '',
                severity_column: 'severity',
                default_chosen_columns: ['body'],
                execute_query_on_open: false,
                columns: stubColumns(),
                connection: connSlug(n),
                data: {},
            })
        })
        await inBatches(seq, async (n) => {
            const group = await api('POST', '/ui/v1/rbac/groups', { slug: groupName(n), name: groupName(n) })
            seeded.groupSlugs.push(group.slug)
            await api('POST', `/ui/v1/sources/${boundSource}/grant-role`, {
                subject: { kind: 'group', name: groupName(n) },
                role: 'tlsc-viewer',
            })
        })
        await inBatches(seq, async (n) => {
            const view = await api('POST', `/ui/v1/sources/${exploreSource}/saved-views`, {
                scope: 'personal',
                name: viewName(n),
                description: '',
                shared: false,
                data: { query: '' },
            })
            seeded.viewSlugs.push(view.slug)
        })
        await inBatches(seq, async (n) => {
            const token = await api('POST', '/ui/v1/auth/api-tokens', { name: tokenName(n) })
            seeded.tokenSlugs.push(token.slug)
        })
        // Each also a viewer on the bound source, for that page's third card.
        await inBatches(seq, async (n) => {
            await api('POST', '/ui/v1/service-accounts', { slug: accountName(n), description: 'pagination spec' })
            await api('POST', `/ui/v1/sources/${boundSource}/grant-role`, {
                subject: { kind: 'service_account', name: accountName(n) },
                role: 'tlsc-viewer',
            })
        })
    } finally {
        await context.close()
    }
})

test.afterAll(async ({ browser }) => {
    test.setTimeout(180_000)
    const context = await browser.newContext()
    const api = await apiFor(context)
    // Best effort, and each kind on its own: a failure removing one must not
    // leave the rest behind for the screenshot task to photograph.
    const attempt = async (run: () => Promise<unknown>) => {
        try {
            await run()
        } catch {
            // Reported by the assertions inside `api` in the test log; carry on.
        }
    }
    try {
        await inBatches(seeded.viewSlugs, (slug) =>
            attempt(() => api('DELETE', `/ui/v1/sources/${exploreSource}/saved-views/${slug}`)),
        )
        if (seeded.tokenSlugs.length > 0) {
            await attempt(() => api('POST', '/ui/v1/auth/api-tokens/delete', { slugs: seeded.tokenSlugs }))
        }
        await inBatches(seq, (n) => attempt(() => api('DELETE', `/ui/v1/service-accounts/${accountName(n)}`)))
        await inBatches(seq, (n) => attempt(() => api('DELETE', `/ui/v1/sources/${srcSlug(n)}`)))
        await inBatches(seq, (n) => attempt(() => api('DELETE', `/ui/v1/connections/${connSlug(n)}`)))
        await inBatches(seeded.groupSlugs, (slug) => attempt(() => api('DELETE', `/ui/v1/rbac/groups/${slug}`)))
    } finally {
        await context.close()
    }
})

/** The "26–30 of 30" label under a paged table: marked with the table's id plus `-range`. */
const rangeOf = (scope: Page | Locator, id: string) => scope.getByTestId(`${id}-range`)

async function pickPageSize(page: Page, card: Locator, size: number) {
    await card.getByTestId('pagination-page-sizer').click()
    await page.getByRole('option', { name: String(size), exact: true }).click()
}

async function sourceRows(card: Locator): Promise<string[]> {
    return card.locator('[data-qa^="source-link-"]').allTextContents()
}

test('the sources table pages, and the URL carries the page and its size', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources?q=${prefix}`)

    const card = page.getByTestId('sources-table')
    await expect(rangeOf(card, 'sources-table')).toHaveText(`1–25 of ${COUNT}`)
    expect(await sourceRows(card)).toHaveLength(25)

    await card.getByTestId('sources-table-pagination').getByRole('button', { name: '2', exact: true }).click()
    await expect(rangeOf(card, 'sources-table')).toHaveText(`26–${COUNT} of ${COUNT}`)
    await expect(page).toHaveURL(/[?&]page=2(&|$)/)
    await expect(page).toHaveURL(/[?&]size=25(&|$)/)

    // The link opens the same rows.
    await page.reload()
    await expect(rangeOf(card, 'sources-table')).toHaveText(`26–${COUNT} of ${COUNT}`)
    expect(await sourceRows(card)).toEqual(seq.slice(25).map(srcSlug))

    assertNoErrors(errors)
})

test('sorting and searching go to the server and reset to the first page', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources?q=${prefix}&page=2&size=25`)
    const card = page.getByTestId('sources-table')
    await expect(rangeOf(card, 'sources-table')).toHaveText(`26–${COUNT} of ${COUNT}`)

    // Name is the default order, ascending; one click turns it around -- across
    // the whole set, not just the rows on screen.
    // Gravity's sort control is the button inside the header cell, around the
    // label and its arrow -- not the whole cell.
    await card.getByRole('columnheader', { name: 'Name' }).getByRole('button').click()
    await expect(rangeOf(card, 'sources-table')).toHaveText(`1–25 of ${COUNT}`)
    await expect(page).not.toHaveURL(/[?&]page=/)
    await expect(card.locator('[data-qa^="source-link-"]').first()).toHaveText(srcSlug(pad(COUNT)))

    // The filter is debounced and searched on the server.
    // The filter sits above the card, not inside it.
    await page.getByTestId('sources-table-filter').locator('input').fill(srcSlug('07'))
    await expect(rangeOf(card, 'sources-table')).toHaveText('1–1 of 1')
    expect(await sourceRows(card)).toEqual([srcSlug('07')])
    await expect(page).toHaveURL(new RegExp(`[?&]q=${srcSlug('07')}(&|$)`))

    assertNoErrors(errors)
})

test('the page size is remembered, keeps the first visible row, and a link overrides it', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources?q=${prefix}&size=5&page=3`)
    const card = page.getByTestId('sources-table')
    await expect(rangeOf(card, 'sources-table')).toHaveText(`11–15 of ${COUNT}`)

    // Row 11 was first on screen; at 25 per page it is on page 1.
    await pickPageSize(page, card, 25)
    await expect(rangeOf(card, 'sources-table')).toHaveText(`1–25 of ${COUNT}`)

    await pickPageSize(page, card, 50)
    await expect(rangeOf(card, 'sources-table')).toHaveText(`1–${COUNT} of ${COUNT}`)

    // Remembered: a plain visit opens at 50.
    await page.goto(`${url}/sources?q=${prefix}`)
    await expect(rangeOf(card, 'sources-table')).toHaveText(`1–${COUNT} of ${COUNT}`)

    // But a link names its own size, and wins.
    await page.goto(`${url}/sources?q=${prefix}&page=2&size=25`)
    await expect(rangeOf(card, 'sources-table')).toHaveText(`26–${COUNT} of ${COUNT}`)

    assertNoErrors(errors)
})

test('the connection picker in the source wizard loads more as it is scrolled', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/-/new`)

    // The picker loads an unfiltered page the moment it opens, and that page
    // may already hold every seeded row -- so the rows on screen prove nothing
    // about paging. The requests carrying the typed search do: a first page of
    // 20, then the rest from offset 20.
    const pickerPage = (offset: string) => (request: { url(): string }) => {
        const requested = new URL(request.url())
        return (
            requested.pathname.endsWith('/ui/v1/connections') &&
            requested.searchParams.get('q') === prefix &&
            requested.searchParams.get('offset') === offset &&
            requested.searchParams.get('limit') === '20' &&
            requested.searchParams.get('access') === 'use'
        )
    }
    const firstPage = page.waitForRequest(pickerPage('0'))
    const secondPage = page.waitForRequest(pickerPage('20'))

    await page.getByTestId('source-connection').click()
    await page.keyboard.type(prefix)
    await firstPage

    // While more exist the list ends in a load-more row, and its coming into
    // view fetches them. In a tall popup it is in view already.
    const more = page.getByTestId('load-more')
    await more.scrollIntoViewIfNeeded({ timeout: 2_000 }).catch(() => undefined)
    await secondPage

    const options = page.getByRole('option').filter({ hasText: prefix })
    await expect(options).toHaveCount(COUNT)
    await expect(more, 'nothing left to load, so no load-more row').toHaveCount(0)

    // A typed name reaches a connection without scrolling.
    await page.keyboard.press('ControlOrMeta+A')
    await page.keyboard.type(connSlug('27'))
    await expect(options).toHaveCount(1)
    await options.first().click()
    await expect(page.getByTestId('source-connection')).toContainText(connSlug('27'))

    assertNoErrors(errors)
})

test('the role-binding tables page on their own, outside the URL', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${boundSource}?tab=access`)

    const groups = page.getByTestId('group-bindings')
    await expect(groups.getByTestId('group-bindings-range')).toHaveText(`1–25 of ${COUNT}`)
    await groups.getByTestId('group-bindings-pagination').getByRole('button', { name: '2', exact: true }).click()
    await expect(groups.getByTestId('group-bindings-range')).toHaveText(`26–${COUNT} of ${COUNT}`)
    await expect(groups.getByText(groupName(pad(COUNT)))).toBeVisible()

    // The other card did not move, and nothing was written to the URL.
    await expect(page.getByTestId('user-bindings').getByTestId('user-bindings-range')).not.toHaveText(/^26/)
    await expect(page).not.toHaveURL(/[?&]page=/)

    await groups.getByTestId('group-bindings-filter').locator('input').fill(groupName('09'))
    await expect(groups.getByTestId('group-bindings-range')).toHaveText('1–1 of 1')

    assertNoErrors(errors)
})

test('the saved-views drawer searches on the server and loads more as it is scrolled', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/explore/logs/${exploreSource}?from=${fromMs}&to=${toMs}`)
    await expect(page.getByTestId('explorer-table')).toBeVisible()

    // One-line views are short: in a tall window the end of the first page is
    // in view at once and the rest arrives before the rows can be counted. The
    // requests prove the paging: a first page of 20, then the rest from 20.
    const viewsPage = (offset: string) => (request: { url(): string }) => {
        const requested = new URL(request.url())
        return (
            requested.pathname.endsWith(`/sources/${exploreSource}/saved-views`) &&
            requested.searchParams.get('offset') === offset &&
            requested.searchParams.get('limit') === '20'
        )
    }
    const firstPage = page.waitForRequest(viewsPage('0'))
    const secondPage = page.waitForRequest(viewsPage('20'))

    await page.getByTestId('saved-views-open').click()
    const panel = page.getByTestId('saved-views-list')
    const views = panel.locator('[data-qa^="saved-view-"]').filter({ hasText: prefix })
    await firstPage

    // The end of the list coming into view is what asks for the rest.
    await panel.getByTestId('saved-views-end').scrollIntoViewIfNeeded()
    await secondPage
    await expect(views).toHaveCount(COUNT)

    await panel.getByTestId('saved-views-filter').locator('input').fill(viewName('13'))
    await expect(views).toHaveCount(1)
    await expect(views.first()).toContainText(viewName('13'))

    assertNoErrors(errors)
})

test('a failed further page in the saved-views drawer waits for Retry instead of refetching', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/explore/logs/${exploreSource}?from=${fromMs}&to=${toMs}`)
    await expect(page.getByTestId('explorer-table')).toBeVisible()

    let failedRequests = 0
    const morePages = (requestUrl: URL) =>
        requestUrl.pathname.endsWith('/saved-views') && Number(requestUrl.searchParams.get('offset')) > 0
    await page.route(morePages, (route) => {
        failedRequests++
        return route.fulfill({ json: { result: false, errors: ['saved views are down'], messages: [] } })
    })

    await page.getByTestId('saved-views-open').click()
    const panel = page.getByTestId('saved-views-list')
    const views = panel.locator('[data-qa^="saved-view-"]').filter({ hasText: prefix })
    await expect(views).toHaveCount(20)

    await panel.getByTestId('saved-views-end').scrollIntoViewIfNeeded()
    await expect(panel.getByTestId('saved-views-more-failed')).toBeVisible()
    // The end marker is still on screen; one failure must not turn into a stream.
    await page.waitForTimeout(1000)
    expect(failedRequests).toBe(1)
    await expect(views).toHaveCount(20)

    await page.unroute(morePages)
    await panel.getByTestId('saved-views-retry').click()
    await expect(views).toHaveCount(COUNT)
    await expect(panel.getByTestId('saved-views-more-failed')).toHaveCount(0)

    assertNoErrors(errors)
})

test('the API tokens table pages inside the settings panel, outside the URL', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources`)

    await page.getByTestId('open-settings').click()
    await page.getByText('API tokens', { exact: true }).first().click()
    const before = page.url()

    const card = page.getByTestId('api-tokens-table')
    await page.getByTestId('api-tokens-table-filter').locator('input').fill(prefix)
    await expect(card.getByTestId('api-tokens-table-range')).toHaveText(`1–25 of ${COUNT}`)
    await card.getByTestId('api-tokens-table-pagination').getByRole('button', { name: '2', exact: true }).click()
    await expect(card.getByTestId('api-tokens-table-range')).toHaveText(`26–${COUNT} of ${COUNT}`)

    // The page behind the panel owns the URL; the panel never touched it.
    expect(page.url()).toBe(before)

    assertNoErrors(errors)
})

test('the roles table pages on the server, built-in and custom roles together', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    // Every built-in role's slug starts with tlsc-, so the filter keeps exactly them.
    await page.goto(`${url}/rbac/roles?q=tlsc&size=5`)

    const card = page.getByTestId('roles-table')
    await expect(rangeOf(card, 'roles-table')).toHaveText(/^1–5 of \d+$/)
    await expect(card.locator('[data-qa^="role-link-"]')).toHaveCount(5)

    await card.getByTestId('roles-table-pagination').getByRole('button', { name: '2', exact: true }).click()
    await expect(rangeOf(card, 'roles-table')).toHaveText(/^6–10 of \d+$/)
    await expect(page).toHaveURL(/[?&]page=2(&|$)/)

    await card.getByRole('columnheader', { name: 'Name' }).getByRole('button').click()
    await expect(rangeOf(card, 'roles-table')).toHaveText(/^1–5 of \d+$/)
    await expect(page).not.toHaveURL(/[?&]page=/)

    assertNoErrors(errors)
})

test('the service accounts table pages, and the Mine filter is part of the URL', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/service-accounts?q=${prefix}`)

    const card = page.getByTestId('service-accounts-table')
    const rows = card.locator('[data-qa^="service-account-link-"]')
    await expect(rangeOf(card, 'service-accounts-table')).toHaveText(`1–25 of ${COUNT}`)
    await expect(rows).toHaveCount(25)

    await card.getByTestId('service-accounts-table-pagination').getByRole('button', { name: '2', exact: true }).click()
    await expect(rangeOf(card, 'service-accounts-table')).toHaveText(`26–${COUNT} of ${COUNT}`)
    await expect(page).toHaveURL(/[?&]page=2(&|$)/)
    await page.reload()
    await expect(rangeOf(card, 'service-accounts-table')).toHaveText(`26–${COUNT} of ${COUNT}`)
    expect(await rows.allTextContents()).toEqual(seq.slice(25).map(accountName))

    // The admin created every one, so owns every one: Mine keeps them all.
    await page.goto(`${url}/service-accounts?q=${prefix}&show=mine`)
    await expect(rangeOf(card, 'service-accounts-table')).toHaveText(`1–25 of ${COUNT}`)

    assertNoErrors(errors)
})

test('the service account bindings on a source page on their own', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${boundSource}?tab=access`)

    const accounts = page.getByTestId('service_account-bindings')
    await accounts.getByTestId('service_account-bindings-filter').locator('input').fill(prefix)
    await expect(accounts.getByTestId('service_account-bindings-range')).toHaveText(`1–25 of ${COUNT}`)
    await accounts
        .getByTestId('service_account-bindings-pagination')
        .getByRole('button', { name: '2', exact: true })
        .click()
    await expect(accounts.getByTestId('service_account-bindings-range')).toHaveText(`26–${COUNT} of ${COUNT}`)
    await expect(accounts.getByText(accountName(pad(COUNT)))).toBeVisible()

    // The group card next to it did not move.
    await expect(page.getByTestId('group-bindings').getByTestId('group-bindings-range')).not.toHaveText(/^26/)
    await expect(page).not.toHaveURL(/[?&]page=/)

    assertNoErrors(errors)
})
