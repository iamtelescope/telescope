import { expect, test, type Locator, type Page } from '@playwright/test'

import { login } from './support'

/*
 * Documentation screenshots.
 *
 * A spec by file, but not a test by intent: nothing here asserts a product
 * claim. It navigates to a known state and writes an image, and the only
 * failures it can report are "the thing to photograph never appeared" -- which
 * is worth failing on, because a silently missing screenshot is how the docs
 * site ends up showing a UI that no longer exists.
 *
 * It runs only when the shots task asks for it, after the real specs have
 * passed. That ordering is the point: a green suite and a fresh set of images
 * become one fact instead of two processes that drift apart.
 *
 * Every shot is CLIPPED TO AN ELEMENT rather than the page. Full-page images go
 * stale from any unrelated change and show more than the paragraph beside them
 * is talking about. The app already marks its parts with Gravity's `qa` prop,
 * so the anchors exist.
 *
 * The names match the files the docs already link -- `visualization`,
 * `detailed` -- so a regenerated set drops into
 * docs/public/_assets/explorer/ without anybody editing a page.
 */

const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!

// The whole span the golden dump covers, not the narrow slice the assertions
// use. Absolute, because a relative range is resolved by the SERVER against
// real time and would return nothing from a dump dated in the past.
const fromMs = process.env.TELESCOPE_SHOT_FROM_MS!
const toMs = process.env.TELESCOPE_SHOT_TO_MS!

// Mounted out of the container by the task; see internal/browser.
const outDir = process.env.TELESCOPE_SHOT_DIR || 'shots'

/*
 * A configured explorer rather than a default one.
 *
 * The screenshots this replaces showed a renamed column, a lowercase
 * transformer and a real filter, and taught more in one image than a page of
 * prose. An empty query box over default columns photographs nothing.
 */
const columns = 'SeverityText|lower as Level, Body, LogAttributes.username as User'
const query = 'SeverityText = "ERROR" and (ServiceName = "apache" or ServiceName = "nginx")'

/*
 * Ten rows, not the fifty the assertions use.
 *
 * An element screenshot of a container taller than the viewport is stitched
 * from several captures, which drags the sticky page header into the picture
 * and leaves a third of it empty below the last row. Ten rows fit in one frame.
 */
const rowLimit = 10

type Theme = 'light' | 'dark'

const themes: Theme[] = ['light', 'dark']

/*
 * No video and no trace, whatever the run asks for elsewhere. These produced
 * 23 MB of artifacts for six tests, and a recording of a screenshot being taken
 * has nobody to watch it -- the screenshot IS the artifact.
 *
 * `reducedMotion` is not a preference here, it is a correctness setting: the
 * saved-views drawer slides in, and without this the shot is taken while it is
 * still halfway across the screen -- half of it outside the viewport, which
 * Playwright reports as "clipped area is outside the resulting image" rather
 * than as a blurry picture.
 */
test.use({ video: 'off', trace: 'off', reducedMotion: 'reduce' })

/*
 * The theme is read from localStorage once, as the app boots, so it has to be
 * there before the first navigation -- afterwards the SPA has already picked
 * one. The key is the app's own (`telescope-theme`, ui/src/app/theme.tsx); an
 * absent or unrecognised value means "follow the system", which is why the
 * colorScheme is set to match rather than left alone.
 */
async function useTheme(page: Page, theme: Theme) {
    await page.addInitScript((value) => {
        window.localStorage.setItem('telescope-theme', value)
    }, theme)
}

async function shoot(target: Locator, name: string, theme: Theme) {
    // Scrolled into view and settled first: an element captured mid-scroll or
    // mid-transition produces an image that is technically of the right thing
    // and useless to look at.
    await target.scrollIntoViewIfNeeded()
    await expect(target).toBeVisible()

    /*
     * Tight to the element. The margin the documentation wants around these is
     * drawn afterwards, by the task, on the element's own background colour --
     * widening the clip here instead captured whatever happened to be next to
     * it, which on this page is a sliced-off query editor above and a truncated
     * notice below.
     */
    await target.screenshot({ path: `${outDir}/${name}_${theme}.png` })
}

/*
 * One image spanning several elements, top to bottom.
 *
 * The controls shot wants the page's action bar together with the block beneath
 * it: Share URL, Download, Views and Hide live up there, and a picture of the
 * controls without them is a picture of half the controls. They are adjacent
 * with nothing between, so the union of their boxes admits no foreign content.
 */
async function shootSpan(page: Page, targets: Locator[], name: string, theme: Theme) {
    let left = Infinity
    let top = Infinity
    let right = 0
    let bottom = 0

    for (const target of targets) {
        await expect(target).toBeVisible()
        const box = await target.boundingBox()
        if (!box) {
            throw new Error(`${name}: an element matched but has no box to photograph`)
        }
        left = Math.min(left, box.x)
        top = Math.min(top, box.y)
        right = Math.max(right, box.x + box.width)
        bottom = Math.max(bottom, box.y + box.height)
    }

    await page.screenshot({
        path: `${outDir}/${name}_${theme}.png`,
        clip: { x: left, y: top, width: right - left, height: bottom - top },
    })
}

