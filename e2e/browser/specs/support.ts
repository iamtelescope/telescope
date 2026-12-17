import { expect, type Page } from '@playwright/test'

const url = process.env.TELESCOPE_URL!
const username = process.env.TELESCOPE_USER!
const password = process.env.TELESCOPE_PASSWORD!

/*
 * Console noise that is not the app's fault and not worth failing over.
 * Deliberately short: every entry here is a class of real error nobody will
 * ever see again, so a new one should be argued for rather than assumed.
 */
const IGNORED_CONSOLE = [/favicon/i]

export interface ErrorLog {
    pageErrors: string[]
    consoleErrors: string[]
    /*
     * Failures the spec said it was going to provoke. Kept rather than dropped
     * so a spec can assert its negative path actually happened -- an allowance
     * that silently matches nothing is how a refusal stops being tested.
     */
    expected: string[]
}

/*
 * Watches a page for the failures that leave no trace in the DOM.
 *
 * An uncaught exception during render unmounts the route and leaves an error
 * page, so a locator assertion eventually times out -- but it reports "element
 * not found" thirty seconds later, naming the thing that is missing rather than
 * the exception that removed it. That is exactly how the first run of these
 * specs reported a TypeError: as an absent explorer.
 *
 * Watching directly means the failure says what actually happened, immediately.
 *
 * `expected` takes patterns matched against the recorded line (`HTTP 401
 * https://.../login`), for the responses a spec deliberately causes: a wrong
 * password, a spent invite code. They land in `log.expected` instead of
 * failing the run. Pin the status in the pattern -- an unpinned URL would also
 * swallow the 500 that is a real bug.
 */
export function watchForErrors(page: Page, expected: RegExp[] = []): ErrorLog {
    const log: ErrorLog = { pageErrors: [], consoleErrors: [], expected: [] }

    page.on('pageerror', (error) => {
        log.pageErrors.push(error.message)
    })
    /*
     * Console reports a failed request as "Failed to load resource: ... 403"
     * with no URL, which names the symptom and hides the cause. The response
     * hook has the URL, so failures are recorded from there instead.
     */
    page.on('response', (response) => {
        if (response.status() < 400) {
            return
        }
        const url = response.url()
        if (IGNORED_CONSOLE.some((pattern) => pattern.test(url))) {
            return
        }
        const entry = `HTTP ${response.status()} ${url}`
        if (expected.some((pattern) => pattern.test(entry))) {
            log.expected.push(entry)
            return
        }
        log.consoleErrors.push(entry)
    })

    page.on('console', (message) => {
        if (message.type() !== 'error') {
            return
        }
        const text = message.text()
        if (IGNORED_CONSOLE.some((pattern) => pattern.test(text))) {
            return
        }
        // The response hook above already recorded this one, with its URL.
        if (/Failed to load resource/.test(text)) {
            return
        }
        log.consoleErrors.push(text)
    })

    return log
}

export function assertNoErrors(log: ErrorLog) {
    expect(log.pageErrors, 'uncaught exceptions in the page').toEqual([])
    expect(log.consoleErrors, 'console errors in the page').toEqual([])
}

/**
 * Signs in through the real login form.
 *
 * Through the form rather than by planting a cookie: the prerendered template
 * and its CSRF round-trip are part of what ships, and a test that skipped them
 * would keep passing after they broke.
 */
export async function login(page: Page) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
    await expect(page).not.toHaveURL(/\/login/)
}

/**
 * Types into an open picker that searches on the server, and clicks the option
 * with that exact name.
 *
 * The picker draws the unfiltered list first, then asks the server again a
 * beat after the last key and draws the list anew. A click between the two
 * lands on a row that is about to be replaced, so this waits for the answer to
 * the search for the whole text before it clicks. The text goes into the
 * filter box by name, not to whatever has the focus: a popup that just opened
 * may not have it yet.
 */
export async function pickRemoteOption(page: Page, text: string) {
    const answered = page.waitForResponse(
        (response) =>
            response.request().method() === 'GET' && new URL(response.url()).search.includes(encodeURIComponent(text)),
    )
    // Only the open list: the one before it can still be on its way out.
    await page.locator('.g-select-filter input[aria-expanded="true"]').fill(text)
    await answered
    await page.getByRole('option', { name: text, exact: true }).click()
}
