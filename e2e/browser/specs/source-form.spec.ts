import { expect, test, type Locator } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The form of a source says what is wrong: on the step where it is, and, when
 * only the server knows, above the step the refused save opens. The seeded
 * source is shared by the other specs, so it is never saved here; the severity
 * rules are saved on a Docker source with a run-unique name, made and deleted
 * by its test together with its connection. Nothing dials that connection.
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

test('a column opens from any place of its header', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}/edit`)
    await expect(page.getByTestId('source-table')).toBeVisible()
    await page.getByTestId('source-wizard-next').click()

    const form = page.getByTestId('source-wizard')
    const card = (name: string): Locator =>
        form.locator('.g-card', { has: page.getByRole('button', { name: `Remove ${name}`, exact: true }) }).last()
    const json = form.getByTestId('source-column-json-LogAttributes')
    const box = (await card('LogAttributes').boundingBox())!

    await page.mouse.click(box.x + 4, box.y + 4)
    await expect(json, 'the corner of the card').toBeVisible()
    await page.mouse.click(box.x + box.width / 2, box.y + 3)
    await expect(json, 'the top edge closes it').toBeHidden()

    const remove = form.getByRole('button', { name: 'Remove LogAttributes', exact: true })
    await remove.click()
    await expect(remove, 'the button in the header is still its own').toHaveCount(0)

    assertNoErrors(errors)
})

test('the icons of a closed column change its settings, and the search narrows the list', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}/edit`)
    await expect(page.getByTestId('source-table')).toBeVisible()
    await page.getByTestId('source-wizard-next').click()

    const form = page.getByTestId('source-wizard')
    const toggle = (flag: string, name: string) => form.getByTestId(`source-column-toggle-${flag}-${name}`)
    const json = form.getByTestId('source-column-json-SeverityText')

    const suggest = toggle('suggest', 'SeverityText')
    const was = await suggest.getAttribute('aria-pressed')
    await suggest.hover()
    await expect(page.getByRole('tooltip')).toHaveText(`Suggest: ${was === 'true' ? 'on' : 'off'}`)
    await suggest.click()
    await expect(suggest).toHaveAttribute('aria-pressed', was === 'true' ? 'false' : 'true')
    await expect(json, 'the card stays closed').toHaveCount(0)

    await expect(toggle('facet', 'SeverityText')).toBeVisible()
    await expect(toggle('facet', 'Timestamp'), 'the time column cannot be a facet').toHaveCount(0)
    const place = async (flag: string, name: string) => (await toggle(flag, name).boundingBox())!.x
    expect(await place('group_by', 'Timestamp'), 'an absent icon leaves its place').toBe(
        await place('group_by', 'SeverityText'),
    )
    await toggle('jsonstring', 'SeverityText').click()
    await expect(toggle('facet', 'SeverityText'), 'JSON cannot be a facet').toHaveCount(0)
    await toggle('jsonstring', 'SeverityText').click()

    const cards = form.getByTestId('source-column')
    const all = await cards.count()
    const search = page.getByTestId('source-columns-search').locator('input')
    await search.fill('severityt')
    await expect(cards).toHaveCount(1)
    await cards.getByRole('button', { name: /^SeverityText\b/ }).click()
    await expect(json).toBeVisible()
    await cards.getByLabel(/^Name/).fill('Level')
    await expect(cards, 'a column renamed under the search stays').toHaveCount(1)
    await expect(cards.getByLabel(/^Name/)).toBeFocused()
    await search.fill('no such column')
    await expect(page.getByTestId('source-columns-no-match')).toBeVisible()
    await search.fill('')
    await expect(cards).toHaveCount(all)

    assertNoErrors(errors)
})

