# Browser specs

Driven by the `browser_smoke` task, which runs them in the official Playwright
container on the e2e docker network. Nothing here needs installing on the host
for a normal run — the container installs the runner into this directory on its
first run (`node_modules/` is gitignored) and the browsers ship in the image.

## Seeing what the browser did

There is no display inside the container, so a run cannot be watched live from
there. Every run records video regardless of outcome:

    e2e/browser/test-results/<spec>/video.webm

A failing run also leaves a screenshot and a trace beside it. The trace is the
richer one — DOM snapshot per step, network, console:

    npx playwright show-trace test-results/<spec>/trace.zip

## Watching it live instead

To drive a headed browser on your own screen, run the specs directly against a
Telescope the suite has already started. Note the URL is the **host-mapped**
port, not the in-network one the task uses:

    cd e2e/browser
    npm install
    TELESCOPE_URL=http://localhost:19898 \
    TELESCOPE_USER=telescope TELESCOPE_PASSWORD=telescope \
    TELESCOPE_SOURCE=backend-services \
    TELESCOPE_ROWS=8 TELESCOPE_BODY='invoice generated' \
    TELESCOPE_FROM_MS=<from> TELESCOPE_TO_MS=<to> \
    npx playwright test --headed --debug

`from`/`to` come from the `seed_logs` task's log line for the run whose data you
want to look at — the rows are dated relative to that run, so an older window
will be empty. This path needs Node on the host; the containerised one does not.

Run the suite with `make run FLAGS="-serve"` and leave the containers up if you
want to poke at the same state by hand afterwards.
