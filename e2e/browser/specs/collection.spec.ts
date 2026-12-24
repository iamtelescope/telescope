import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * What the collector of a Kubernetes source holds, on the page of the source.
 *
 * create_demo_sources fills the metadata tables of this source and takes the
 * lease of its collector, so the numbers stand still and no cluster is asked.
 * The spec only reads them. What a healthy collector never shows, a failed
 * context with its counters, is an answer made here.
 */
const url = process.env.TELESCOPE_URL!
const clickhouse = process.env.TELESCOPE_SOURCE!
const source = 'k8s-data-pipeline'

test('the Status tab lists each context and names the process that collects', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}?tab=status`)

    await expect(page.getByTestId('collection-lease-owner')).toHaveText('docs-fixture')
    const rows = page.getByTestId('collection-contexts').getByRole('row')
    await expect(rows).toHaveCount(4)
    const cells = (name: string) => rows.filter({ hasText: name }).getByRole('cell')
    await expect(cells('prod-eu-west-1').nth(1)).toHaveText('Ready')
    await expect(cells('prod-eu-west-1').nth(3)).toHaveText('5')
    await expect(cells('prod-eu-west-1').nth(4)).toHaveText('21')
    await expect(cells('prod-eu-west-1').nth(5)).toHaveText('32')
    await expect(cells('staging-eu-west-1').nth(4)).toHaveText('10')

    assertNoErrors(errors)
})

test('the Collected tab pages, filters and orders the pods', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}`)
    await page.getByRole('tab', { name: 'Collected' }).click()
    await expect(page).toHaveURL(/tab=collected/)

    const table = page.getByTestId('collected-pods')
    const rows = table.getByRole('row')
    await expect(rows.nth(1)).toContainText('prod-eu-west-1')
    await expect(rows.nth(1)).toContainText('cart')
    await table.getByText('Context', { exact: true }).click()
    await expect(rows.nth(1), 'the server orders the rows').toContainText('staging-eu-west-1')

    const filter = page.getByTestId('collected-pods-filter').locator('input')
    await filter.fill('payments-redis')
    await expect(rows).toHaveCount(4)
    await expect(rows.nth(1)).toContainText('StatefulSet payments-redis')

    await page.getByRole('tab', { name: 'Collector', exact: true }).click()
    await page.getByRole('tab', { name: 'Collected' }).click()
    await expect(filter, 'the tab keeps its filter').toHaveValue('payments-redis')
    await expect(rows).toHaveCount(4)

    await filter.fill('no-such-pod')
    await expect(page.getByText('No pods match the filter')).toBeVisible()

    assertNoErrors(errors)
})

test('a failed context says why, and its failures are counted', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const context = (name: string, more: object) => ({
        context: name,
        state: 'ready',
        synced_at: '2026-01-02T03:04:05Z',
        namespaces: 1,
        pods: 1234,
        containers: 1,
        watch_failures: 0,
        write_failures: 0,
        last_event_at: '2026-01-02T03:04:05Z',
        ...more,
    })
    await page.route(`**/ui/v1/sources/${source}/collection`, (route) =>
        route.fulfill({
            json: {
                result: true,
                errors: [],
                messages: [],
                data: {
                    collector: 'running',
                    lease: null,
                    contexts: [
                        context('calm', {}),
                        context('lost', {
                            state: 'degraded',
                            error: 'watch closed: too many requests',
                            watch_failures: 7,
                            write_failures: 2,
                        }),
                        context('waits', { state: 'pending', synced_at: null, last_event_at: null }),
                    ],
                },
            },
        }),
    )
    await page.goto(`${url}/sources/${source}?tab=status`)
    const status = page.getByTestId('collection-contexts').getByRole('row')
    await expect(status.filter({ hasText: 'calm' })).toContainText('1,234')
    await expect(status.filter({ hasText: 'lost' })).toContainText('Degraded')
    await expect(status.filter({ hasText: 'lost' })).toContainText('too many requests')
    await expect(status.filter({ hasText: 'waits' })).toContainText('Pending')

    await page.getByRole('tab', { name: 'Collector', exact: true }).click()
    const counters = page.getByTestId('collector-counters').getByRole('row')
    await expect(counters.filter({ hasText: 'lost' }).getByRole('cell').nth(1)).toHaveText('7')
    await expect(counters.filter({ hasText: 'lost' }).getByRole('cell').nth(2)).toHaveText('2')
    await expect(counters.filter({ hasText: 'waits' }).getByRole('cell').nth(1)).toHaveText('—')
    await counters.first().getByText('Watch failures').click()
    await counters.first().getByText('Watch failures').click()
    await expect(counters.nth(1), 'the worst context is one click away').toContainText('lost')

    assertNoErrors(errors)
})

