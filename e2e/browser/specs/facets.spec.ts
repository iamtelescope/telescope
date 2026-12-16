import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!
const expectedRows = Number(process.env.TELESCOPE_ROWS)
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!

const explorer = `${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}`

function counts(texts: string[]): number[] {
    return texts.map((text) => Number(text.replace(/\D/g, '')))
}

test('a checked value narrows the rows and the counts, and the values stay in place', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer)

    const panel = page.getByTestId('explorer-facets')
    await expect(panel).toBeVisible({ timeout: 30_000 })
    const severity = page.getByTestId('explorer-facet-SeverityText')
    await expect(page.getByTestId('explorer-facet-ServiceName')).toBeVisible()
    const values = severity.getByTestId('explorer-facet-value')
    await expect(values.first()).toBeVisible({ timeout: 30_000 })

    const all = await values.count()
    expect(all).toBeGreaterThan(1)
    const shown = counts(await values.getByTestId('explorer-facet-count').allTextContents())
    expect(shown.reduce((a, b) => a + b, 0)).toBeLessThanOrEqual(expectedRows)
    expect([...shown].sort((a, b) => b - a)).toEqual(shown)

    const names = await values.getByTestId('explorer-facet-label').allTextContents()

    const first = values.first()
    const value = (await first.getByTestId('explorer-facet-label').textContent())!.trim()
    await first.getByTestId('explorer-facet-check').click()
    const labels = page.getByTestId('explorer-selected-facet')
    await expect(labels).toHaveCount(1)
    const narrowedCounts = values.getByTestId('explorer-facet-narrowed')
    await expect(narrowedCounts, 'counted without Execute').toHaveCount(all, { timeout: 30_000 })
    const expected = [shown[0], ...shown.slice(1).map(() => 0)]
    expect(counts(await narrowedCounts.allTextContents())).toEqual(expected)
    expect(counts(await values.getByTestId('explorer-facet-count').allTextContents())).toEqual(shown)
    await first.getByTestId('explorer-facet-check').click()
    await expect(narrowedCounts, 'nothing selected, one number').toHaveCount(0)
    await first.getByTestId('explorer-facet-check').click()
    await expect(narrowedCounts).toHaveCount(all, { timeout: 30_000 })
    await expect(page).not.toHaveURL(/facets=/)
    const execute = page.getByTestId('explorer-execute')
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()

    await expect(page).toHaveURL(/facets=/)
    await expect(page).not.toHaveURL(/query=/)
    await expect(labels).toHaveCount(1)
    await expect(labels.first()).toContainText(`SeverityText = "${value}"`)
    await expect(first).toHaveAttribute('data-state', 'included')
    await expect(values).toHaveCount(all)
    await expect(values.nth(1)).toHaveAttribute('data-none', 'true')
    await expect(first).toHaveAttribute('data-none', 'false')
    expect(counts(await narrowedCounts.allTextContents())).toEqual(expected)
    expect(await values.getByTestId('explorer-facet-label').allTextContents()).toEqual(names)
    const services = page.getByTestId('explorer-facet-ServiceName').getByTestId('explorer-facet-value')
    const narrowed = counts(await services.getByTestId('explorer-facet-narrowed').allTextContents())
    expect(narrowed.reduce((a, b) => a + b, 0)).toBe(shown[0])

    const second = values.nth(1)
    const other = (await second.getByTestId('explorer-facet-label').textContent())!.trim()
    await second.hover()
    await second.getByRole('button', { name: 'Exclude', exact: true }).click()
    await expect(labels).toHaveCount(2)
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()
    await expect(labels.nth(1)).toContainText(`SeverityText != "${other}"`)

    await expect(page).toHaveURL(/facets=.*%21%3D|facets=.*!=/)
    await page.reload()
    await expect(labels).toHaveCount(2, { timeout: 30_000 })
    await expect(values.first()).toBeVisible({ timeout: 30_000 })
    await expect(values).toHaveCount(all)

    await labels.nth(1).getByRole('button').click()
    await expect(labels).toHaveCount(1)

    await page.getByTestId('explorer-facets-to-query').click()
    await expect(labels).toHaveCount(0)
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()
    await expect(page).toHaveURL(/query=SeverityText/)
    await expect(page).not.toHaveURL(/facets=/)

    await page.getByTestId('explorer-facets-search').locator('input').fill('nothing like this')
    await expect(severity).toBeHidden()

    assertNoErrors(errors)
})