/**
 * Waits for the histogram to be a histogram.
 *
 * Three things have to land and only the first is obvious: the graph request
 * comes back (`explorer-graph` replaces the skeleton card), the container
 * measures itself (Histogram renders nothing at zero width), and the chart
 * fetches yagr -- which is LAZY-LOADED, and shows a skeleton of its own
 * until the chunk arrives.
 *
 * Waiting on the card alone therefore photographs a grey block, which is what
 * the committed `visualization` shot was until this was added. The canvas only
 * exists once yagr has actually drawn.
 */
async function waitForGraph(page: Page) {
    await expect(page.getByTestId('explorer-graph')).toBeVisible()
    await expect(page.getByTestId('explorer-histogram').locator('canvas').first()).toBeVisible()
}

/**
 * Waits for an element to stop moving.
 *
 * `locator.screenshot()` does this for you -- it holds off until the box is
 * unchanged across two animation frames -- but a manual `page.screenshot({clip})`
 * does not, and the saved-views drawer slides in from the right. Measured too
 * early it is still mostly outside the viewport, and the clip that comes out of
 * it is a sliver of the panel's left edge.
 *
 * `reducedMotion` is set for this spec and does not help: it sets the media
 * query, and the drawer animates regardless of what the page asks for.
 */
async function waitForStable(target: Locator) {
    let previous = await target.boundingBox()
    for (let attempt = 0; attempt < 30; attempt++) {
        await target.page().waitForTimeout(50)
        const current = await target.boundingBox()
        if (previous && current && previous.x === current.x && previous.width === current.width) {
            return
        }
        previous = current
    }
    throw new Error('element never stopped moving')
}

/**
 * A panel cropped to what is in it.
 *
 * The saved-views drawer is full height whether it holds two views or forty, so
 * clipping to the element gives a picture that is mostly empty panel. This
 * takes the panel's width and top, and the BOTTOM from the last row in it, so
 * the frame ends where the content does.
 */
async function shootToContent(page: Page, panel: Locator, lastItem: Locator, name: string, theme: Theme) {
    await expect(panel).toBeVisible()
    await expect(lastItem).toBeVisible()
    await waitForStable(panel)

    const outer = await panel.boundingBox()
    const inner = await lastItem.boundingBox()
    if (!outer || !inner) {
        throw new Error(`${name}: nothing to measure`)
    }

    // The panel's own bottom padding, so the last row is not flush with the edge.
    const padding = 16

    /*
     * Clamped to the viewport. A panel that is even a pixel wider than the
     * window -- a scrollbar, a drawer still settling -- makes Playwright refuse
     * the whole screenshot rather than trim it, and the error names the clip
     * rather than the element that produced it.
     */
    const view = page.viewportSize()
    const width = view ? Math.min(outer.width, view.width - outer.x) : outer.width
    const height = Math.min(outer.height, inner.y + inner.height + padding - outer.y)
    if (width <= 0 || height <= 0) {
        throw new Error(`${name}: computed an empty clip (${width}x${height})`)
    }

    await page.screenshot({
        path: `${outDir}/${name}_${theme}.png`,
        clip: { x: outer.x, y: outer.y, width, height },
    })
}

/**
 * An element, cut where the window ends.
 *
 * For a table longer than the window: `locator.screenshot()` stitches the whole
 * height into one tall image, and a picture beside a paragraph wants the first
 * screen of it.
 */
async function shootVisible(page: Page, target: Locator, name: string, theme: Theme, maxHeight = 640) {
    await expect(target).toBeVisible()
    await waitForStable(target)
    const box = await target.boundingBox()
    const view = page.viewportSize()
    if (!box || !view) {
        throw new Error(`${name}: nothing to measure`)
    }
    // The frame of a page is as tall as the window whatever is in it, so the
    // picture ends a little under the lowest thing that is drawn.
    const lowest = await target.evaluate((root) => {
        let bottom = 0
        for (const element of root.querySelectorAll('*')) {
            if (element.children.length > 0) {
                continue
            }
            const rect = element.getBoundingClientRect()
            if (rect.width > 0 && rect.height > 0) {
                bottom = Math.max(bottom, rect.bottom)
            }
        }
        return bottom
    })
    const content = lowest > box.y ? lowest - box.y + 16 : box.height
    const height = Math.min(box.height, content, maxHeight, view.height - box.y)
    const width = Math.min(box.width, view.width - box.x)
    if (width <= 0 || height <= 0) {
        throw new Error(`${name}: computed an empty clip (${width}x${height})`)
    }
    await page.screenshot({
        path: `${outDir}/${name}_${theme}.png`,
        clip: { x: box.x, y: box.y, width, height },
    })
}

