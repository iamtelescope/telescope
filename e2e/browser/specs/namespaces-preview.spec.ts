import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * «Show namespaces» in the form of a Kubernetes source: what the settings on
 * the screen keep, before they are saved. The clusters of this source are under
 * .invalid, so a real question gets an error for each context; the answer with
 * namespaces is made here. Nothing is saved.
 */
const url = process.env.TELESCOPE_URL!
const source = 'k8s-data-pipeline'

async function openForm(page: Page) {
    await login(page)
    await page.goto(`${url}/sources/${source}/edit`)
    await expect(page.getByTestId('source-show-namespaces')).toBeVisible()
}

test('a context that gives no answer says why in its row', async ({ page }) => {
    const errors = watchForErrors(page)
    await openForm(page)
    await page.getByTestId('source-show-namespaces').click()

    await expect(page.getByTestId('namespaces-count')).toHaveText('Namespaces: 0 in 0 of 3 contexts', {
        timeout: 40_000,
    })
    await expect(page.getByTestId('namespaces-partial')).toContainText('3 contexts gave no answer')
    const row = page.getByTestId('namespaces-table').getByRole('row').filter({ hasText: 'staging-eu-west-1' })
    await expect(row).toContainText(/could not be reached|no answer/)
    await expect(row, 'the address of the cluster is not for the reader').not.toContainText('.invalid')

    assertNoErrors(errors)
})

test('the namespaces of the settings on the screen, searched, and marked old after an edit', async ({ page }) => {
    const errors = watchForErrors(page)
    await openForm(page)
    let asked: { connection: string; data: { namespace: string } } | undefined
    await page.route('**/ui/v1/services/preview-namespaces/kubernetes', (route) => {
        asked = route.request().postDataJSON()
        return route.fulfill({
            json: {
                result: true,
                errors: [],
                messages: [],
                validation: { result: true, fields: {}, non_field: [] },
                data: {
                    contexts: [
                        { context: 'prod-eu-west-1', namespaces: ['checkout', 'payments'] },
                        { context: 'prod-us-east-1', namespaces: ['payments'] },
                        { context: 'staging-eu-west-1', namespaces: [], error: 'forbidden' },
                    ],
                },
            },
        })
    })
    const editor = page.locator('.flyql-editor textarea').first()
    await editor.fill('metadata.name = "payments" or metadata.name = "checkout"')
    await page.getByTestId('source-show-namespaces').click()

    await expect(page.getByTestId('namespaces-count')).toHaveText('Namespaces: 3 in 2 of 3 contexts')
    expect(asked?.data.namespace, 'the unsaved value is asked about').toBe(
        'metadata.name = "payments" or metadata.name = "checkout"',
    )
    await expect(page.getByTestId('namespaces-partial')).toContainText('1 context gave no answer')

    const rows = page.getByTestId('namespaces-table').getByRole('row')
    await page.getByTestId('namespaces-search').locator('input').fill('checkout')
    await expect(rows).toHaveCount(2)
    await expect(rows.nth(1)).toContainText('prod-eu-west-1')

    await expect(page.getByTestId('namespaces-old')).toHaveCount(0)
    await editor.fill('metadata.name = "payments"')
    await expect(page.getByTestId('namespaces-old')).toBeVisible()
    await page.getByTestId('source-show-namespaces').click()
    await expect(page.getByTestId('namespaces-old')).toHaveCount(0)

    assertNoErrors(errors)
})
