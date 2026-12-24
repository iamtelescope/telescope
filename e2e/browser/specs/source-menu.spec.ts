import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The menu beside the name of a source in the explorer: it leads to the pages
 * of that source, and shows only what the reader may open.
 *
 * The admin has all of it on the seeded source. The reader, made here with a
 * run-unique name and turned off after, may only use that source.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!
const reader = `source-menu-reader-${Date.now().toString(36)}`
const readerPassword = 'p@ssword-source-menu-1'

type Api = (method: string, path: string, data?: unknown) => Promise<any>

async function apiFor(context: BrowserContext): Promise<Api> {
    const page = await context.newPage()
    await login(page)
    await page.close()
    const request: APIRequestContext = context.request
    const csrf = (await context.cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    return async (method, path, data) => {
        const response = await request.fetch(`${url}${path}`, {
            method,
            data,
            headers: { 'X-CSRFToken': csrf, 'Content-Type': 'application/json' },
        })
        expect(response.ok(), `${method} ${path}: HTTP ${response.status()}`).toBe(true)
        const body = await response.json()
        expect(body.result, `${method} ${path}: ${JSON.stringify(body.errors)}`).toBe(true)
        expect(body.validation?.result ?? true, `${method} ${path}: ${JSON.stringify(body.validation)}`).toBe(true)
        return body.data
    }
}

async function withApi<T>(browser: Browser, work: (api: Api) => Promise<T>): Promise<T> {
    const context = await browser.newContext()
    try {
        return await work(await apiFor(context))
    } finally {
        await context.close()
    }
}

async function signIn(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
}

test.beforeAll(async ({ browser }) => {
    const code = await withApi(browser, async (api) => {
        const created = await api('POST', '/ui/v1/rbac/users', { username: reader, first_name: '', last_name: '' })
        await api('POST', `/ui/v1/sources/${source}/grant-role`, {
            subject: { kind: 'user', name: reader },
            role: 'tlsc-user',
        })
        return created.invite_code as string
    })

    const context = await browser.newContext()
    try {
        const page = await context.newPage()
        await signIn(page, reader, code)
        await expect(page.getByTestId('set-password-form')).toBeVisible()
        await page.fill('input[name="new_password"]', readerPassword)
        await page.fill('input[name="confirm_password"]', readerPassword)
        await page.getByTestId('set-password-submit').click()
        await expect(page).not.toHaveURL(/\/(login|set-password)/)
    } finally {
        await context.close()
    }
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        await api('POST', `/ui/v1/sources/${source}/revoke-role`, {
            subject: { kind: 'user', name: reader },
            role: 'tlsc-user',
        })
        await api('POST', `/ui/v1/rbac/users/${reader}/set-active`, { is_active: false })
    })
})

for (const { item, path } of [
    { item: 'view', path: '' },
    { item: 'edit', path: '/edit' },
    { item: 'access', path: '\\?tab=access' },
    { item: 'status', path: '\\?tab=status' },
]) {
    test(`the menu of the source opens its page: ${item}`, async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        await page.goto(`${url}/explore/logs/${source}`)
        await page.getByTestId('source-menu').click()
        await page.getByTestId(`source-menu-${item}`).click()
        await expect(page).toHaveURL(new RegExp(`/sources/${source}${path}$`))

        assertNoErrors(errors)
    })
}

test('the button of the menu shows only while the pointer is on the name, or the menu is open', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/explore/logs/${source}`)
    const button = page.getByTestId('source-menu')
    await expect(button).toBeAttached()
    await page.mouse.move(800, 600)
    await expect(button).toHaveCSS('opacity', '0')
    await page.getByTestId('source-crumb').hover()
    await expect(button).toHaveCSS('opacity', '1')
    await button.click()
    await page.mouse.move(800, 600)
    await expect(page.getByTestId('source-menu-view')).toBeVisible()
    await expect(button).toHaveCSS('opacity', '1')

    assertNoErrors(errors)
})

test('a reader who may only use the source gets only its page', async ({ page }) => {
    const errors = watchForErrors(page)
    await signIn(page, reader, readerPassword)
    await expect(page).not.toHaveURL(/\/login/)
    await page.goto(`${url}/explore/logs/${source}`)
    await page.getByTestId('source-menu').click()
    await expect(page.getByTestId('source-menu-view')).toBeVisible()
    for (const item of ['edit', 'access', 'status']) {
        await expect(page.getByTestId(`source-menu-${item}`)).toHaveCount(0)
    }

    assertNoErrors(errors)
})
