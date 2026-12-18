import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!
const expectedRows = Number(process.env.TELESCOPE_ROWS)
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!

const explorer = `${url}/explore/logs/${source}?from=${fromMs}&to=${toMs}`

/** The first values are of the rows on the page alone: the counts of the range replace them. */
async function rangeCounted(page: Page) {
    await expect(page.getByTestId('explorer-facets-of-rows')).toHaveCount(0, { timeout: 30_000 })
    await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
}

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
    await rangeCounted(page)

    const all = await values.count()
    expect(all).toBeGreaterThan(1)
    const shown = counts(await values.getByTestId('explorer-facet-count').allTextContents())
    expect(shown.reduce((a, b) => a + b, 0)).toBeLessThanOrEqual(expectedRows)
    expect([...shown].sort((a, b) => b - a)).toEqual(shown)

    const names = await values.getByTestId('explorer-facet-label').allTextContents()

    // A selection asks the server for nothing: the counts are read again on Execute.
    let asked = 0
    page.on('request', (request) => {
        if (/\/ui\/v1\/sources\/[^/]+\/facets$/.test(request.url())) {
            asked += 1
        }
    })
    const first = values.first()
    const value = (await first.getByTestId('explorer-facet-label').textContent())!.trim()
    await first.getByTestId('explorer-facet-check').click()
    const labels = page.getByTestId('explorer-selected-facet')
    await expect(labels).toHaveCount(1)
    const narrowedCounts = values.getByTestId('explorer-facet-narrowed')
    const expected = [shown[0], ...shown.slice(1).map(() => 0)]
    await first.getByTestId('explorer-facet-check').click()
    await expect(labels).toHaveCount(0)
    await first.getByTestId('explorer-facet-check').click()
    await expect(labels).toHaveCount(1)
    await page.waitForTimeout(1000)
    expect(asked, 'no count without Execute').toBe(0)
    await expect(narrowedCounts).toHaveCount(0)
    expect(counts(await values.getByTestId('explorer-facet-count').allTextContents())).toEqual(shown)
    await expect(page).not.toHaveURL(/facets=/)
    const execute = page.getByTestId('explorer-execute')
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()

    await expect(page).toHaveURL(/facets=/)
    await expect(page).not.toHaveURL(/query=/)
    await expect(labels).toHaveCount(1)
    await expect(labels.first()).toContainText(`SeverityText = "${value}"`)
    await expect(first).toHaveAttribute('data-state', 'included')
    await expect(narrowedCounts, 'one count, under the selection').toHaveCount(all, { timeout: 30_000 })
    expect(asked).toBe(1)
    expect(counts(await values.getByTestId('explorer-facet-count').allTextContents())).toEqual(shown)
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

test('a relative range is counted in parts, back to its start', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const answer = () => page.waitForResponse((response) => response.url().endsWith('/facets'))
    // One request: the server counts the range in parts, from the rows on screen back to its start.
    const first = answer()
    await page.goto(`${url}/explore/logs/${source}?from=now-3650d&to=now`)

    const values = page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value')
    await expect(values.first()).toBeVisible({ timeout: 30_000 })
    await rangeCounted(page)
    await expect(page.getByTestId('explorer-facets-span'), 'and it reached the start').toHaveCount(0)
    const sent = (await first).request().postDataJSON()
    expect(sent.facet_windows).toBe(true)
    const counted = (await (await first).json()).data
    expect(counted.windows.length).toBeGreaterThan(0)
    expect(counted.windows[0].to).toBe(sent.to)
    counted.windows
        .slice(1)
        .forEach((part: { to: number }, i: number) =>
            expect(part.to, 'no gap between the parts').toBe(counted.windows[i].from),
        )
    expect(counted.from, 'the start of the range').toBe(sent.from)
    expect(sent.to - sent.from).toBeGreaterThan(3649 * 24 * 3_600_000)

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
    await rangeCounted(page)
    const keyCount = page.getByTestId('explorer-facet-LogAttributes-total')
    expect(Number(await keyCount.textContent()), 'the header says how many keys there are').toBe(
        await keys.locator('> section').count(),
    )
    await expect(page.getByTestId('explorer-facet-SeverityText-total'), 'and a column, how many values').toHaveText(
        String(await page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value').count()),
    )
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
    const labels = page.getByTestId('explorer-selected-facet')
    await expect(labels.first()).toContainText(`LogAttributes.browser = "${value}"`)
    expect((await labels.first().boundingBox())!.width, 'a chip keeps its width').toBeLessThanOrEqual(360)
    await labels.first().hover()
    await expect(page.getByRole('tooltip'), 'the whole condition is in the tooltip').toContainText(
        `LogAttributes.browser = "${value}"`,
    )
    await page.mouse.move(0, 0)

    const execute = page.getByTestId('explorer-execute')
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()
    await expect(page).toHaveURL(/facets=/)
    await expect(values.getByTestId('explorer-facet-narrowed')).toHaveCount(all, { timeout: 30_000 })
    expect(counts(await values.getByTestId('explorer-facet-narrowed').allTextContents())).toEqual([
        shown[0],
        ...shown.slice(1).map(() => 0),
    ])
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
    await rangeCounted(page)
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
    // The first list is the sum of the parts that the server counted, each with its
    // own top values; this one is one count over the range, so its order is the true one.
    const loaded = await values.getByTestId('explorer-facet-label').allTextContents()
    expect(loaded.length).toBeGreaterThanOrEqual(names.length)
    const drawn = await values.count()
    expect(drawn, 'not all thousand at once').toBeLessThan(1000)
    await list.evaluate((element) => element.scrollTo(0, element.scrollHeight))
    await expect.poll(() => values.count()).toBeGreaterThan(drawn)

    await list.evaluate((element) => element.scrollTo(0, 0))
    const execute = page.getByTestId('explorer-execute')
    await values.first().getByTestId('explorer-facet-check').click()
    await page.waitForTimeout(1000)
    expect(asked, 'a selection asks for nothing before Execute').toHaveLength(3)
    await execute.click()
    // The count of the run is under the selection: no request of the column alone.
    await expect(other).toContainText('/', { timeout: 30_000 })
    expect(asked).toHaveLength(3)
    await page.getByTestId('explorer-selected-facet').first().getByRole('button').click()
    await expect(execute, 'not Cancel').toHaveText('Execute')
    await execute.click()
    await rangeCounted(page)
    await expect(other).not.toContainText('/', { timeout: 30_000 })

    const again = await left()
    await more.click()
    await expect.poll(left, { timeout: 30_000 }).toBeLessThan(again)
    await more.click()
    await expect(other, 'every value is loaded').toHaveCount(0, { timeout: 30_000 })
    await expect(more).toHaveCount(0)
    const sent = asked.length
    await search.fill('4742')
    await expect(values).toHaveCount(1)
    await page.waitForTimeout(600)
    expect(asked, 'with every value loaded the search stays in the browser').toHaveLength(sent)

    assertNoErrors(errors)
})

