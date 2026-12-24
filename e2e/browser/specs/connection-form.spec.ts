import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The form of a connection says what is wrong: on the step where it is, and,
 * when only the server knows, above the step the refused save opens. Nothing
 * is saved here.
 */
const url = process.env.TELESCOPE_URL!

const next = (page: Page) => page.getByTestId('connection-wizard-next')
const name = (page: Page) => page.getByLabel(/^Name\s*\*?$/)

async function openNew(page: Page, kind: string) {
    await login(page)
    await page.goto(`${url}/connections/-/new`)
    await page.getByTestId('connection-kind').click()
    await page.getByRole('option', { name: kind }).click()
}

test('each step is checked before the next one', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/connections/-/new`)
    await next(page).click()
    await expect(page.getByText('Type is required')).toBeVisible()

    await page.getByTestId('connection-kind').click()
    await page.getByRole('option', { name: 'ClickHouse' }).click()
    const host = page.getByLabel(/^Host\s*\*?$/)
    await host.fill('')
    await page.getByLabel(/^Port\s*\*?$/).fill('70000')
    await next(page).click()
    await expect(page.getByText('Host is required')).toBeVisible()
    await expect(page.getByText('Port must be a whole number from 1 to 65535')).toBeVisible()
    await expect(name(page), 'the form does not leave the step').toHaveCount(0)

    await host.fill('form.invalid')
    await expect(page.getByText('Host is required'), 'an edit drops the error of its field').toHaveCount(0)
    await page.getByLabel(/^Port\s*\*?$/).fill('8123')
    await next(page).click()
    await expect(name(page)).toBeVisible()
    await next(page).click()
    await expect(page.getByText('Name is required')).toBeVisible()
    await expect(page.getByTestId('connection-wizard-submit')).toHaveCount(0)

    assertNoErrors(errors)
})

test('a Kubernetes connection without a kubeconfig stops the first step', async ({ page }) => {
    const errors = watchForErrors(page)
    await openNew(page, 'Kubernetes')
    await next(page).click()
    await expect(page.getByText('The kubeconfig content or a path to it is required')).toBeVisible()
    await expect(name(page)).toHaveCount(0)

    assertNoErrors(errors)
})

test('the default kubeconfig path is the first allowed one that is not a mask', async ({ page }) => {
    const errors = watchForErrors(page)
    await page.route('**/ui/v1/config', async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        body.data.kubeconfig = {
            ...body.data.kubeconfig,
            enabled: true,
            allowed_paths: ['/etc/kube/*.yaml', '/etc/kube/main'],
        }
        await route.fulfill({ response, json: body })
    })
    await openNew(page, 'Kubernetes')
    await page.getByRole('radio', { name: 'File on the server' }).check()
    const path = page.getByLabel(/^Kubeconfig path/)
    await expect(path).toHaveValue('')
    await page.getByTestId('kubeconfig-default-path').click()
    await expect(path).toHaveValue('/etc/kube/main')
    await expect(page.getByTestId('kubeconfig-default-path')).toBeDisabled()

    assertNoErrors(errors)
})

test('no button for a default kubeconfig when every allowed path is a mask', async ({ page }) => {
    const errors = watchForErrors(page)
    await page.route('**/ui/v1/config', async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        body.data.kubeconfig = { ...body.data.kubeconfig, enabled: true, allowed_paths: ['/etc/kube/*'] }
        await route.fulfill({ response, json: body })
    })
    await openNew(page, 'Kubernetes')
    await page.getByRole('radio', { name: 'File on the server' }).check()
    await expect(page.getByLabel(/^Kubeconfig path/)).toBeVisible()
    await expect(page.getByTestId('kubeconfig-default-path')).toHaveCount(0)

    assertNoErrors(errors)
})

test('a refused save says why, also for a field that the form does not show', async ({ page }) => {
    const errors = watchForErrors(page)
    await openNew(page, 'ClickHouse')
    await page.route('**/ui/v1/connections', async (route) => {
        if (route.request().method() !== 'POST') {
            await route.continue()
            return
        }
        const fields = { data: 'invalid shape', ca_cert: 'the certificate is wrong' }
        await route.fulfill({
            json: {
                result: true,
                data: null,
                errors: [],
                messages: [],
                validation: { result: false, fields, columns: fields, non_field: ['and one more thing'] },
            },
        })
    })
    await page.getByText('HTTPS', { exact: true }).click()
    await next(page).click()
    await name(page).fill('Refused')
    await next(page).click()
    await page.getByTestId('connection-wizard-submit').click()

    const rejected = page.getByTestId('connection-wizard-rejected')
    await expect(rejected).toContainText('data: invalid shape')
    await expect(rejected).toContainText('the certificate is wrong')
    await expect(rejected).toContainText('and one more thing')
    await expect(page.getByLabel('CA certificate'), 'the error opens the closed TLS panel').toBeVisible()

    assertNoErrors(errors)
})
