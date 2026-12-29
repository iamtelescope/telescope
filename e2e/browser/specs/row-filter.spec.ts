import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * A source with a row filter in the explorer: only its rows are there, nothing
 * on the page says that a condition was added, and the SQL of the diagnostics
 * does show it. On a copy of the seeded source, made and deleted here.
 */
const url = process.env.TELESCOPE_URL!
const seededSource = process.env.TELESCOPE_SOURCE!
const from = Number(process.env.TELESCOPE_FROM_MS!)
const to = Number(process.env.TELESCOPE_TO_MS!)
const source = `rowf${Date.now().toString(36)}`
const service = 'nginx'
const filter = `ServiceName = '${service}' OR ServiceName = 'no-such-service'`

async function apiFor(page: Page) {
    const csrf = (await page.context().cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    return async (method: string, path: string, data?: unknown): Promise<any> => {
        const response = await page.context().request.fetch(`${url}${path}`, {
            method,
            data,
            headers: { 'X-CSRFToken': csrf, 'Content-Type': 'application/json' },
        })
        const body = await response.json()
        expect(body.result, `${method} ${path}: ${JSON.stringify(body.errors)}`).toBe(true)
        expect(body.validation?.result ?? true, `${method} ${path}: ${JSON.stringify(body.validation)}`).toBe(true)
        return body.data
    }
}

test('the explorer has only the rows of the row filter, and only the diagnostics show it', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const api = await apiFor(page)
    const s = await api('GET', `/ui/v1/sources/${seededSource}`)
    const count = async (slug: string, query: string) =>
        (await api('POST', `/ui/v1/sources/${slug}/graph-data`, { from, to, group_by: '', context_columns: {}, query }))
            .total
    await api('POST', '/ui/v1/sources', {
        kind: s.kind,
        slug: source,
        name: source,
        description: 'a copy',
        time_column: s.time_column,
        date_column: s.date_column,
        severity_column: s.severity_column,
        severity_rules: s.severity_rules,
        default_chosen_columns: ['ServiceName', 'Body'],
        execute_query_on_open: false,
        columns: s.columns,
        connection: s.connection.slug,
        data: { ...s.data, row_filter: filter },
    })
    try {
        const total = await count(seededSource, `ServiceName = '${service}'`)
        expect(total).toBeGreaterThan(0)
        expect(await count(seededSource, '')).toBeGreaterThan(total)
        expect(await count(source, '')).toBe(total)

        await page.goto(`${url}/explore/logs/${source}?from=${from}&to=${to}`)
        await page.getByTestId('explorer-execute').click()
        const rows = page.locator('[data-qa^="table-row-"]')
        await expect(rows.first()).toBeVisible()
        for (const text of await rows.allTextContents()) {
            expect(text).toContain(service)
        }
        await expect(page.getByText(/row filter/i)).toHaveCount(0)
        await expect(page.getByText('no-such-service')).toHaveCount(0)

        await page.getByTestId('logs-diagnostics').click()
        const sql = page.getByTestId('query-diagnostics-panel').getByTestId('diagnosed-query-sql').first()
        await expect(sql).toContainText('no-such-service')
    } finally {
        await api('DELETE', `/ui/v1/sources/${source}`)
    }

    assertNoErrors(errors)
})