test('an open column stays open when the one above it is removed', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}/edit`)
    await expect(page.getByTestId('source-table')).toBeVisible()
    await page.getByTestId('source-wizard-next').click()

    const form = page.getByTestId('source-wizard')
    await form.getByRole('button', { name: /^SeverityText\b/ }).click()
    const json = form.getByTestId('source-column-json-SeverityText')
    await expect(json).toBeVisible()
    await form
        .getByRole('button', { name: /^Remove / })
        .first()
        .click()
    await expect(json).toBeVisible()
    await expect(form.locator('[data-qa^="source-column-json-"]')).toHaveCount(1)

    assertNoErrors(errors)
})

test('the default severity mappings fill only what is missing, and are saved', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    const slug = `sev${Date.now().toString(36)}`
    const csrf = (await page.context().cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    const api = async (method: string, path: string, data?: unknown) => {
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

    // Cleans up without a check: a failure here must not hide the one of the test.
    const drop = (path: string) =>
        page
            .context()
            .request.delete(`${url}${path}`, { headers: { 'X-CSRFToken': csrf } })
            .catch(() => undefined)

    await api('POST', '/ui/v1/connections', {
        kind: 'docker',
        slug,
        name: slug,
        description: 'source-form spec',
        data: { address: 'tcp://source-form.invalid:2375' },
        secrets: {},
    })
    try {
        const schema: { name: string }[] = await api('POST', '/ui/v1/services/get-source-schema/docker', {
            connection: slug,
        })
        await api('POST', '/ui/v1/sources', {
            kind: 'docker',
            type: 'logs',
            scope: [],
            slug,
            name: slug,
            description: 'source-form spec',
            time_column: 'time',
            date_column: '',
            severity_column: '',
            severity_rules: { extract: [], remap: [{ pattern: 'debug', value: 'TRACE', case_insensitive: true }] },
            default_chosen_columns: ['body'],
            execute_query_on_open: false,
            columns: Object.fromEntries(schema.map(({ name, ...rest }) => [name, rest])),
            connection: slug,
            data: {},
        })

        await page.goto(`${url}/sources/${slug}/edit`)
        await page.getByTestId('source-wizard-next').click()
        await page.getByTestId('source-wizard-next').click()

        const rules = page.getByTestId('severity-remap-rule')
        await expect(rules).toHaveCount(1)
        await expect(page.getByTestId('severity-remap-no-extract')).toBeVisible()
        await page.getByTestId('severity-remap-defaults').click()
        await expect(rules, 'debug has a mapping of its own').toHaveCount(7)
        await expect(page.getByTestId('severity-remap-defaults'), 'nothing is missing').toBeDisabled()

        await page.getByTestId('source-wizard-next').click()
        await page.getByTestId('source-wizard-next').click()
        await page.getByTestId('source-wizard-submit').click()
        await expect(page).toHaveURL(new RegExp(`/sources/${slug}$`))

        const { remap } = (await api('GET', `/ui/v1/sources/${slug}`)).severity_rules
        expect(remap).toHaveLength(7)
        expect(remap[0], 'the mapping that was there stays, and stays first').toMatchObject({
            pattern: 'debug',
            value: 'TRACE',
        })
        expect(remap.filter((rule: { pattern: string }) => rule.pattern === 'debug')).toHaveLength(1)
    } finally {
        await drop(`/ui/v1/sources/${slug}`)
        await drop(`/ui/v1/connections/${slug}`)
    }

    assertNoErrors(errors)
})

test('a row filter that the database does not accept is refused on its field', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}/edit`)
    await expect(page.getByTestId('source-table')).toBeVisible()
    await page.getByTestId('source-wizard-next').click()
    await page.getByTestId('source-wizard-next').click()

    const field = page.getByTestId('source-row-filter')
    await field.locator('textarea').fill('NoSuchColumn = 1')
    await page.getByTestId('source-wizard-next').click()
    await page.getByTestId('source-wizard-next').click()
    await expect(page.getByText('NoSuchColumn = 1'), 'the review shows it').toBeVisible()
    await page.getByTestId('source-wizard-submit').click()

    await expect(field, 'the step that owns the field, with what ClickHouse said').toContainText(/NoSuchColumn/)
    await expect(field.locator('textarea')).toHaveValue('NoSuchColumn = 1')
    await expect(page).toHaveURL(/\/edit$/)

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