/** A call to /ui/v1 with the session of the page. */
async function api(page: Page, method: string, path: string, data?: unknown) {
    const csrf = (await page.context().cookies()).find((cookie) => cookie.name === 'csrftoken')?.value ?? ''
    const response = await page.request.fetch(`${url}${path}`, {
        method,
        data,
        headers: { 'X-CSRFToken': csrf, 'Content-Type': 'application/json' },
    })
    expect(response.ok(), `${method} ${path}: HTTP ${response.status()}`).toBe(true)
    const body = await response.json()
    expect(body.result, `${method} ${path}: ${JSON.stringify(body.errors)}`).toBe(true)
    return body.data
}

/*
 * Six workers share one user, and an open explorer sends three queries at once:
 * more than the default limit of a source.
 */
test.beforeAll(async ({ browser }) => {
    const page = await browser.newPage()
    await login(page)
    const current = await api(page, 'GET', `/ui/v1/sources/${source}/guardrails`)
    await api(page, 'PATCH', `/ui/v1/sources/${source}/guardrails`, {
        ...current.guardrails,
        max_concurrent_per_user: 50,
    })
    await page.close()
})

/** One line of the consent screen, in the shape /ui/v1/oauth gives it. */
const permission = (kind: string, name: string, description: string, dangerous = false) => ({
    kind,
    name,
    description,
    dangerous,
    optional: false,
    missing: false,
})

/** The explorer, configured and already showing the golden window. */
async function openExplorer(page: Page) {
    await login(page)

    const params = new URLSearchParams({
        columns,
        query,
        from: fromMs,
        to: toMs,
        limit: String(rowLimit),
        show_graph: 'true',
    })
    await page.goto(`${url}/explore/logs/${source}?${params}`)

    // The table only exists once the first query has come back, so waiting for
    // it is what makes every shot below one of a loaded page.
    await expect(page.getByTestId('explorer-table')).toBeVisible()
    await waitForGraph(page)
}

for (const theme of themes) {
    test.describe(`${theme} theme`, () => {
        test.use({ colorScheme: theme })

        test(`explorer shots (${theme})`, async ({ page }) => {
            await useTheme(page, theme)
            await openExplorer(page)

            // The action bar and the controls as one picture -- the buttons
            // that act on the page sit in the bar, the ones that shape the
            // query sit below it, and the documentation talks about both.
            await shootSpan(
                page,
                [page.getByTestId('page-action-bar'), page.getByTestId('explorer-controls')],
                'controls',
                theme,
            )
            await shoot(page.getByTestId('explorer-table'), 'results', theme)
        })

        test(`row details (${theme})`, async ({ page }) => {
            await useTheme(page, theme)
            await openExplorer(page)

            await page.getByTestId('explorer-table').locator('[data-qa^="table-row-"]').first().click()
            await shoot(page.getByTestId('log-row-drawer'), 'detailed', theme)
        })

        test(`time range (${theme})`, async ({ page }) => {
            await useTheme(page, theme)
            await openExplorer(page)

            await page.getByTestId('datetime-picker').click()
            // The popup is portalled out of the controls, so it is photographed
            // where it lands rather than through its trigger.
            await shoot(page.locator('.g-popup').first(), 'timerange', theme)
        })
    })
}

/*
 * =============================================================================
 * Website shots
 * =============================================================================
 *
 * The marketing site (iamtelescope.net) shows the same product to a different
 * reader. Its names and framings are its own, so they live here rather than
 * being squeezed out of the documentation set above:
 *
 *   explorer                a full app window, for the hero
 *   search_and_filter       the query controls, structured and raw together
 *   multiple_log_sources    the sources list
 *   access_control          one built-in role and what it allows
 *   saved_views             the saved-views panel
 *   compact                 focus mode
 *   guardrails              the guardrails of a source
 *   audit_log               the first screen of the audit log
 *   mcp_connect             the "Connect a client" block of the settings
 *
 * `visualization` is not repeated -- the docs shot of the graph is already
 * exactly what the site's Visualization feature wants, under the same name.
 *
 * Two of these break the rules the documentation shots follow (e2e/README.md), on
 * purpose:
 *
 * 1. `explorer` and `compact` are FULL-VIEWPORT, not clipped to an element.
 *    The docs rule exists because an image beside a paragraph should show what
 *    the paragraph is about and nothing else. A hero image is making the
 *    opposite argument -- "this is what the application looks like" -- and an
 *    element crop cannot make it.
 *
 * 2. The saved-views shot CREATES saved views before photographing them. A
 *    shooter that mutates state is normally how you get a picture of a random
 *    step, but an empty list photographs nothing, and this task runs last in
 *    the workflow against a container that is destroyed afterwards.
 */

/*
 * The website's own filter, which deliberately does NOT narrow by severity.
 *
 * The documentation shots filter to ERROR because the paragraphs beside them are
 * about finding errors. The same filter paints the whole hero one colour: every
 * row's level chip red, every histogram bar red, one entry in the legend. The
 * severity colouring and the grouped histogram are both things the site is
 * selling, and neither survives a single-severity filter.
 *
 * Filtering by service instead keeps a real filter in the box and lets TRACE
 * through FATAL all appear underneath it.
 *
 * apache rather than nginx because the raw filter below searches the body for
 * phrases this fixture only puts in apache-style lines -- nginx's are access
 * logs, and the two filters together would return nothing.
 */
