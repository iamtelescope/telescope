import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The contexts of a kubeconfig in the connection form: they are listed without
 * a request to a cluster, their rows add chips to the filter, and the review
 * step says how many are left.
 *
 * The clusters are under .invalid, so a real test of one fails, and says why in
 * its row. The answers of the ones that must succeed or wait are made here.
 * Only the test of a saved filter saves a connection, and deletes it.
 */
const url = process.env.TELESCOPE_URL!
const names = ['lab-a', 'lab-b', 'prod-a', 'prod-b']

const kubeconfig = `apiVersion: v1
kind: Config
clusters:
${names.map((n) => `- name: cluster-${n}\n  cluster:\n    server: https://${n}.invalid`).join('\n')}
contexts:
${names.map((n) => `- name: ${n}\n  context:\n    cluster: cluster-${n}\n    user: robot\n    namespace: team-${n.at(-1)}`).join('\n')}
current-context: lab-a
users:
- name: robot
  user:
    token: not-a-real-token
`

const row = (page: Page, name: string) => page.getByTestId('contexts-table').getByRole('row').filter({ hasText: name })
const mark = (page: Page, name: string) => page.getByTestId('context-name').getByText(name, { exact: true })
const count = (page: Page) => page.getByTestId('contexts-count')
const filter = (page: Page) => page.locator('.flyql-editor textarea')

// The page asks the server for a filter it cannot read 400 ms after the typing.
const settle = (page: Page) => page.waitForTimeout(700)

async function showContexts(page: Page) {
    await login(page)
    await page.goto(`${url}/connections/-/new`)
    await page.getByTestId('connection-kind').click()
    await page.getByRole('option', { name: 'Kubernetes' }).click()
    await page.getByLabel(/^Kubeconfig YAML content/).fill(kubeconfig)
    await expect(page.getByTestId('connection-test'), 'one test cannot speak for many clusters').toHaveCount(0)
    await page.getByTestId('connection-show-contexts').click()
    await expect(count(page)).toHaveText('Matched contexts: 4 of 4')
}

test('the rows add chips to the filter, and the review step counts what is left', async ({ page }) => {
    const errors = watchForErrors(page)
    await showContexts(page)

    let listed = 0
    page.on('request', (request) => {
        if (request.url().endsWith('/services/list-contexts/kubernetes')) {
            listed += 1
        }
    })
    const included = page.getByTestId('context-chip-included')
    const excluded = page.getByTestId('context-chip-excluded')
    await row(page, 'lab-a').getByTestId('context-include').click()
    await expect(included).toHaveText(['lab-a'])
    await expect(filter(page), 'the text is not touched').toHaveValue('')
    await expect(count(page)).toHaveText('Matched contexts: 1 of 4')
    await expect(mark(page, 'prod-a'), 'what is left out stays in the table').toHaveAttribute('data-matched', 'false')
    await row(page, 'prod-b').getByTestId('context-include').click()
    await expect(included).toHaveText(['lab-a', 'prod-b'])
    await expect(count(page)).toHaveText('Matched contexts: 2 of 4')
    await filter(page).fill('cluster like "%lab%"')
    await expect(count(page), 'the text and the chips are joined by and').toHaveText('Matched contexts: 1 of 4')
    await filter(page).fill('')
    await row(page, 'lab-a').getByTestId('context-exclude').click()
    await expect(included, 'a context is in one list').toHaveText(['prod-b'])
    await expect(excluded).toHaveText(['lab-a'])
    await row(page, 'prod-b').getByTestId('context-include').click()
    await expect(included, 'the second click takes the chip away').toHaveCount(0)
    await expect(count(page)).toHaveText('Matched contexts: 3 of 4')
    await expect(mark(page, 'prod-b')).toHaveAttribute('data-matched', 'true')
    await excluded.getByRole('button', { name: 'Remove lab-a' }).click()
    await expect(page.getByTestId('context-chips')).toHaveCount(0)
    await expect(count(page)).toHaveText('Matched contexts: 4 of 4')
    await settle(page)
    expect(listed, 'the marks are counted in the page').toBe(0)

    await filter(page).fill('name ~ "^lab"')
    await expect(count(page), 'a regular expression is the server’s to read').toHaveText('Matched contexts: 2 of 4')
    expect(listed).toBeGreaterThan(0)

    await page.getByTestId('contexts-search').locator('input').fill('TEAM-A cluster')
    await expect(page.getByTestId('context-name')).toHaveText(['lab-a', 'prod-a'])

    await page.getByTestId('connection-wizard-next').click()
    await page.getByLabel(/^Name\s*\*?$/).fill('Contexts spec')
    await page.getByTestId('connection-wizard-next').click()
    const review = page.getByTestId('review-contexts')
    await expect(review).toContainText('2 of 4')
    await review.getByRole('button').click()
    await expect(page.getByTestId('review-context-names')).toHaveText('lab-alab-b')

    assertNoErrors(errors)
})

test('a saved filter opens again as its text and its chips', async ({ page }) => {
    const errors = watchForErrors(page)
    const slug = `chips${Date.now().toString(36)}`
    await showContexts(page)
    await filter(page).fill('user = "robot" or namespace = "team-a"')
    await row(page, 'lab-a').getByTestId('context-include').click()
    await row(page, 'prod-a').getByTestId('context-include').click()
    await row(page, 'prod-b').getByTestId('context-exclude').click()
    await page.getByTestId('connection-wizard-next').click()
    await page.getByLabel(/^Name\s*\*?$/).fill(slug)
    await page.getByTestId('connection-wizard-next').click()
    await page.getByTestId('connection-wizard-submit').click()
    await expect(page).toHaveURL(new RegExp(`/connections/${slug}$`))
    try {
        const stored = await page.request.get(`${url}/ui/v1/connections/${slug}`)
        expect((await stored.json()).data.data.context_filter).toBe(
            '(user = "robot" or namespace = "team-a") and name in ["lab-a", "prod-a"] and name not in ["prod-b"]',
        )
        await page.goto(`${url}/connections/${slug}/edit`)
        await expect(filter(page)).toHaveValue('user = "robot" or namespace = "team-a"')
        await expect(page.getByTestId('context-chip-included')).toHaveText(['lab-a', 'prod-a'])
        await expect(page.getByTestId('context-chip-excluded')).toHaveText(['prod-b'])
    } finally {
        const csrf = (await page.context().cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
        await page.request.delete(`${url}/ui/v1/connections/${slug}`, { headers: { 'X-CSRFToken': csrf } })
    }

    assertNoErrors(errors)
})

test('without a look at the contexts the review step says so', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/connections/-/new`)
    await page.getByTestId('connection-kind').click()
    await page.getByRole('option', { name: 'Kubernetes' }).click()
    await page.getByLabel(/^Kubeconfig YAML content/).fill(kubeconfig)
    await page.getByTestId('connection-wizard-next').click()
    await page.getByLabel(/^Name\s*\*?$/).fill('Contexts spec')
    await page.getByTestId('connection-wizard-next').click()
    await expect(page.getByTestId('review-contexts')).toHaveText('not checked')

    assertNoErrors(errors)
})