test('quick clicks are counted once, and a new one stops the count in flight', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer)

    const values = page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value')
    await expect(values.first()).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    const all = await values.count()
    const check = (n: number) => values.nth(n).getByTestId('explorer-facet-check')

    const asked: string[] = []
    let hold = false
    await page.route(/\/ui\/v1\/sources\/[^/]+\/facets$/, async (route) => {
        asked.push(route.request().postDataJSON().narrow_query ?? '')
        if (!hold) {
            await route.continue()
        }
    })

    await check(0).click()
    await check(1).click()
    await check(0).click()
    await expect(values.getByTestId('explorer-facet-narrowed')).toHaveCount(all, { timeout: 30_000 })
    expect(asked).toHaveLength(1)

    hold = true
    const stopped = page.waitForEvent('requestfailed', (request) => request.url().endsWith('/facets'))
    await check(0).click()
    await expect.poll(() => asked.length).toBe(2)
    await expect(page.getByTestId('explorer-facets-progress')).toBeVisible()
    await expect(page.getByTestId('explorer-progress'), 'the rows are not read').toHaveCount(0)
    hold = false
    await check(1).click()
    await stopped
    await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
    expect(asked).toHaveLength(3)
    expect(asked[2]).not.toBe(asked[1])

    assertNoErrors(errors)
})

test('a new selection leaves the counts of the run as they are, in a relative range too', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const answer = () => page.waitForResponse((response) => response.url().endsWith('/facets'))
    const first = answer()
    await page.goto(`${url}/explore/logs/${source}?from=now-3650d&to=now`)
    const run = (await (await first).json()).data
    expect(run.to - run.from).toBe(3650 * 24 * 3_600_000)

    const values = page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value')
    await expect(values.first()).toBeVisible({ timeout: 30_000 })
    const shown = await values.getByTestId('explorer-facet-count').allTextContents()

    // Rows that came in since the run: the answer has higher counts than the screen.
    await page.route(/\/ui\/v1\/sources\/[^/]+\/facets$/, async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        for (const column of body.data.facets.columns) {
            for (const value of column.values) {
                value.count += 1000
            }
        }
        await route.fulfill({ response, json: body })
    })
    const second = answer()
    await values.first().getByTestId('explorer-facet-check').click()
    const asked = (await second).request().postDataJSON()
    expect([asked.from, asked.to], 'the range of the run, not a later one').toEqual([run.from, run.to])
    await expect(values.getByTestId('explorer-facet-narrowed')).toHaveCount(shown.length)
    expect(await values.getByTestId('explorer-facet-count').allTextContents()).toEqual(shown)

    assertNoErrors(errors)
})

test('a Map column has a facet for each key, and a value of one narrows the rows', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer)

    const keys = page.getByTestId('explorer-facet-LogAttributes-keys')
    await expect(keys).toBeVisible({ timeout: 30_000 })
    const browser = page.getByTestId('explorer-facet-LogAttributes.browser')
    await expect(browser).toBeVisible()
    await expect(page.getByTestId('explorer-facet-LogAttributes.username')).toBeVisible()
    const values = browser.getByTestId('explorer-facet-value')
    await expect(values, 'a key is closed until asked for').toHaveCount(0)
    await browser.getByRole('button', { name: 'browser' }).click()
    await expect(values.first()).toBeVisible()
    const all = await values.count()
    expect(all).toBeGreaterThan(1)
    const shown = counts(await values.getByTestId('explorer-facet-count').allTextContents())
    expect(shown.reduce((a, b) => a + b, 0)).toBeLessThanOrEqual(expectedRows)

    const value = (await values.first().getByTestId('explorer-facet-label').textContent())!.trim()
    await values.first().getByTestId('explorer-facet-check').click()
    await expect(values.getByTestId('explorer-facet-narrowed')).toHaveCount(all, { timeout: 30_000 })
    expect(counts(await values.getByTestId('explorer-facet-narrowed').allTextContents())).toEqual([
        shown[0],
        ...shown.slice(1).map(() => 0),
    ])
    const labels = page.getByTestId('explorer-selected-facet')
    await expect(labels.first()).toContainText(`LogAttributes.browser = "${value}"`)

    const execute = page.getByTestId('explorer-execute')
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()
    await expect(page).toHaveURL(/facets=/)
    await page.reload()
    await expect(labels).toHaveCount(1, { timeout: 30_000 })
    await expect(values, 'a key with a selected value opens').toHaveCount(all, { timeout: 30_000 })
    await expect(values.first()).toHaveAttribute('data-state', 'included')
    const services = page.getByTestId('explorer-facet-ServiceName').getByTestId('explorer-facet-value')
    const narrowed = counts(await services.getByTestId('explorer-facet-narrowed').allTextContents())
    expect(narrowed.reduce((a, b) => a + b, 0)).toBe(shown[0])

    const search = page.getByTestId('explorer-facets-search').locator('input')
    await search.fill('BROWS')
    await expect(browser).toBeVisible()
    await expect(page.getByTestId('explorer-facet-LogAttributes.username')).toHaveCount(0)
    await expect(page.getByTestId('explorer-facet-ServiceName')).toHaveCount(0)

    assertNoErrors(errors)
})