const websiteQuery = 'ServiceName = "apache"'

// The raw filter the site's Search and Filter feature is meant to show. Written
// against this fixture's vocabulary -- warp cores and flux capacitors -- so it
// matches rows rather than photographing an empty table.
const rawQuery =
    "multiSearchAnyCaseInsensitive(Body, ['breach', 'flux capacitor', 'bigger boat']) " +
    "AND LogAttributes['browser'] = 'Chrome' AND cityHash64(SpanId) % 5 < 2"

/*
 * Enough rows to reach the bottom of a 900px viewport.
 *
 * The docs shots cap at ten because an element taller than the viewport is
 * stitched from several captures. These are viewport captures, so the opposite
 * applies: too few rows and the hero is a screenshot of empty space.
 */
const websiteRowLimit = 50

/** The explorer as the website shows it: filled, filtered, graph up. */
async function openExplorerForWebsite(
    page: Page,
    options: { rawQuery?: string; showGraph?: boolean; limit?: number } = {},
) {
    await login(page)

    const showGraph = options.showGraph ?? true
    const params = new URLSearchParams({
        columns,
        query: websiteQuery,
        from: fromMs,
        to: toMs,
        limit: String(options.limit ?? websiteRowLimit),
        show_graph: String(showGraph),
    })
    if (options.rawQuery) {
        params.set('raw_query', options.rawQuery)
    }
    await page.goto(`${url}/explore/logs/${source}?${params}`)
    // Raw SQL that arrives in a link never runs on open; it waits for Execute.
    if (options.rawQuery) {
        await page.getByTestId('explorer-execute').click()
    }
    await expect(page.getByTestId('explorer-table')).toBeVisible()
    if (showGraph) {
        await waitForGraph(page)
    }
}

/**
 * The whole browser viewport.
 *
 * Not `fullPage`: that stitches the entire scroll height into one very tall
 * image, and what the hero wants is the window -- the aside, the controls and
 * as many rows as fit, in the proportions somebody running it would see.
 */
async function shootViewport(page: Page, name: string, theme: Theme) {
    await page.screenshot({ path: `${outDir}/${name}_${theme}.png` })
}

