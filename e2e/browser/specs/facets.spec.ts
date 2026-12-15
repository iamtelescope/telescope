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

test('a checked value narrows the rows and leaves the facet counts as they are', async ({ page }) => {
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

    const first = values.first()
    const value = (await first.getByTestId('explorer-facet-label').textContent())!.trim()
    await first.getByTestId('explorer-facet-check').click()
    const labels = page.getByTestId('explorer-selected-facet')
    await expect(labels).toHaveCount(1)
    await expect(page).not.toHaveURL(/facets=/)
    const execute = page.getByTestId('explorer-execute')
    await execute.click()

    await expect(page).toHaveURL(/facets=/)
    await expect(page).not.toHaveURL(/query=/)
    await expect(labels).toHaveCount(1)
    await expect(labels.first()).toContainText(`SeverityText = "${value}"`)
    await expect(first).toHaveAttribute('data-state', 'included')
    await expect(values).toHaveCount(all)
    expect(counts(await values.getByTestId('explorer-facet-count').allTextContents())).toEqual(shown)

    const second = values.nth(1)
    const other = (await second.getByTestId('explorer-facet-label').textContent())!.trim()
    await second.hover()
    await second.getByRole('button', { name: 'Exclude', exact: true }).click()
    await expect(labels).toHaveCount(2)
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
    await execute.click()
    await expect(page).toHaveURL(/query=SeverityText/)
    await expect(page).not.toHaveURL(/facets=/)

    await page.getByTestId('explorer-facets-search').locator('input').fill('nothing like this')
    await expect(severity).toBeHidden()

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