test('a context is tested by itself, and an edit of the kubeconfig drops the list', async ({ page }) => {
    const errors = watchForErrors(page)
    await showContexts(page)

    await row(page, 'lab-b').getByTestId('context-test').click()
    await expect(row(page, 'lab-b'), 'the server says why').toContainText('could not be reached', { timeout: 40_000 })
    await expect(row(page, 'lab-b'), 'and does not name the address').not.toContainText('.invalid')
    await expect(row(page, 'lab-a')).toContainText('not tested')

    await page.getByLabel(/^Kubeconfig YAML content/).fill(`${kubeconfig}\n`)
    await expect(page.getByTestId('contexts-panel')).toHaveCount(0)

    assertNoErrors(errors)
})

test('all matched are tested after a confirmation, a few at a time, and it can be stopped', async ({ page }) => {
    const errors = watchForErrors(page)
    await showContexts(page)
    await page.getByLabel('Max concurrent requests').fill('1')
    await row(page, 'prod-b').getByTestId('context-exclude').click()

    const asked: string[] = []
    const held: (() => void)[] = []
    await page.route('**/ui/v1/services/test-context/kubernetes', async (route) => {
        asked.push(route.request().postDataJSON().context)
        await new Promise<void>((resolve) => held.push(resolve))
        const json = { result: true, data: { result: true }, errors: [], messages: [] }
        await route.fulfill({ json }).catch(() => undefined)
    })
    await page.getByTestId('contexts-test-all').click()
    await expect(page.getByTestId('confirm-dialog')).toContainText('3 clusters')
    await settle(page)
    expect(asked, 'nothing is asked before the confirmation').toEqual([])
    await page.getByTestId('confirm-dialog-confirm').click()

    await expect.poll(() => asked).toEqual(['lab-a'])
    await expect(page.getByTestId('contexts-progress')).toHaveText('0 of 3 tested')
    held[0]()
    await expect(row(page, 'lab-a')).toContainText('Connected')
    await expect.poll(() => asked).toEqual(['lab-a', 'lab-b'])
    await page.getByTestId('contexts-cancel').click()
    await expect(page.getByTestId('contexts-test-all')).toBeVisible()
    held[1]()
    await expect(row(page, 'lab-b'), 'a stopped test has no result').toContainText('not tested')
    await expect(row(page, 'lab-a'), 'what is known stays').toContainText('Connected')
    await settle(page)
    expect(asked).toEqual(['lab-a', 'lab-b'])

    assertNoErrors(errors)
})

