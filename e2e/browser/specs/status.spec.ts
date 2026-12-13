import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The Status tab of a source and of its connection, as the admin sees it.
 *
 * The numbers are checked by the query_source task, against ClickHouse itself.
 * This spec checks what only a browser can: the tab is there, each group of
 * facts is drawn, a block that ClickHouse refused says why and does not take
 * the page down, and Refresh asks again.
 */
const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!

test('the Status tab of a source and of its connection', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/sources/${source}?tab=status`)
    await expect(page.getByTestId('status-queries')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('status-running')).toHaveText(/^\d+$/)
    await expect(page.getByTestId('status-alive')).toContainText('Reachable')
    await expect(page.getByTestId('status-pool')).toContainText('Replica')
    await expect(page.getByTestId('status-block-server')).toContainText('Version')
    await expect(page.getByTestId('status-block-limits')).toContainText('Longest query')
    await expect(page.getByTestId('status-block-table')).toContainText('Sorting key')
    // The history of the last hour, from the query log of ClickHouse: four
    // charts, each one an SVG that holds the line of a series.
    await expect(page.getByTestId('status-block-history-queries')).toContainText('Queries per minute')
    for (const chart of ['queries', 'duration', 'read', 'memory']) {
        await expect(page.getByTestId(`status-chart-${chart}`).locator('svg path').first()).toBeAttached()
    }

    const asked = page.waitForResponse((response) => response.url().endsWith(`/ui/v1/sources/${source}/status`))
    await page.getByTestId('status-refresh').click()
    expect((await asked).ok()).toBe(true)
    await expect(page.getByTestId('status-block-server')).toContainText('Version')

    // The connection of the source: the same page without the table.
    await page.getByRole('tab', { name: 'Overview' }).click()
    await page.locator('a[href^="/connections/"]').first().click()
    await page.getByRole('tab', { name: 'Status' }).click()
    await expect(page).toHaveURL(/tab=status/)
    await expect(page.getByTestId('status-queries')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByTestId('status-block-server')).toContainText('Version')
    await expect(page.getByTestId('status-block-table')).toHaveCount(0)

    assertNoErrors(errors)
})
