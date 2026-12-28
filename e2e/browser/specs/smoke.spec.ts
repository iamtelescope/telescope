import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The shipped UI, driven through a real browser.
 *
 * Everything else in this suite talks to /ui/v1 directly, so a broken bundle, a
 * broken login template, or an SPA that fails to boot passes all of it. This is
 * the only check that touches what a person actually loads.
 *
 * Configuration comes from the environment because the task supplies it from
 * upstream contracts -- the source slug and the expected row count are the
 * fixture's, not this file's, so the two cannot drift apart.
 */
const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!
const expectedRows = Number(process.env.TELESCOPE_ROWS)
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!
const uniqueBody = process.env.TELESCOPE_BODY!

test('the prerendered login page signs a user in', async ({ page }) => {
    const errors = watchForErrors(page)

    await page.goto(`${url}/login`)

    // The prerendered template, not the SPA -- if the release build shipped a
    // stale or unstyled copy, this is where it shows.
    await expect(page.getByTestId('login-form')).toBeVisible()

    await page.fill('input[name="username"]', process.env.TELESCOPE_USER!)
    await page.fill('input[name="password"]', process.env.TELESCOPE_PASSWORD!)
    await page.getByTestId('login-submit').click()

    // Landing anywhere other than /login means the session cookie took.
    await expect(page).not.toHaveURL(/\/login/)

    assertNoErrors(errors)
})

test('the SPA boots and the explorer shows the seeded rows', async ({ page }) => {
    const errors = watchForErrors(page)
    // Telescope runs in closed networks: a page must load nothing from outside.
    const outside: string[] = []
    page.on('request', (request) => {
        const target = new URL(request.url())
        if (target.protocol.startsWith('http') && target.origin !== new URL(url).origin) {
            outside.push(request.url())
        }
    })
    await login(page)

    /*
     * Straight to the explorer with the fixture's window in the URL. The rows
     * are dated relative to the run, so the default range would not contain
     * them -- and a test that passes only because a default happens to be wide
     * enough is a test that will fail for an unrelated reason later.
     */
    await page.goto(`${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}`)

    // The SPA mounted at all.
    await expect(page.getByTestId('explorer')).toBeVisible()

    // The query ran and the table rendered. Playwright waits, so no sleep here.
    const table = page.getByTestId('explorer-table')
    await expect(table).toBeVisible({ timeout: 30_000 })

    /*
     * Every seeded row is on screen, not merely some of them. Counting is what
     * separates "the table rendered" from "the table rendered the right data" --
     * a filter left applied, or a limit misread, shows up here and nowhere else.
     */
    const rows = table.locator('[data-qa^="table-row-"]')
    await expect(rows).toHaveCount(expectedRows, { timeout: 30_000 })

    // And the row only one fixture line carries, so the content is real.
    await expect(table.getByText(uniqueBody).first()).toBeVisible()

    /*
     * The histogram is a separate render path from the table -- a different
     * request, a different component, its own failure modes -- so the card
     * being present says nothing about the chart inside it. yagr draws to a
     * canvas, and that canvas existing is the difference between "the graph
     * loaded" and "the graph's frame loaded".
     */
    const graph = page.getByTestId('explorer-graph')
    await expect(graph).toBeVisible()
    await expect(graph.locator('canvas').first()).toBeVisible({ timeout: 30_000 })

    expect(outside, 'requests to other sites').toEqual([])
    assertNoErrors(errors)
})