test('hiding the facets panel lasts over a reload', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer)

    await expect(page.getByTestId('explorer-facets')).toBeVisible({ timeout: 30_000 })
    const toggle = page.getByTestId('explorer-facets-toggle')
    await expect(toggle).toHaveAttribute('aria-label', 'Hide facets')
    await toggle.click()
    await expect(page.getByTestId('explorer-facets')).toBeHidden()
    const show = page.getByRole('button', { name: 'Show facets' })
    await expect(show).toBeVisible()

    await page.reload()
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('explorer-facets')).toBeHidden()

    await show.click()
    await expect(
        page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value').first(),
    ).toBeVisible({
        timeout: 30_000,
    })

    assertNoErrors(errors)
})

test('a failed query hides the rows and the facets of the run before it', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer)

    const results = page.getByTestId('explorer-results')
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('explorer-facets')).toBeVisible()

    await page.goto(`${explorer}&query=${encodeURIComponent('no_such_column = 1')}`)
    await page.getByTestId('explorer-execute').click()
    await expect(results).toBeHidden({ timeout: 30_000 })
    await expect(page.getByTestId('explorer-facets')).toBeHidden()

    await page.goto(explorer)
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('explorer-facets')).toBeVisible()

    assertNoErrors(errors)
})

test('a column with many values loads more of them, and its search asks the server', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const sixHours = 6 * 3_600_000
    const asked: Record<string, unknown>[] = []
    page.on('request', (request) => {
        const body = /\/ui\/v1\/sources\/[^/]+\/facets$/.test(request.url()) ? request.postDataJSON() : null
        if (body?.facet_columns) {
            asked.push(body)
        }
    })
    await page.goto(`${url}/explore/logs/${source}?from=${Number(fromMs) - sixHours}&to=${Number(toMs) + sixHours}`)

    const facet = page.getByTestId('explorer-facet-TraceId')
    const values = facet.getByTestId('explorer-facet-value')
    const other = page.getByTestId('explorer-facet-TraceId-other')
    const more = page.getByTestId('explorer-facet-TraceId-more')
    const search = page.getByTestId('explorer-facet-TraceId-search').locator('input')
    const list = page.getByTestId('explorer-facet-TraceId-values')
    const left = async () => counts([(await other.textContent())!.split('/').pop()!])[0]
    await expect(values).toHaveCount(100, { timeout: 30_000 })
    const first = await left()
    const names = await values.getByTestId('explorer-facet-label').allTextContents()

    await search.fill('47')
    await expect.poll(() => asked.length).toBe(1)
    expect(asked[0]).toMatchObject({ facet_columns: ['TraceId'], facet_search: '47', facet_limit: 100 })
    await expect(values).toHaveCount(100, { timeout: 30_000 })
    for (const name of await values.getByTestId('explorer-facet-label').allTextContents()) {
        expect(name).toContain('47')
    }
    await more.click()
    await expect(other, 'every match is loaded').toHaveCount(0, { timeout: 30_000 })
    await expect(more).toHaveCount(0)
    expect(asked[1]).toMatchObject({ facet_search: '47', facet_limit: 1000 })
    await search.fill('')
    await expect(values).toHaveCount(100)

    await more.click()
    await expect.poll(left, { timeout: 30_000 }).toBeLessThan(first)
    expect(asked[2]).toMatchObject({ facet_columns: ['TraceId'], facet_limit: 1000 })
    expect((await values.getByTestId('explorer-facet-label').allTextContents()).slice(0, names.length)).toEqual(names)
    const drawn = await values.count()
    expect(drawn, 'not all thousand at once').toBeLessThan(1000)
    await list.evaluate((element) => element.scrollTo(0, element.scrollHeight))
    await expect.poll(() => values.count()).toBeGreaterThan(drawn)

    await list.evaluate((element) => element.scrollTo(0, 0))
    await values.first().getByTestId('explorer-facet-check').click()
    await expect.poll(() => asked.length, { timeout: 30_000 }).toBe(4)
    expect(asked[3].narrow_query).toContain('TraceId')
    expect(asked[3]).toMatchObject({ facet_limit: 1000 })
    await expect(other).toContainText('/', { timeout: 30_000 })
    expect(await values.first().getByTestId('explorer-facet-label').textContent()).toBe(names[0])
    await values.first().getByTestId('explorer-facet-check').click()
    await expect(other).not.toContainText('/')

    await more.click()
    await expect(other, 'every value is loaded').toHaveCount(0, { timeout: 30_000 })
    await expect(more).toHaveCount(0)
    expect(asked).toHaveLength(5)
    await search.fill('4742')
    await expect(values).toHaveCount(1)
    await page.waitForTimeout(600)
    expect(asked, 'with every value loaded the search stays in the browser').toHaveLength(5)

    assertNoErrors(errors)
})