test('the search of a facet takes a pattern when the panel is set to it', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const sixHours = 6 * 3_600_000
    const asked: Record<string, unknown>[] = []
    page.on('request', (request) => {
        const body = /\/ui\/v1\/sources\/[^/]+\/facets$/.test(request.url()) ? request.postDataJSON() : null
        if (body?.facet_search) {
            asked.push(body)
        }
    })
    const wide = `${url}/explore/logs/${source}?from=${Number(fromMs) - sixHours}&to=${Number(toMs) + sixHours}`
    await page.goto(wide)

    const values = page.getByTestId('explorer-facet-TraceId').getByTestId('explorer-facet-value')
    const search = page.getByTestId('explorer-facet-TraceId-search').locator('input')
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await rangeCounted(page)
    await expect(values).toHaveCount(100, { timeout: 30_000 })

    await page.getByTestId('explorer-facets-settings').click()
    await page.getByTestId('explorer-facets-search-mode').locator('input[value="like"]').click()
    await page.keyboard.press('Escape')
    await expect(search).toHaveAttribute('placeholder', /like/)

    await search.fill('%47%')
    await expect.poll(() => asked.length).toBe(1)
    expect(asked[0]).toMatchObject({ facet_columns: ['TraceId'], facet_search: '%47%', facet_search_mode: 'like' })
    await expect(values).toHaveCount(100, { timeout: 30_000 })
    for (const name of await values.getByTestId('explorer-facet-label').allTextContents()) {
        expect(name).toContain('47')
    }
    const whole = (await values.first().getByTestId('explorer-facet-label').textContent())!.trim()

    await search.fill('4747474747')
    await expect(values, 'a pattern is for the whole value').toHaveCount(0, { timeout: 30_000 })
    await search.fill(whole.toUpperCase())
    await expect(values).toHaveCount(1, { timeout: 30_000 })
    await expect(values.first().getByTestId('explorer-facet-label')).toHaveText(whole)

    // The mode is kept in the browser, for the source.
    await page.goto(wide)
    await expect(page.getByTestId('explorer-table')).toBeVisible({ timeout: 30_000 })
    await rangeCounted(page)
    await expect(search).toHaveAttribute('placeholder', /like/)
    await page.getByTestId('explorer-facets-settings').click()
    await page.getByTestId('explorer-facets-search-mode').locator('input[value="contains"]').click()
    await page.keyboard.press('Escape')
    await expect(search).toHaveAttribute('placeholder', 'Search TraceId')

    assertNoErrors(errors)
})

test('the top row closes all the facets, and a Map column closes its keys', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(explorer)

    const values = page.getByTestId('explorer-facet-SeverityText').getByTestId('explorer-facet-value')
    const browser = page.getByTestId('explorer-facet-LogAttributes.browser')
    await expect(values.first()).toBeVisible({ timeout: 30_000 })
    await rangeCounted(page)

    const username = page.getByTestId('explorer-facet-LogAttributes.username')
    const closeKeys = page.getByTestId('explorer-facet-LogAttributes-close-keys')
    await browser.getByRole('button', { name: 'browser' }).click()
    await expect(browser.getByTestId('explorer-facet-value').first()).toBeVisible()
    await expect(closeKeys, 'one open key has its own arrow').toHaveCount(0)
    await username.getByRole('button', { name: 'username' }).click()
    await expect(username.getByTestId('explorer-facet-value').first()).toBeVisible()
    await closeKeys.click()
    await expect(browser.getByTestId('explorer-facet-value').first()).toBeHidden()
    await expect(username.getByTestId('explorer-facet-value').first()).toBeHidden()
    await expect(browser, 'the column itself stays open').toBeVisible()
    await expect(closeKeys).toHaveCount(0)
    await expect(values.first(), 'the other facets too').toBeVisible()

    await page.getByTestId('explorer-facets-close-all').click()
    await expect(values.first()).toBeHidden()
    await expect(browser).toBeHidden()

    assertNoErrors(errors)
})