test('a filter the server cannot read keeps the last marks, and says why', async ({ page }) => {
    const errors = watchForErrors(page)
    await showContexts(page)
    await filter(page).fill('name ~ "^lab"')
    await expect(count(page)).toHaveText('Matched contexts: 2 of 4')

    const answered = page.waitForResponse('**/ui/v1/services/list-contexts/kubernetes')
    await filter(page).fill('name ~ "^(lab"')
    await answered
    await expect(page.getByText(/context_filter/).first()).toBeVisible()
    await expect(count(page), 'not a count of nothing').toHaveText('Matched contexts: 2 of 4')
    await expect(page.getByTestId('contexts-test-all')).toBeDisabled()

    await filter(page).fill('name ~ "^prod-a"')
    await expect(count(page)).toHaveText('Matched contexts: 1 of 4')
    await expect(page.getByText(/context_filter/)).toHaveCount(0)

    assertNoErrors(errors)
})

test('a list that could not be read again says so, and the button asks again', async ({ page }) => {
    const errors = watchForErrors(page)
    await showContexts(page)
    const path = '**/ui/v1/services/list-contexts/kubernetes'
    const refusal = { result: false, data: null, errors: ['the list is not there now'], messages: [] }
    await page.route(path, (route) => route.fulfill({ json: refusal }))
    await filter(page).fill('name ~ "^lab"')
    await expect(page.getByText('the list is not there now').first()).toBeVisible()
    await expect(count(page), 'the last marks stay').toHaveText('Matched contexts: 4 of 4')

    await page.unroute(path)
    await page.getByTestId('connection-show-contexts').click()
    await expect(count(page)).toHaveText('Matched contexts: 2 of 4')
    await expect(page.getByText('the list is not there now')).toHaveCount(0)

    assertNoErrors(errors)
})

test('leaving the form stops the tests', async ({ page }) => {
    const errors = watchForErrors(page)
    await showContexts(page)
    await page.getByLabel('Max concurrent requests').fill('1')
    const asked: string[] = []
    const stopped: string[] = []
    const isTest = (request: { url(): string }) => request.url().endsWith('/services/test-context/kubernetes')
    page.on('requestfailed', (request) => {
        if (isTest(request)) {
            stopped.push(request.postDataJSON().context)
        }
    })
    await page.route('**/ui/v1/services/test-context/kubernetes', async (route) => {
        asked.push(route.request().postDataJSON().context)
        await new Promise(() => undefined)
    })
    await page.getByTestId('contexts-test-all').click()
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect.poll(() => asked).toEqual(['lab-a'])

    await page.getByTestId('nav-audit').click()
    await expect(page.getByTestId('contexts-panel')).toHaveCount(0)
    await expect.poll(() => stopped).toEqual(['lab-a'])
    await settle(page)
    expect(asked, 'no other cluster is asked').toEqual(['lab-a'])

    assertNoErrors(errors)
})