test('Refresh asks for the contexts again, and a failed one keeps what was known', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    let pods = 1
    let fails = false
    await page.route(`**/ui/v1/sources/${source}/collection`, (route) => {
        const contexts = [
            {
                context: 'calm',
                state: 'ready',
                synced_at: '2026-01-02T03:04:05Z',
                namespaces: 1,
                pods,
                containers: 1,
                watch_failures: pods,
                write_failures: 0,
                last_event_at: '2026-01-02T03:04:05Z',
            },
        ]
        return route.fulfill({
            json: fails
                ? { result: false, errors: ['the collector table is locked'], messages: [], data: null }
                : { result: true, errors: [], messages: [], data: { collector: 'running', lease: null, contexts } },
        })
    })
    await page.goto(`${url}/sources/${source}?tab=status`)
    const cell = page.getByTestId('collection-contexts').getByRole('row').nth(1).getByRole('cell').nth(4)
    await expect(cell).toHaveText('1')

    pods = 2
    const counts = page.waitForResponse((response) => response.url().includes('/metadata-status'))
    await page.getByTestId('collection-contexts-refresh').click()
    await expect(cell).toHaveText('2')
    await counts

    fails = true
    await page.getByTestId('collection-contexts-refresh').click()
    await expect(page.getByTestId('collection-contexts-refresh-error')).toContainText('the collector table is locked')
    await expect(cell, 'the last known rows stay').toHaveText('2')

    fails = false
    pods = 3
    await page.getByRole('tab', { name: 'Collector', exact: true }).click()
    await page.getByTestId('collector-counters-refresh').click()
    const failures = page.getByTestId('collector-counters').getByRole('row').nth(1).getByRole('cell').nth(1)
    await expect(failures).toHaveText('3')
    await expect(page.getByTestId('collector-counters-refresh-error')).toHaveCount(0)

    await page.getByRole('tab', { name: 'Collected' }).click()
    await expect(page.getByTestId('collected-pods').getByRole('row').nth(1)).toContainText('prod-eu-west-1')
    const listed = page.waitForResponse((response) => response.url().includes(`/sources/${source}/collected-pods`))
    await page.getByTestId('collected-pods-refresh').click()
    await listed

    assertNoErrors(errors)
})

test('the table of streams in the Scope panel scrolls in its own frame, inside the panel', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.setViewportSize({ width: 1000, height: 700 })
    await page.goto(`${url}/explore/logs/${source}`)
    await page.getByTestId('open-scope').click()
    const table = page.locator('.g-drawer__item table').filter({ hasText: 'Annotations' })
    await expect(table.locator('tbody tr').nth(10)).toBeAttached()
    const frame = await table.evaluate((t) => {
        const f = t.parentElement!
        return {
            bottom: f.getBoundingClientRect().bottom,
            down: f.scrollHeight > f.clientHeight,
            sideways: f.scrollWidth > f.clientWidth,
        }
    })
    expect(frame.down && frame.sideways, 'one frame has both scrolls').toBe(true)
    expect(frame.bottom, 'so the sideways one is in sight').toBeLessThan(700)

    assertNoErrors(errors)
})

test('a source without a collector has neither tab', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${clickhouse}?tab=collected`)
    await expect(page.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByRole('tab', { name: 'Collected' })).toHaveCount(0)
    await expect(page.getByRole('tab', { name: 'Collector', exact: true })).toHaveCount(0)

    assertNoErrors(errors)
})
