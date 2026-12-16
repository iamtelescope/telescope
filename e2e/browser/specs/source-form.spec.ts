import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The form of a source says what is wrong: on the step where it is, and, when
 * only the server knows, above the step the refused save opens. Nothing is
 * saved here: the seeded source is shared by the other specs.
 */
const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!

test('the facet switch is there only for a column that can be a facet', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}/edit`)

    const form = page.getByTestId('source-wizard')
    await expect(form.getByTestId('source-table')).toBeVisible()
    await page.getByTestId('source-wizard-next').click()

    const open = (name: string) =>
        form
            .getByRole('button', { name: new RegExp(`^${name}\\b`) })
            .first()
            .click()
    const facet = (name: string) => form.getByTestId(`source-column-facet-${name}`)
    const json = (name: string) => form.getByTestId(`source-column-json-${name}`)

    await open('Timestamp')
    await expect(json('Timestamp')).toBeVisible()
    await expect(facet('Timestamp'), 'the time column').toHaveCount(0)

    await open('LogAttributes')
    await expect(facet('LogAttributes'), 'a Map can be one').toBeVisible()

    await open('SeverityText')
    await expect(facet('SeverityText').getByRole('switch')).toBeChecked()
    await json('SeverityText').click()
    await expect(facet('SeverityText'), 'JSON cannot be a facet').toHaveCount(0)
    await json('SeverityText').click()
    await expect(facet('SeverityText').getByRole('switch'), 'the flag went with it').not.toBeChecked()

    assertNoErrors(errors)
})

test('a refused save says why, also for a field that the form does not show', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.route(`**/ui/v1/sources/${source}`, async (route) => {
        if (route.request().method() !== 'PATCH') {
            await route.continue()
            return
        }
        const fields = { data: 'data.settings must not set that' }
        await route.fulfill({
            json: {
                result: true,
                data: null,
                errors: [],
                messages: [],
                validation: { result: false, fields, columns: fields, non_field: [] },
            },
        })
    })
    await page.goto(`${url}/sources/${source}/edit`)

    const form = page.getByTestId('source-wizard')
    await expect(form.getByTestId('source-table')).toBeVisible()
    const submit = page.getByTestId('source-wizard-submit')
    for (let step = 0; step < 4; step++) {
        await page.getByTestId('source-wizard-next').click()
    }
    await submit.click()

    await expect(page.getByTestId('source-wizard-rejected')).toContainText('data.settings must not set that')
    await expect(form.getByTestId('source-table'), 'the step that owns the field').toBeVisible()

    assertNoErrors(errors)
})
