import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * A switch of a Kubernetes connection into the kubeconfig mode needs the right
 * to create connections, not only edit: a kubeconfig runs as the server.
 *
 * An editor of a connection in cluster credentials mode picks Kubeconfig and
 * pastes one: the list of contexts and the save are refused, the reason is under Auth mode,
 * and the stored mode stays. An admin makes the same switch and it is saved.
 *
 * The connection is made here, on a host under .invalid, with a run-unique
 * name, and deleted after; the editor is made here and turned off after. The
 * kubeconfig points under .invalid too and has no plugin: the editor's
 * refusals come before anything is read, and the admin only saves.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const run = Date.now().toString(36)
const connection = `akm${run}`
const editor = `auth-mode-editor-${run}`
const editorPassword = 'p@ssword-auth-mode-1'
const refusal = /needs the right to create connections \(global_create_connection\)/

const kubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: lab
  cluster:
    server: https://auth-mode-${run}.invalid
contexts:
- name: lab
  context:
    cluster: lab
    user: lab
current-context: lab
users:
- name: lab
  user:
    token: not-a-real-token
`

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

async function withApi<T>(browser: Browser, run: (api: Api) => Promise<T>): Promise<T> {
    const context = await browser.newContext()
    try {
        return await run(await apiFor(context))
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

async function storedMode(browser: Browser): Promise<string> {
    return withApi(browser, async (api) => (await api('GET', `/ui/v1/connections/${connection}`)).data.auth_mode)
}

async function switchToKubeconfig(page: Page) {
    await page.goto(`${url}/connections/${connection}/edit`)
    await page.getByTestId('kubernetes-auth-mode').getByRole('radio', { name: 'Kubeconfig', exact: true }).check()
    await page.getByLabel(/^Kubeconfig YAML content/).fill(kubeconfig)
}

async function save(page: Page) {
    await page.getByTestId('connection-wizard-next').click()
    await page.getByTestId('connection-wizard-next').click()
    await page.getByTestId('connection-wizard-submit').click()
}

test.beforeAll(async ({ browser }) => {
    const code = await withApi(browser, async (api) => {
        await api('POST', '/ui/v1/connections', {
            kind: 'kubernetes',
            slug: connection,
            name: `Auth mode spec ${run}`,
            description: 'connection-auth-mode spec',
            data: { auth_mode: 'credentials', server: `https://auth-mode-${run}.invalid` },
            secrets: { token: 'stored-token' },
        })
        const created = await api('POST', '/ui/v1/rbac/users', { username: editor, first_name: '', last_name: '' })
        await api('POST', `/ui/v1/connections/${connection}/grant-role`, {
            subject: { kind: 'user', name: editor },
            role: 'tlsc-editor',
        })
        return created.invite_code as string
    })

    const context = await browser.newContext()
    try {
        const page = await context.newPage()
        await signIn(page, editor, code)
        await expect(page.getByTestId('set-password-form')).toBeVisible()
        await page.fill('input[name="new_password"]', editorPassword)
        await page.fill('input[name="confirm_password"]', editorPassword)
        await page.getByTestId('set-password-submit').click()
        await expect(page).not.toHaveURL(/\/(login|set-password)/)
    } finally {
        await context.close()
    }
})

test.afterAll(async ({ browser }) => {
    await withApi(browser, async (api) => {
        await api('DELETE', `/ui/v1/connections/${connection}`)
        await api('POST', `/ui/v1/rbac/users/${editor}/set-active`, { is_active: false })
    })
})

test('an editor cannot list the contexts of or save a switch to the kubeconfig mode', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await signIn(page, editor, editorPassword)
    await switchToKubeconfig(page)

    await page.getByTestId('connection-show-contexts').click()
    await expect(page.getByTestId('connection-contexts-error')).toContainText(refusal)
    await expect(page.getByTestId('contexts-panel')).toHaveCount(0)

    await save(page)
    await expect(page.getByTestId('kubernetes-auth-mode')).toContainText(refusal)
    await expect(page.getByTestId('connection-wizard'), 'sent back to the fields').toBeVisible()
    expect(await storedMode(browser), 'nothing was saved').toBe('credentials')

    assertNoErrors(errors)
})

test('an admin saves the same switch', async ({ page, browser }) => {
    const errors = watchForErrors(page)
    await login(page)
    await switchToKubeconfig(page)

    await save(page)
    await expect(page).toHaveURL(new RegExp(`/connections/${connection}$`))
    expect(await storedMode(browser)).toBe('kubeconfig')

    assertNoErrors(errors)
})