for (const theme of themes) {
    test.describe(`website ${theme} theme`, () => {
        test.use({ colorScheme: theme })

        test(`website explorer (${theme})`, async ({ page }) => {
            await useTheme(page, theme)
            await openExplorerForWebsite(page)
            await shootViewport(page, 'explorer', theme)
        })

        test(`website focus mode (${theme})`, async ({ page }) => {
            await useTheme(page, theme)

            // The aside reads its collapsed state from localStorage as it
            // mounts, the same way the theme does, so it has to be set before
            // the first navigation rather than clicked afterwards.
            await page.addInitScript(() => {
                window.localStorage.setItem('sidebarCollapsed', 'true')
            })

            /*
             * The graph goes too. Focus mode is "let the logs fill the screen",
             * and a histogram taking the top third of the picture argues the
             * opposite -- it is the one thing on the page that is not a log
             * line.
             */
            await openExplorerForWebsite(page, { showGraph: false })
            // Hiding the controls is component state with nowhere to persist,
            // so this one is a real click.
            await page.getByTestId('explorer-toggle-filters').click()
            await expect(page.getByTestId('explorer-filters')).toBeHidden()
            await expect(page.getByTestId('explorer-graph')).toBeHidden()
            await shootViewport(page, 'compact', theme)
        })

        /*
         * Facets at work, for the blog post: one value selected, the panel
         * showing its rows under the selection beside all its rows, the
         * selection under the query, and the rows and the graph narrowed. The
         * aside is collapsed and the window is smaller than the hero, so the
         * picture is about the panel and still reads at the width of a post.
         */
        test(`website facets (${theme})`, async ({ page }) => {
            await useTheme(page, theme)
            await page.setViewportSize({ width: 1280, height: 760 })
            await page.addInitScript(() => {
                window.localStorage.setItem('sidebarCollapsed', 'true')
            })
            await openExplorerForWebsite(page)
            await expect(page.getByTestId('explorer-facets-of-rows')).toHaveCount(0, { timeout: 30_000 })
            await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
            const severity = page.getByTestId('explorer-facet-SeverityText')
            await severity.getByTestId('explorer-facet-value').nth(2).getByTestId('explorer-facet-check').click()
            await page.getByTestId('explorer-execute').click()
            await expect(severity.getByTestId('explorer-facet-narrowed').first()).toBeVisible({ timeout: 30_000 })
            await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
            await waitForGraph(page)
            await page.mouse.move(0, 0)
            await shootViewport(page, 'facets_selected', theme)
        })

        /*
         * The table with the button under it: ten rows, so that both are in one
         * window.
         */
        test(`website load more (${theme})`, async ({ page }) => {
            await useTheme(page, theme)
            await page.setViewportSize({ width: 1280, height: 990 })
            await page.addInitScript(() => {
                window.localStorage.setItem('sidebarCollapsed', 'true')
            })
            await openExplorerForWebsite(page, { limit: rowLimit })
            await expect(page.getByTestId('explorer-facets-of-rows')).toHaveCount(0, { timeout: 30_000 })
            await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
            await expect(page.getByTestId('explorer-load-more')).toBeInViewport({ ratio: 1 })
            await page.mouse.move(0, 0)
            await shootSpan(
                page,
                [page.getByTestId('explorer-table'), page.getByTestId('explorer-load-more')],
                'load_more',
                theme,
            )
        })

        /*
         * The element shots are taken at a NARROWER viewport than the full-window
         * ones above.
         *
         * The site shows these beside a paragraph, in half a 1440px page -- about
         * 610 CSS pixels. An element captured across a 1600px window arrives more
         * than twice that wide and is scaled down to fit, which halves the size of
         * every label in it; the previous hand-made assets were ~690px crops and
         * read at roughly 1:1. Capturing narrow is how the text stays legible at
         * the size it is actually displayed.
         *
         * The two shots ABOVE this block -- the hero and focus mode -- stay at
         * the full width on purpose: they are shown across the whole page, and
         * the wide layout is the thing they are selling. Anything added here
         * inherits the narrow viewport, so a full-window shot belongs above,
         * not below.
         */
        test.describe('narrow', () => {
            test.use({ viewport: { width: 1180, height: 900 } })

            /*
             * The histogram, and the only shot of it: one name in one directory
             * is one image, and the documentation takes `visualization` from
             * here too.
             *
             * It is shot from the website's explorer rather than the
             * ERROR-filtered one because a single-severity filter reduces a
             * stacked, grouped chart to one flat red series -- which is a
             * picture of a filter, not of the feature either page is
             * describing.
             */
            test(`website visualization (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await openExplorerForWebsite(page)
                await shoot(page.getByTestId('explorer-graph'), 'visualization', theme)
            })

            test(`website search and filter (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await openExplorerForWebsite(page, { rawQuery })

                // The structured filters and the raw SQL box as one picture: the
                // feature's whole claim is that you can have either, so a shot of
                // one of them argues half of it.
                await shootSpan(
                    page,
                    [page.getByTestId('explorer-filters'), page.getByTestId('raw-query-section')],
                    'search_and_filter',
                    theme,
                )
            })

            test(`website sources (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                await page.goto(`${url}/sources`)

                const table = page.getByTestId('sources-table')
                await expect(table).toBeVisible()
                // The ClickHouse source plus the three create_demo_sources adds.
                // Asserted rather than assumed: the picture's entire point is that
                // there is more than one kind, and a silently missing demo task
                // would produce a plausible-looking shot of a single row.
                await expect(table.locator('tbody tr')).toHaveCount(4)

                await shoot(table, 'multiple_log_sources', theme)
            })

            test(`website access control (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                // One role, not the list: the Admin row of the list holds every
                // permission there is and is taller than the window.
                await page.goto(`${url}/rbac/roles/source/tlsc-editor`)

                await shoot(page.getByTestId('role-permissions'), 'access_control', theme)
            })

            test(`website guardrails (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)

                // Limits with numbers in them: a tab of "No limit" shows nothing.
                // Wide enough that nothing after this task could be refused.
                const current = await api(page, 'GET', `/ui/v1/sources/${source}/guardrails`)
                await api(page, 'PATCH', `/ui/v1/sources/${source}/guardrails`, {
                    ...current.guardrails,
                    rate_per_user: { requests: 600, period_ms: 60_000 },
                    max_time_range_ms: 7 * 24 * 3_600_000,
                })

                await page.goto(`${url}/sources/${source}?tab=guardrails`)
                await expect(page.getByTestId('guardrails-value-rate_per_user')).not.toHaveText('No limit')
                await shoot(page.getByTestId('guardrails-summary'), 'guardrails', theme)

                // The form of an override, open and empty: what one person or
                // one service account can be given in place of the limits above.
                await page.getByTestId('override-add').click()
                await expect(page.getByTestId('override-save')).toBeVisible()
                // The dialog fades in whatever the motion setting says, and a
                // picture taken at once shows the page through it.
                await page.waitForTimeout(600)
                await shoot(page.locator('.g-dialog').last(), 'guardrails_override', theme)
            })

            test(`website audit log (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                // Without the sign-ins: every test of the run signs in, and a
                // screen of `user.login` shows nothing of what the log records.
                await page.goto(`${url}/audit?filter=${encodeURIComponent('action != "user.login"')}`)

                const table = page.getByTestId('audit-log-table')
                await expect(table.locator('tbody tr').first()).toBeVisible()
                await shootVisible(page, page.getByTestId('audit-log'), 'audit_log', theme)

                // One event, opened: who did it, and what changed.
                await table.getByText('source.guardrails.update').first().click()
                const details = page.getByTestId('audit-event-details')
                await expect(page.getByTestId('audit-event-changes')).toBeVisible()
                await shootVisible(page, details, 'audit_event', theme, 760)
            })

            test(`website mcp connect (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                await page.goto(`${url}/sources`)
                await page.getByTestId('open-settings').click()
                await page.getByText('MCP connections', { exact: true }).first().click()

                await shoot(page.getByTestId('mcp-connect-guide').first(), 'mcp_connect', theme)
            })

            /*
             * Pages for the documentation: the page as a reader of the docs
             * will see it, without the aside. The frame of a page has no qa of
             * its own, so it is taken as the parent of the action bar.
             */
            const pageBody = (page: Page) => page.getByTestId('page-action-bar').locator('xpath=..')

            test(`docs connection (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)

                await page.goto(`${url}/connections/-/new`)
                // With a type picked: before that the form is one empty field.
                await page.getByTestId('connection-kind').click()
                await page.getByRole('option', { name: 'ClickHouse' }).click()
                await expect(page.getByTestId('connection-wizard').getByText('Host').first()).toBeVisible()
                await shootVisible(page, page.getByTestId('connection-wizard'), 'connection_new', theme, 760)

                const list = await api(page, 'GET', '/ui/v1/connections')
                const clickhouse = (list.items ?? list).find((c: { kind: string }) => c.kind === 'clickhouse')
                await page.goto(`${url}/connections/${clickhouse.slug}`)
                await expect(page.getByTestId('connection-edit')).toBeVisible()
                await shootVisible(page, pageBody(page), 'connection', theme, 720)
            })

            test(`docs source (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)

                await page.goto(`${url}/sources/${source}`)
                await expect(page.getByTestId('source-edit')).toBeVisible()
                await shootVisible(page, pageBody(page), 'source', theme, 720)

                // The Columns step of the form, with the columns of a real table
                // in it. Nothing is saved: the form is left open.
                await page.goto(`${url}/sources/${source}/edit`)
                const wizard = page.getByTestId('source-wizard')
                await expect(page.getByTestId('source-table')).toBeVisible()
                await page.getByTestId('source-wizard-next').click()
                await expect(wizard.getByText('SeverityText').first()).toBeVisible()
                await shootVisible(page, wizard, 'source_columns', theme, 760)
            })

            /*
             * A scope by region and service, stood in for: the sources shot
             * counts the sources of the server, so this one makes none, and the
             * seeded table has no region. Nothing is saved and nothing runs.
             */
            const catalog = 'service-catalog'
            const scopeValues: Record<string, string[]> = {
                Region: ['ap-southeast-1', 'eu-central-1', 'eu-west-1', 'us-east-1', 'us-west-2'],
                ServiceName: ['cart', 'checkout-api', 'ingress', 'payments-api', 'payments-worker'],
            }
            const fromCatalog = (column: string, source_column: string) => ({
                column,
                required: false,
                values: 'source',
                source: catalog,
                source_column,
            })

            async function withScope(page: Page) {
                const seeded = await api(page, 'GET', `/ui/v1/sources/${source}`)
                const answer = (data: unknown) => ({
                    status: 200,
                    contentType: 'application/json',
                    body: JSON.stringify({
                        result: true,
                        errors: [],
                        messages: [],
                        validation: { result: true, fields: {}, columns: {}, non_field: [] },
                        data,
                    }),
                })
                const text = seeded.columns.ServiceName
                await page.route(`**/ui/v1/sources/${source}`, (route) =>
                    route.fulfill(
                        answer({
                            ...seeded,
                            execute_query_on_open: false,
                            columns: { ...seeded.columns, Region: text },
                            scope: [
                                { ...fromCatalog('Region', 'region'), required: true },
                                { ...fromCatalog('ServiceName', 'service'), depends_on: 'Region' },
                            ],
                        }),
                    ),
                )
                await page.route(`**/ui/v1/sources/${catalog}`, (route) =>
                    route.fulfill(
                        answer({
                            ...seeded,
                            slug: catalog,
                            name: 'Service catalog',
                            type: 'generic',
                            columns: { region: text, service: text },
                            scope: [],
                        }),
                    ),
                )
                await page.route(`**/ui/v1/sources/${source}/scope-values`, (route) => {
                    const items = scopeValues[route.request().postDataJSON().field]
                    return route.fulfill(answer({ items, total: items.length }))
                })
            }

            test(`docs scope (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                await withScope(page)

                await page.goto(`${url}/explore/logs/${source}?ctx_Region=eu-west-1`)
                await page.getByTestId('open-scope').click()
                const popup = page.getByTestId('scope-popup')
                await popup.getByRole('checkbox', { name: 'payments-api', exact: true }).check()
                await expect(popup.getByRole('checkbox', { name: 'eu-west-1', exact: true })).toBeChecked()
                await waitForStable(popup)
                await page.waitForTimeout(300)
                await shootSpan(page, [page.getByTestId('open-scope'), popup], 'scope', theme)
            })

            test(`docs source scope (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                // Both fields in one frame.
                await page.setViewportSize({ width: 1180, height: 1500 })
                await login(page)
                await withScope(page)

                await page.goto(`${url}/sources/${source}/edit`)
                await expect(page.getByTestId('source-table')).toBeVisible()
                await page.getByTestId('source-wizard-next').click()
                await page.getByTestId('source-wizard-next').click()
                const scope = page.getByTestId('source-scope')
                await expect(scope.getByText('Service catalog')).toHaveCount(2)
                await scope.scrollIntoViewIfNeeded()
                await shootVisible(page, scope, 'source_scope', theme, 1200)
            })

            test(`docs diagnostics (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await openExplorerForWebsite(page)
                await expect(page.getByTestId('graph-diagnostics')).toHaveText(/quer(y|ies), /)
                await page.getByTestId('graph-diagnostics').click()
                const panel = page.getByTestId('query-diagnostics-panel')
                await expect(panel.getByTestId('diagnosed-query-sql').first()).toBeVisible()
                await shootVisible(page, panel, 'diagnostics', theme, 760)
            })

            /*
             * The facets panel after a run with one value selected: the counts
             * of the range, each value with its rows under the selection and
             * all its rows, the values with none left dimmed.
             */
            test(`docs facets (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await page.setViewportSize({ width: 1180, height: 1600 })
                await openExplorerForWebsite(page)
                await expect(page.getByTestId('explorer-facets-of-rows')).toHaveCount(0, { timeout: 30_000 })
                await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
                const edge = await page.getByTestId('explorer-facets-resizer').boundingBox()
                if (!edge) {
                    throw new Error('facets: no resizer')
                }
                const panel = page.getByTestId('explorer-facets')
                const before = (await panel.boundingBox())?.width ?? 0
                const grip = { x: edge.x + edge.width / 2, y: Math.max(edge.y, 0) + 40 }
                await page.mouse.move(grip.x, grip.y)
                await page.mouse.down()
                await page.mouse.move(grip.x + 130, grip.y, { steps: 10 })
                await page.mouse.up()
                await expect.poll(async () => (await panel.boundingBox())?.width ?? 0).toBeGreaterThan(before + 100)
                const severity = page.getByTestId('explorer-facet-SeverityText')
                await severity.getByTestId('explorer-facet-value').first().getByTestId('explorer-facet-check').click()
                await page.getByTestId('explorer-execute').click()
                await expect(severity.getByTestId('explorer-facet-narrowed').first()).toBeVisible({ timeout: 30_000 })
                await expect(page.getByTestId('explorer-facets-progress')).toHaveCount(0, { timeout: 30_000 })
                await page.mouse.move(0, 0)
                const drawn = await panel.evaluate((root) => {
                    const columns = root.querySelector('[data-qa="explorer-facets-list"] > div')
                    const last = columns?.lastElementChild ?? columns
                    if (!last) {
                        throw new Error('facets: no columns')
                    }
                    return last.getBoundingClientRect().bottom - root.getBoundingClientRect().top
                })
                await shootVisible(page, panel, 'facets', theme, Math.ceil(drawn) + 16)
            })

            test(`docs service account (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)

                // An account with a token, so the page has something on it. The
                // other theme has made it already when it ran first.
                const slug = 'ci-log-reader'
                const existing = JSON.stringify(await api(page, 'GET', '/ui/v1/service-accounts'))
                if (!existing.includes(slug)) {
                    await api(page, 'POST', '/ui/v1/service-accounts', {
                        slug,
                        description: 'Reads the logs of the nightly build',
                    })
                    await api(page, 'POST', `/ui/v1/service-accounts/${slug}/tokens`, {
                        slug: '',
                        name: 'nightly build',
                        mode: 'full',
                        expires_at: new Date(Date.now() + 90 * 24 * 3_600_000).toISOString(),
                        scopes: [],
                    })
                }

                await page.goto(`${url}/service-accounts/${slug}?tab=tokens`)
                await expect(page.getByTestId('service-account-tokens-table')).toBeVisible()
                await expect(page.getByTestId('service-account-tokens-table')).toContainText('nightly build')
                await shootVisible(page, pageBody(page), 'service_account', theme, 760)
            })

            test(`docs mcp consent (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)

                // The answer of the server is stood in for: a real request needs
                // a client in the middle of an OAuth flow. The sources in the
                // picker are the real ones.
                const request = 'shot-request'
                await page.route(`**/ui/v1/oauth/requests/${request}`, (route) =>
                    route.fulfill({
                        status: 200,
                        contentType: 'application/json',
                        body: JSON.stringify({
                            result: true,
                            errors: [],
                            messages: [],
                            validation: { result: true, fields: {}, columns: {}, non_field: [] },
                            data: {
                                request: {
                                    id: request,
                                    client_id: 'telescope-mcp',
                                    client_name: 'Claude Code',
                                    builtin: true,
                                    redirect_uri: 'http://127.0.0.1:53682/callback',
                                    expires_at: new Date(Date.now() + 600_000).toISOString(),
                                },
                                sets: [
                                    {
                                        name: 'explore',
                                        needs_until: false,
                                        picks_sources: true,
                                        permissions: [
                                            permission('source', 'read', 'See the source and its fields'),
                                            permission('source', 'use', 'Search the logs of the source'),
                                        ],
                                    },
                                    {
                                        name: 'manage',
                                        needs_until: true,
                                        picks_sources: false,
                                        permissions: [
                                            permission('source', 'read', 'See the source and its fields'),
                                            permission('source', 'edit', 'Change the source', true),
                                            permission('connection', 'read', 'See the connection'),
                                        ],
                                    },
                                ],
                                manage_default_ttl_seconds: 86_400,
                                manage_max_ttl_seconds: 2_592_000,
                            },
                        }),
                    }),
                )

                await page.goto(`${url}/oauth/consent?request=${request}`)
                await expect(page.getByTestId('consent-approve')).toBeVisible()
                // The page stands alone, with no frame around it, so the picture
                // is the window.
                await expect(page.getByTestId('consent-client')).toBeVisible()
                await shootViewport(page, 'mcp_consent', theme)
            })

            /*
             * The Kubernetes screens. No cluster answers for this source:
             * create_demo_sources fills its metadata tables by hand, and both
             * screens below read only those tables. Nothing presses Execute.
             */
            const kubernetesSource = 'k8s-data-pipeline'

            test(`docs kubernetes scope (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                await page.goto(`${url}/explore/logs/${kubernetesSource}`)

                await expect(page.getByTestId('metadata-not-ready')).toHaveCount(0)
                await page.getByTestId('open-scope').click()
                const filter = page.getByTestId('containers-flyql-filter')
                await expect(filter).toBeVisible()
                await expect(page.getByText('payments-api').first()).toBeVisible()
                await waitForStable(filter)
                const input = await filter.locator('textarea').boundingBox()
                expect(input!.height, 'the filter field is not cut').toBeGreaterThan(20)
                await shootViewport(page, 'kubernetes_scope', theme)
            })

            test(`docs kubernetes status (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await login(page)
                await page.goto(`${url}/sources/${kubernetesSource}?tab=status`)

                await expect(page.getByText('3 of 3 collected')).toBeVisible()
                await shootVisible(page, pageBody(page), 'kubernetes_status', theme, 760)
            })

            test(`website saved views (${theme})`, async ({ page }) => {
                await useTheme(page, theme)
                await openExplorerForWebsite(page)

                // Two, so the list reads as a list. Named like something somebody
                // would actually keep rather than "view 1".
                const views = [
                    { name: 'Apache errors', query: 'ServiceName = "apache" and SeverityText = "ERROR"' },
                    { name: 'Nginx, all levels', query: 'ServiceName = "nginx"' },
                ]
                // The other theme has made them already when it ran first.
                const existing = JSON.stringify(await api(page, 'GET', `/ui/v1/sources/${source}/saved-views`))
                for (const { name, query } of views) {
                    if (existing.includes(name)) {
                        continue
                    }
                    // The page is signed in already; only the query changes.
                    const params = new URLSearchParams({
                        columns,
                        query,
                        from: fromMs,
                        to: toMs,
                        limit: String(websiteRowLimit),
                        show_graph: 'true',
                    })
                    await page.goto(`${url}/explore/logs/${source}?${params}`)
                    await expect(page.getByTestId('explorer-table')).toBeVisible()
                    await page.getByTestId('saved-views-menu').click()
                    await page.getByText('Save new view as…').click()
                    await page.getByTestId('saved-view-name').locator('input').fill(name)
                    await page.getByTestId('saved-view-submit').click()
                    // The dialog closing is what says the create came back; taking
                    // the next one before it does lands the click on the overlay.
                    await expect(page.getByTestId('saved-view-name')).toBeHidden()
                }

                /*
                 * Reload before opening the panel.
                 *
                 * Each create raises a "View created" toast, and the toaster floats
                 * over the bottom of the very panel being photographed -- the first
                 * version of this shot was two views and two success messages. The
                 * views are on the server by now, so throwing the page away is the
                 * cheapest way to be rid of the toasts without waiting out their
                 * timeout or reaching into the toaster's own markup.
                 */
                await page.reload()
                await expect(page.getByTestId('explorer-table')).toBeVisible()
                await waitForGraph(page)

                await page.getByTestId('saved-views-open').click()
                const panel = page.getByTestId('saved-views-list')
                await expect(panel).toBeVisible()

                // Found by position rather than by slug: the server derives the
                // slug from the name, and hard-coding its guess here is a second
                // place to keep that rule.
                const lastView = panel.locator('[data-qa^="saved-view-"]').last()
                await expect(lastView).toHaveCount(1)
                await shootToContent(page, panel, lastView, 'saved_views', theme)
            })
        })
    })
}
