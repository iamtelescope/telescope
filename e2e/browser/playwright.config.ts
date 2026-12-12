import { defineConfig, devices } from '@playwright/test'

// Set TELESCOPE_ARTIFACTS=all to record video and traces for passing tests too.
const everything = process.env.TELESCOPE_ARTIFACTS === 'all'

/*
 * Runs inside the Playwright container, against Telescope on the same docker
 * network. No webServer block: the suite has already started and readiness-
 * checked the server long before this task runs.
 */
export default defineConfig({
    testDir: './specs',

    // Generous, because the explorer's first paint waits on a real ClickHouse
    // query. Playwright polls rather than sleeps, so a healthy run does not
    // spend this.
    timeout: 60_000,
    expect: { timeout: 30_000 },

    // No retries: a browser check that only passes sometimes is reporting
    // something real, and hiding it behind a retry is how that gets ignored.
    retries: 0,

    /*
     * Across TESTS, not just across files.
     *
     * Without this Playwright parallelises files only, and pages.spec.ts holds
     * eighteen route checks in one describe -- so they ran strictly one after
     * another in a single worker while the other five sat idle. Raising the
     * worker count alone changed nothing for exactly that reason.
     *
     * Safe for journey.spec.ts, which is deliberately ONE test because its
     * steps depend on each other; a single test cannot be split.
     */
    fullyParallel: true,

    // Playwright defaults to half the machine's cores. The specs spend their
    // time waiting on a server that is not the bottleneck, so more of them in
    // flight finishes sooner.
    workers: 6,
    reporter: [['list']],

    /*
     * Artifacts land in the mounted spec directory, so they survive the
     * container being discarded and show up on the host under
     * e2e/browser/test-results/.
     *
     * There is no display inside the container, so a browser cannot be watched
     * live from here -- the video is how you see what it did. To drive it
     * headed on your own screen instead, see the README next to this file.
     *
     * The directory is mounted out of the container by the browser_smoke task,
     * which is what makes these survive `docker run --rm`.
     */
    outputDir: 'test-results',

    use: {
        ...devices['Desktop Chrome'],
        baseURL: process.env.TELESCOPE_URL,

        /*
         * The app marks test targets with Gravity's `qa` prop, which renders
         * data-qa -- and there is no way to put data-testid on a Gravity
         * component without patching the library. So getByTestId() is pointed
         * at data-qa rather than the app being bent to Playwright's default.
         */
        testIdAttribute: 'data-qa',

        /*
         * Wide enough for the layouts that actually change shape: the source
         * detail page splits into two columns at 1440, and the explorer's table
         * has more columns than a laptop viewport shows.
         */
        viewport: { width: 1600, height: 900 },

        /*
         * Kept for failures, and for a whole run when asked for.
         *
         * Recording everything costs more than the tests do: a video and a trace
         * come to about 4 MB per test, written through a bind mount, and that
         * was two thirds of the browser task's eighteen seconds. Watching a
         * PASSING run is still worth having -- it is how you check it passed for
         * the right reason -- so it stayed one flag away rather than being
         * deleted:
         *
         *     TELESCOPE_ARTIFACTS=all make run
         *
         * The video size is spelled out because Playwright otherwise scales into
         * an 800x450 box whatever the viewport is, which renders log rows and
         * error text illegible. Matching the viewport means no downscale at all.
         */
        video: { mode: everything ? 'on' : 'retain-on-failure', size: { width: 1600, height: 900 } },
        trace: everything ? 'on' : 'retain-on-failure',

        screenshot: 'only-on-failure',
    },
})
